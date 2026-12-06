package jobs

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"github.com/jonboulle/clockwork"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/database"
	"github.com/zerx-lab/zkit/internal/model"
)

func newReplica(t *testing.T, db *gorm.DB, registry Registry, opts ...gocron.SchedulerOption) *Scheduler {
	t.Helper()
	s, err := newScheduler(db, registry, slog.Default(), opts...)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Errorf("shutdown scheduler: %v", err)
		}
	})
	return s
}

func requireCron(t *testing.T, s *Scheduler, name, expr string) uuid.UUID {
	t.Helper()
	registered := s.sch.Jobs()
	if len(registered) != 1 {
		t.Fatalf("scheduler has %d registrations, want one for %q", len(registered), name)
	}
	job := registered[0]
	cronSchedule, ok := job.Schedule().(gocron.CronJobSchedule)
	if job.Name() != name || !ok || cronSchedule.Crontab != expr {
		t.Fatalf("scheduler registered %q with %+v, want %q with %q", job.Name(), job.Schedule(), name, expr)
	}
	return job.ID()
}

func TestCronChangesReachBothReplicas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		registry := Registry{"test": {Handler: func(context.Context) error { return nil }}}
		a, b := newReplica(t, db, registry), newReplica(t, db, registry)
		for _, s := range []*Scheduler{a, b} {
			if err := s.Start(); err != nil {
				t.Fatalf("start scheduler: %v", err)
			}
		}
		synctest.Wait()
		waitForRefresh := func() {
			time.Sleep(refreshInterval)
			synctest.Wait()
		}
		id := insertJob(t, db, "original", "test")
		a.RefreshJob(id)
		aID := requireCron(t, a, "original", "0 3 * * *")
		waitForRefresh()
		bID := requireCron(t, b, "original", "0 3 * * *")

		// Execution bookkeeping must not move an unchanged cron registration.
		row := db.Model(&model.ScheduledJob{}).Where("id = ?", id)
		if err := row.Session(&gorm.Session{}).Update("last_run_at", time.Now()).Error; err != nil {
			t.Fatal(err)
		}
		waitForRefresh()
		if requireCron(t, a, "original", "0 3 * * *") != aID || requireCron(t, b, "original", "0 3 * * *") != bID {
			t.Fatal("execution bookkeeping replaced an unchanged registration")
		}

		if err := row.Session(&gorm.Session{}).Updates(map[string]any{"name": "renamed", "cron_expr": "30 5 * * *"}).Error; err != nil {
			t.Fatal(err)
		}
		b.RefreshJob(id)
		requireCron(t, b, "renamed", "30 5 * * *")
		waitForRefresh()
		requireCron(t, a, "renamed", "30 5 * * *")

		if err := row.Session(&gorm.Session{}).Update("enabled", false).Error; err != nil {
			t.Fatal(err)
		}
		a.RefreshJob(id)
		waitForRefresh()
		if len(a.sch.Jobs()) != 0 || len(b.sch.Jobs()) != 0 {
			t.Fatal("disabled job is still registered")
		}

		if err := row.Session(&gorm.Session{}).Update("enabled", true).Error; err != nil {
			t.Fatal(err)
		}
		waitForRefresh()
		requireCron(t, a, "renamed", "30 5 * * *")
		requireCron(t, b, "renamed", "30 5 * * *")
		if err := row.Delete(&model.ScheduledJob{}).Error; err != nil {
			t.Fatal(err)
		}
		b.RefreshJob(id)
		waitForRefresh()
		if len(a.sch.Jobs()) != 0 || len(b.sch.Jobs()) != 0 {
			t.Fatal("deleted job is still registered")
		}
	})
}

func TestCronFireClaimsOneReplica(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		fired := make(chan string, 2)
		replicas := []*Scheduler{
			newReplica(t, db, Registry{"test": {Handler: func(context.Context) error { fired <- "A"; return nil }}}),
			newReplica(t, db, Registry{"test": {Handler: func(context.Context) error { fired <- "B"; return nil }}}),
		}
		job := model.ScheduledJob{Name: "replicated", Handler: "test", Enabled: true, CronExpr: "CRON_TZ=UTC * * * * *"}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		for _, s := range replicas {
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		time.Sleep(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		synctest.Wait()
		if len(fired) != 1 {
			t.Fatalf("%d replicas executed the same cron tick, want 1", len(fired))
		}
		var executions int64
		if err := db.Model(&model.JobExecution{}).Where("job_id = ?", job.ID).Count(&executions).Error; err != nil {
			t.Fatal(err)
		}
		if executions != 1 {
			t.Fatalf("recorded %d executions for one cron tick", executions)
		}
	})
}

