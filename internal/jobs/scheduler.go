package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/model"
)

const refreshInterval = 5 * time.Second

// jobSchedule identifies a cron registration. The revision distinguishes jobs
// whose configuration changed and then reverted before this replica refreshed.
type jobSchedule struct {
	ID               uint64
	Name             string
	Handler          string
	CronExpr         string
	ScheduleRevision uint64
	CreatedAt        time.Time
}

func enabledSchedules(db *gorm.DB) *gorm.DB {
	return db.Model(&model.ScheduledJob{}).Select("id", "name", "handler", "cron_expr", "schedule_revision", "created_at").Where("enabled = ?", true)
}

// ErrHandlerDisabled reports that a plugin has disabled the handler.
var ErrHandlerDisabled = errors.New("该任务处理器所属插件已禁用")

type scheduledEntry struct {
	schedule jobSchedule
	cronID   uuid.UUID
}

// occurrenceMonitor hands the planned instant to the job's before-run hook.
// Hooks run in order for a regular cron job: gocron starts the monitor and
// before-run hook before arming the next timer. No executor queue or gocron
// RunNow is used here. Job.LastRunStartedAt measures actual start, and Job.NextRun
// is a mutable scheduler snapshot, so neither identifies this invocation.
// In v2.23.2 JobSchedulingDelay selects the latest pending planned instant at or
// before actual start (or the earliest if the clock moved backwards).
type occurrenceMonitor struct {
	planned sync.Map // uuid.UUID -> time.Time, consumed by the before-run hook
}

func (m *occurrenceMonitor) JobSchedulingDelay(job gocron.Job, scheduled, _ time.Time) {
	m.planned.Store(job.ID(), scheduled)
}

func (*occurrenceMonitor) SchedulerStarted()                          {}
func (*occurrenceMonitor) SchedulerStopped()                          {}
func (*occurrenceMonitor) SchedulerShutdown()                         {}
func (*occurrenceMonitor) JobRegistered(gocron.Job)                   {}
func (*occurrenceMonitor) JobUnregistered(gocron.Job)                 {}
func (*occurrenceMonitor) JobStarted(gocron.Job)                      {}
func (*occurrenceMonitor) JobRunning(gocron.Job)                      {}
func (*occurrenceMonitor) JobFailed(gocron.Job, error)                {}
func (*occurrenceMonitor) JobCompleted(gocron.Job)                    {}
func (*occurrenceMonitor) JobExecutionTime(gocron.Job, time.Duration) {}
func (*occurrenceMonitor) ConcurrencyLimitReached(string, gocron.Job) {}

// Scheduler runs enabled ScheduledJob rows on their cron schedules, recording a
// JobExecution per run. It is constructed in main and injected into the server.
type Scheduler struct {
	sch         gocron.Scheduler
	db          *gorm.DB
	registry    Registry
	logger      *slog.Logger
	occurrences *occurrenceMonitor
	ctx         context.Context
	cancel      context.CancelFunc

	// Serialize DB reads and the resulting map changes so an old snapshot cannot
	// overwrite a newer local refresh. Cancel ctx before waiting for this mutex.
	mu             sync.Mutex
	jobs           map[uint64]scheduledEntry
	refreshDone    chan struct{}
	handlerEnabled func(handler string) bool

	shutdownOnce sync.Once
	shutdownErr  error
}

// New builds a Scheduler. Call Start to load and schedule enabled jobs.
func New(db *gorm.DB, registry Registry, logger *slog.Logger) (*Scheduler, error) {
	return newScheduler(db, registry, logger)
}

func newScheduler(db *gorm.DB, registry Registry, logger *slog.Logger, options ...gocron.SchedulerOption) (*Scheduler, error) {
	occurrences := &occurrenceMonitor{}
	sch, err := gocron.NewScheduler(append(options, gocron.WithSchedulerMonitor(occurrences))...)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		sch: sch, db: db, registry: registry, logger: logger,
		occurrences: occurrences,
		ctx:         ctx, cancel: cancel, jobs: make(map[uint64]scheduledEntry),
	}, nil
}

// SetHandlerEnabled installs a predicate gating whether a handler key may run.
// Used to skip jobs owned by a disabled plugin.
func (s *Scheduler) SetHandlerEnabled(fn func(handler string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlerEnabled = fn
}

func (s *Scheduler) handlerAllowed(handler string) bool {
	s.mu.Lock()
	enabled := s.handlerEnabled
	s.mu.Unlock()
	return enabled == nil || enabled(handler)
}

// Start loads enabled jobs and starts cron and the per-replica refresh loop.
func (s *Scheduler) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.refreshDone != nil {
		return nil
	}
	if err := s.reloadLocked(s.ctx); err != nil {
		return err
	}
	s.sch.Start()
	done := make(chan struct{})
	s.refreshDone = done
	go s.refreshLoop(done)
	return nil
}

// Schedule refresh is local to each replica and does not claim occurrences.
func (s *Scheduler) refreshLoop(done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if err := s.reload(); err != nil && s.ctx.Err() == nil {
				s.logger.Warn("refresh job schedules failed", "err", err)
			}
		}
	}
}

func (s *Scheduler) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, refreshInterval)
	defer cancel()
	return s.reloadLocked(ctx)
}

