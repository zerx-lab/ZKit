package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/database"
	"github.com/zerx-lab/zkit/internal/model"
)

func newJobDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// insertJob creates a ScheduledJob row and returns its ID.
func insertJob(t *testing.T, db *gorm.DB, name, handler string) uint64 {
	t.Helper()
	job := model.ScheduledJob{
		Name:     name,
		Handler:  handler,
		CronExpr: "0 3 * * *",
		Enabled:  true,
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("create job row: %v", err)
	}
	return job.ID
}

// pollExecution waits up to 2 s for a JobExecution row to appear for jobID.
func pollExecution(t *testing.T, db *gorm.DB, jobID uint64) model.JobExecution {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var exec model.JobExecution
		err := db.Where("job_id = ?", jobID).First(&exec).Error
		if err == nil {
			return exec
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for JobExecution row for job %d", jobID)
	return model.JobExecution{}
}

func TestRunNowOkHandler(t *testing.T) {
	db := newJobDB(t)

	called := make(chan struct{}, 1)
	registry := Registry{
		"test_ok": {
			Description: "succeeds",
			Handler: func(ctx context.Context) error {
				called <- struct{}{}
				return nil
			},
		},
	}

	sched, err := New(db, registry, slog.Default())
	if err != nil {
		t.Fatalf("New scheduler: %v", err)
	}

	jobID := insertJob(t, db, "myjob_ok", "test_ok")

	if err := sched.RunNow(jobID, "myjob_ok", "test_ok"); err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	// Wait for the goroutine to invoke the handler.
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not called within 2s")
	}

	exec := pollExecution(t, db, jobID)
	if exec.Status != "ok" {
		t.Errorf("JobExecution.Status = %q, want ok", exec.Status)
	}
	if exec.Error != "" {
		t.Errorf("JobExecution.Error = %q, want empty", exec.Error)
	}
}

// TestRunNowPanicHandler verifies a panicking handler is recovered: the
// execution is recorded as error (not crashing the goroutine/process).
func TestRunNowPanicHandler(t *testing.T) {
	db := newJobDB(t)

	registry := Registry{
		"test_panic": {
			Description: "panics",
			Handler: func(context.Context) error {
				panic("boom")
			},
		},
	}

	sched, err := New(db, registry, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New scheduler: %v", err)
	}

	jobID := insertJob(t, db, "myjob_panic", "test_panic")
	if err := sched.RunNow(jobID, "myjob_panic", "test_panic"); err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	exec := pollExecution(t, db, jobID)
	if exec.Status != "error" {
		t.Errorf("JobExecution.Status = %q, want error", exec.Status)
	}
	if exec.Error == "" {
		t.Error("JobExecution.Error empty, want panic message")
	}
}

func TestRunNowRejectsDisabledHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newJobDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		var runs int
		sched := newReplica(t, db, Registry{"plg_x_job": {Handler: func(context.Context) error { runs++; return nil }}})
		sched.SetHandlerEnabled(func(string) bool { return false })
		jobID := insertJob(t, db, "myjob_x", "plg_x_job")
		if err := sched.RunNow(jobID, "myjob_x", "plg_x_job"); !errors.Is(err, ErrHandlerDisabled) {
			t.Fatalf("RunNow = %v, want ErrHandlerDisabled", err)
		}
		synctest.Wait()
		if runs != 0 {
			t.Fatal("disabled plugin handler ran")
		}
		var n int64
		if err := db.Model(&model.JobExecution{}).Where("job_id = ?", jobID).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("disabled handler produced %d execution records, err=%v", n, err)
		}
	})
}

func TestRunNowErrorHandler(t *testing.T) {
	db := newJobDB(t)

	registry := Registry{
		"test_err": {
			Description: "always fails",
			Handler: func(ctx context.Context) error {
				return errors.New("something broke")
			},
		},
	}

	sched, err := New(db, registry, slog.Default())
	if err != nil {
		t.Fatalf("New scheduler: %v", err)
	}

	jobID := insertJob(t, db, "myjob_err", "test_err")

	if err := sched.RunNow(jobID, "myjob_err", "test_err"); err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	exec := pollExecution(t, db, jobID)
	if exec.Status != "error" {
		t.Errorf("JobExecution.Status = %q, want error", exec.Status)
	}
	if exec.Error == "" {
		t.Error("JobExecution.Error is empty, want non-empty message")
	}
}

func TestNewRegistry(t *testing.T) {
	db := newJobDB(t)
	reg := NewRegistry(db)

	if _, ok := reg["log_cleanup"]; !ok {
		t.Error("NewRegistry: missing log_cleanup handler")
	}
	if _, ok := reg["session_cleanup"]; !ok {
		t.Error("NewRegistry: missing session_cleanup handler")
	}
}