type laggingCronClock struct {
	clockwork.Clock
	first sync.Once
	delay time.Duration
}

func (c *laggingCronClock) AfterFunc(delay time.Duration, f func()) clockwork.Timer {
	c.first.Do(func() { delay += c.delay })
	return c.Clock.AfterFunc(delay, f)
}

func TestLateCronOccurrenceAcrossReplicas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		testLateOccurrence(t, db, db)
	})
}

func TestPostgresCronOccurrenceAcrossReplicas(t *testing.T) {
	dsn := os.Getenv("ZKIT_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ZKIT_TEST_POSTGRES_DSN must point to a dedicated test database")
	}
	synctest.Test(t, func(t *testing.T) {
		open := func() *gorm.DB {
			db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sqlDB.Close() })
			return db
		}
		a, b := open(), open()
		if err := database.Migrate(a, nil); err != nil {
			t.Fatal(err)
		}
		testLateOccurrence(t, a, b)
	})
}

func testLateOccurrence(t *testing.T, dbA, dbB *gorm.DB) {
	t.Helper()
	fired := make(chan string, 8)
	key := "replicated_" + uuid.NewString()
	registry := func(replica string) Registry {
		return Registry{key: {Handler: func(context.Context) error { fired <- replica; return nil }}}
	}
	job := model.ScheduledJob{Name: key, Handler: key, Enabled: true, CronExpr: "CRON_TZ=UTC * * * * *"}
	if err := dbA.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dbA.Where("job_id = ?", job.ID).Delete(&model.JobExecution{}).Error; err != nil {
			t.Error(err)
		}
		if err := dbA.Unscoped().Delete(&job).Error; err != nil {
			t.Error(err)
		}
	})
	const lag = 45 * time.Second
	lateClock := &laggingCronClock{Clock: clockwork.NewRealClock(), delay: lag}
	a := newReplica(t, dbA, registry("A"))
	b := newReplica(t, dbB, registry("B"), gocron.WithClock(lateClock))
	start := func(replica *Scheduler) {
		if err := replica.Start(); err != nil {
			t.Fatal(err)
		}
	}
	start(a)
	start(b)
	synctest.Wait()
	first := time.Now().UTC().Truncate(time.Minute).Add(time.Minute)
	assertExecutions := func(at time.Time, want int) {
		t.Helper()
		time.Sleep(time.Until(at))
		synctest.Wait()
		var recorded int64
		if err := dbA.Model(&model.JobExecution{}).Where("job_id = ?", job.ID).Count(&recorded).Error; err != nil {
			t.Fatal(err)
		}
		if len(fired) != want || recorded != int64(want) {
			t.Fatalf("at planned tick %+v after first: handler calls=%d, records=%d, want %d of each", at.Sub(first), len(fired), recorded, want)
		}
	}
	assertExecutions(first, 1)
	if err := a.Shutdown(); err != nil {
		t.Fatal(err)
	}
	start(newReplica(t, dbA, registry("A restarted")))
	assertExecutions(first.Add(lag), 1) // B finally dispatches the first occurrence.
	requireCron(t, b, key, job.CronExpr)
	next, err := b.sch.Jobs()[0].NextRun()
	if err != nil || !next.Equal(first.Add(time.Minute)) {
		t.Fatalf("late replica did not advance past the duplicate: next=%s err=%v", next, err)
	}
	assertExecutions(first.Add(time.Minute), 2) // Both replicas reach the next tick.
}

func TestIntervalCronSharesPhaseAcrossReplicaStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		fired := make(chan struct{}, 4)
		registry := Registry{"test": {Handler: func(context.Context) error { fired <- struct{}{}; return nil }}}
		job := model.ScheduledJob{Name: "interval", Handler: "test", Enabled: true, CronExpr: "@every 5s"}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		a := newReplica(t, db, registry)
		if err := a.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		b := newReplica(t, db, registry)
		if err := b.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if len(fired) != 1 {
			t.Fatalf("replicas reached %d handler calls before the second interval, want 1", len(fired))
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(fired) != 2 {
			t.Fatalf("replicas reached %d handler calls after the second interval, want 2", len(fired))
		}
	})
}