func (s *Scheduler) reloadLocked(ctx context.Context) error {
	var rows []jobSchedule
	if err := enabledSchedules(s.db.WithContext(ctx)).Find(&rows).Error; err != nil {
		return err
	}
	wanted := make(map[uint64]struct{}, len(rows))
	for _, job := range rows {
		wanted[job.ID] = struct{}{}
		s.applyLocked(job)
	}
	for id := range s.jobs {
		if _, ok := wanted[id]; !ok {
			s.removeLocked(id)
		}
	}
	return nil
}

// RefreshJob promptly applies a committed local change. Other replicas pick it
// up in their refresh loops. Read back from the DB to avoid applying an RPC's
// stale copy after a concurrent update or deletion has already committed.
func (s *Scheduler) RefreshJob(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, refreshInterval)
	defer cancel()
	var job jobSchedule
	err := enabledSchedules(s.db.WithContext(ctx)).Where("id = ?", id).Take(&job).Error
	switch {
	case err == nil:
		s.applyLocked(job)
	case errors.Is(err, gorm.ErrRecordNotFound):
		s.removeLocked(id)
	default:
		s.logger.Warn("refresh job schedule failed", "job_id", id, "err", err)
	}
}

func (s *Scheduler) applyLocked(job jobSchedule) {
	job.CreatedAt = job.CreatedAt.UTC()
	if entry, ok := s.jobs[job.ID]; ok && entry.schedule == job {
		return
	}
	s.removeLocked(job.ID)
	desc, ok := s.registry[job.Handler]
	if !ok {
		s.logger.Warn("schedule job failed: unknown handler", "job", job.Name, "handler", job.Handler)
		return
	}
	j, err := s.sch.NewJob(
		gocron.CronJob(job.CronExpr, false),
		gocron.NewTask(func(ctx context.Context) {
			// Admission committed. Finish even if the schedule is replaced.
			s.run(context.WithoutCancel(ctx), job.ID, job.Name, desc.Handler)
		}),
		gocron.WithContext(s.ctx),
		gocron.WithName(job.Name),
		gocron.WithCronImplementation(&replicaCron{Cron: gocron.NewDefaultCron(false), anchor: job.CreatedAt}),
		gocron.WithEventListeners(gocron.BeforeJobRunsSkipIfBeforeFuncErrors(func(id uuid.UUID, _ string) error {
			return s.admitScheduled(id, job)
		})),
	)
	if err != nil {
		s.logger.Warn("schedule job failed", "job", job.Name, "err", err)
		return
	}
	s.jobs[job.ID] = scheduledEntry{schedule: job, cronID: j.ID()}
}

func (s *Scheduler) removeLocked(id uint64) {
	if entry, ok := s.jobs[id]; ok {
		_ = s.sch.RemoveJob(entry.cronID)
		delete(s.jobs, id)
	}
}

func (s *Scheduler) admitScheduled(id uuid.UUID, job jobSchedule) error {
	planned, ok := s.occurrences.planned.LoadAndDelete(id)
	if !ok {
		err := errors.New("gocron did not report a planned time")
		s.logger.Warn("claim scheduled job failed", "job", job.Name, "err", err)
		return err
	}
	if !s.handlerAllowed(job.Handler) {
		return ErrHandlerDisabled
	}
	err := claimScheduled(s.ctx, s.db, job, planned.(time.Time))
	if err != nil && !errors.Is(err, errScheduleNotClaimed) && s.ctx.Err() == nil {
		s.logger.Warn("claim scheduled job failed", "job", job.Name, "err", err)
	}
	return err
}

// run records a JobExecution around the handler and updates LastRunAt.
func (s *Scheduler) run(ctx context.Context, jobID uint64, name string, h HandlerFunc) {
	start := time.Now()
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				runErr = fmt.Errorf("panic: %v", r)
				s.logger.Error("job panic", "job", name, "stack", string(debug.Stack()))
			}
		}()
		runErr = h(ctx)
	}()
	finished := time.Now()
	status := "ok"
	errStr := ""
	if runErr != nil {
		status = "error"
		errStr = runErr.Error()
	}
	exec := model.JobExecution{
		JobID:      jobID,
		StartedAt:  start,
		FinishedAt: finished,
		Status:     status,
		Error:      errStr,
		DurationMS: finished.Sub(start).Milliseconds(),
	}
	if err := s.db.WithContext(ctx).Create(&exec).Error; err != nil {
		s.logger.Warn("record job execution failed", "job", name, "err", err)
	}
	if err := s.db.WithContext(ctx).Model(&model.ScheduledJob{}).Where("id = ?", jobID).Update("last_run_at", finished).Error; err != nil {
		s.logger.Warn("update last_run_at failed", "job", name, "err", err)
	}
}

// RunNow admits an asynchronous manual run regardless of the schedule's enabled
// flag. Disabled plugin handlers are rejected before launching the run.
func (s *Scheduler) RunNow(jobID uint64, name, handler string) error {
	desc, ok := s.registry[handler]
	if !ok {
		return errors.New("unknown handler: " + handler)
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if !s.handlerAllowed(handler) {
		return ErrHandlerDisabled
	}
	go s.run(context.Background(), jobID, name, desc.Handler)
	return nil
}

// Shutdown stops and joins the refresh loop, then shuts down cron.
func (s *Scheduler) Shutdown() error {
	s.shutdownOnce.Do(func() {
		s.cancel()
		s.mu.Lock()
		done := s.refreshDone
		s.mu.Unlock()
		if done != nil {
			<-done
		}
		s.shutdownErr = s.sch.Shutdown()
	})
	return s.shutdownErr
}
