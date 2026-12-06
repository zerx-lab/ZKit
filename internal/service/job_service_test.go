package service

import (
	"context"
	"testing"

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
