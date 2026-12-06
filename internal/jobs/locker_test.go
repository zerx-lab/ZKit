package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zerx-lab/zkit/internal/model"
)

func TestScheduledClaimsPersistAcrossRename(t *testing.T) {
	db := newJobDB(t)
	ctx := context.Background()
	first := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	job := jobSchedule{ID: insertJob(t, db, "cleanup", "test"), Name: "cleanup", Handler: "test", CronExpr: "0 3 * * *", ScheduleRevision: 1}

	if err := claimScheduled(ctx, db, job, first); err != nil {
		t.Fatalf("claim first tick: %v", err)
	}
	job.Name = "renamed"
	job.ScheduleRevision++
	if err := db.Model(&model.ScheduledJob{}).Where("id = ?", job.ID).
		Updates(map[string]any{"name": job.Name, "schedule_revision": job.ScheduleRevision}).Error; err != nil {
		t.Fatalf("rename job: %v", err)
	}
	if err := claimScheduled(ctx, db, job, first.In(time.FixedZone("UTC+1", 3600))); !errors.Is(err, errScheduleNotClaimed) {
		t.Fatalf("renaming must not allow replay of the same instant, got %v", err)
	}

	other := jobSchedule{ID: insertJob(t, db, "other", job.Handler), Name: "other", Handler: job.Handler, CronExpr: job.CronExpr, ScheduleRevision: 1}
	if err := claimScheduled(ctx, db, other, first); err != nil {
		t.Fatalf("jobs using the same handler must have independent occurrences: %v", err)
	}
	if err := claimScheduled(ctx, db, job, first.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("next tick must be claimable: %v", err)
	}
	if err := claimScheduled(ctx, db, job, first); !errors.Is(err, errScheduleNotClaimed) {
		t.Fatalf("a late callback cannot replay a previous tick, got %v", err)
	}
}
