package service

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/jobs"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestUpdateJobAdvancesScheduleRevision(t *testing.T) {
	db := newTestDB(t)
	job := model.ScheduledJob{Name: "cleanup", Handler: "log_cleanup", CronExpr: "0 3 * * *", Enabled: true}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewJobService(db, nil, jobs.NewRegistry(db), nil)
	for _, enabled := range []bool{false, true} {
		if _, err := svc.UpdateJob(context.Background(), connect.NewRequest(&zerxv1.UpdateJobRequest{
			Id: job.ID, Name: job.Name, Handler: job.Handler, CronExpr: job.CronExpr, Enabled: enabled,
		})); err != nil {
			t.Fatalf("set enabled=%t: %v", enabled, err)
		}
	}
	var current model.ScheduledJob
	if err := db.First(&current, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !current.Enabled || current.ScheduleRevision != job.ScheduleRevision+2 {
		t.Fatalf("re-enabled job has enabled=%t and revision=%d, want enabled and revision=%d", current.Enabled, current.ScheduleRevision, job.ScheduleRevision+2)
	}
}

func TestRunJobNowChecksHandlerGateWithoutRequiringEnabledSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := newTestDB(t)
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		job := model.ScheduledJob{Name: "manual cleanup", Handler: "test_cleanup", CronExpr: "0 3 * * *", Enabled: false}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		var ran bool
		registry := jobs.Registry{job.Handler: {Handler: func(context.Context) error { ran = true; return nil }}}
		scheduler, err := jobs.New(db, registry, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := scheduler.Shutdown(); err != nil {
				t.Error(err)
			}
		})
		svc := NewJobService(db, scheduler, registry, nil)
		ctx := context.Background()
		run := func() error {
			_, err := svc.RunJobNow(ctx, connect.NewRequest(&zerxv1.RunJobNowRequest{Id: job.ID}))
			return err
		}
		scheduler.SetHandlerEnabled(func(string) bool { return false })
		if err := run(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("RunJobNow with disabled plugin = %v, want failed precondition", err)
		}
		synctest.Wait()
		if ran {
			t.Fatal("disabled plugin's handler ran")
		}

		scheduler.SetHandlerEnabled(func(string) bool { return true })
		if err := run(); err != nil {
			t.Fatalf("RunJobNow with enabled plugin and disabled schedule: %v", err)
		}
		synctest.Wait()
		if !ran {
			t.Fatal("manual run of disabled schedule did not invoke its handler")
		}
		var runs []model.JobExecution
		if err := db.Where("job_id = ?", job.ID).Find(&runs).Error; err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].Status != "ok" {
			t.Fatalf("want one successful manual execution, got %+v", runs)
		}
	})
}

func TestCreateDisabledJob(t *testing.T) {
	db := newTestDB(t)
	svc := NewJobService(db, nil, jobs.NewRegistry(db), nil)
	resp, err := svc.CreateJob(context.Background(), connect.NewRequest(&zerxv1.CreateJobRequest{
		Name:     "disabled cleanup",
		Handler:  "log_cleanup",
		CronExpr: "0 3 * * *",
		Enabled:  false,
	}))
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if resp.Msg.GetEnabled() {
		t.Fatal("create response enabled a disabled job")
	}
	var persisted model.ScheduledJob
	if err := db.First(&persisted, resp.Msg.GetId()).Error; err != nil {
		t.Fatalf("load created job: %v", err)
	}
	if persisted.Enabled {
		t.Fatal("disabled job was persisted as enabled")
	}
}