func TestStaleCronCallbacksDoNotFire(t *testing.T) {
	for _, tt := range []struct {
		name          string
		updates       map[string]any
		disableBefore bool
		removed       bool
	}{
		{name: "renamed", updates: map[string]any{"name": "renamed"}},
		{name: "new cron", updates: map[string]any{"cron_expr": "30 5 * * *"}},
		{name: "new handler", updates: map[string]any{"handler": "other"}},
		{name: "re-enabled before refresh", updates: map[string]any{"enabled": true}, disableBefore: true},
		{name: "disabled", updates: map[string]any{"enabled": false}, removed: true},
		{name: "deleted", removed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newJobDB(t)
			handler := func(context.Context) error { return nil }
			registry := Registry{"test": {Handler: handler}, "other": {Handler: handler}}
			a, b := newReplica(t, db, registry), newReplica(t, db, registry)
			id := insertJob(t, db, "original", "test")
			a.RefreshJob(id)
			b.RefreshJob(id)
			requireCron(t, b, "original", "0 3 * * *")

			q := db.Model(&model.ScheduledJob{}).Where("id = ?", id)
			if tt.updates == nil {
				if err := q.Delete(&model.ScheduledJob{}).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				if tt.disableBefore {
					if err := q.Session(&gorm.Session{}).Updates(map[string]any{"enabled": false, "schedule_revision": gorm.Expr("schedule_revision + 1")}).Error; err != nil {
						t.Fatal(err)
					}
				}
				tt.updates["schedule_revision"] = gorm.Expr("schedule_revision + 1")
				if err := q.Updates(tt.updates).Error; err != nil {
					t.Fatal(err)
				}
			}
			a.RefreshJob(id)
			// Replica B is still on its old snapshot when its cron callback fires.
			ctx := context.Background()
			planned := time.Now().UTC().Truncate(time.Minute)
			if err := claimScheduled(ctx, db, b.jobs[id].schedule, planned); !errors.Is(err, errScheduleNotClaimed) {
				t.Fatalf("obsolete callback was not rejected: %v", err)
			}
			if !tt.removed {
				if err := claimScheduled(ctx, db, a.jobs[id].schedule, planned); err != nil {
					t.Fatalf("current schedule could not claim its tick after the obsolete callback: %v", err)
				}
			}
		})
	}
}

func TestLocalCronRefreshWinsOverStaleSnapshot(t *testing.T) {
	db := newJobDB(t)
	s := newReplica(t, db, Registry{"test": {Handler: func(context.Context) error { return nil }}})
	id := insertJob(t, db, "original", "test")
	s.RefreshJob(id)
	snapshotRead, releaseSnapshot := make(chan struct{}), make(chan struct{})
	if err := db.Callback().Query().After("gorm:after_query").Register("hold_cron_snapshot", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*[]jobSchedule); ok {
			close(snapshotRead)
			<-releaseSnapshot
		}
	}); err != nil {
		t.Fatal(err)
	}
	reloadDone := make(chan error, 1)
	go func() { reloadDone <- s.reload() }()
	select {
	case <-snapshotRead:
	case err := <-reloadDone:
		t.Fatalf("reload returned before reading snapshot: %v", err)
	}
	if err := db.Model(&model.ScheduledJob{}).Where("id = ?", id).Update("name", "latest").Error; err != nil {
		close(releaseSnapshot)
		t.Fatal(err)
	}

	// If refresh can proceed during the paused read, finish it before letting
	// the old snapshot apply. Otherwise release the read so refresh can proceed.
	if s.mu.TryLock() {
		s.mu.Unlock()
		s.RefreshJob(id)
		close(releaseSnapshot)
	} else {
		close(releaseSnapshot)
		s.RefreshJob(id)
	}
	if err := <-reloadDone; err != nil {
		t.Fatalf("reload: %v", err)
	}
	requireCron(t, s, "latest", "0 3 * * *")
}

func TestSchedulerShutdownCancelsRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		s := newReplica(t, db, nil)
		refreshing := make(chan struct{})
		started := make(chan struct{})
		if err := db.Callback().Query().Before("gorm:query").Register("hold_until_shutdown", func(tx *gorm.DB) {
			select {
			case <-started:
				close(refreshing)
				<-tx.Statement.Context.Done()
			default: // Let the synchronous initial load complete.
			}
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		close(started)
		synctest.Wait()
		time.Sleep(refreshInterval)
		<-refreshing
		if err := s.Shutdown(); err != nil {
			t.Fatal(err)
		}
		if err := s.Start(); !errors.Is(err, context.Canceled) {
			t.Fatalf("Start after shutdown returned %v, want context.Canceled", err)
		}
	})
}
