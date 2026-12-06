package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zerx-lab/zkit/internal/model"
)

func TestDBLockerMutualExclusion(t *testing.T) {
	db := newJobDB(t)
	a := &dbLocker{db: db, owner: "owner-a", ttl: 30 * time.Second}
	b := &dbLocker{db: db, owner: "owner-b", ttl: 30 * time.Second}
	ctx := context.Background()
	job := jobSchedule{ID: insertJob(t, db, "cleanup", "test"), Name: "cleanup", Handler: "test", CronExpr: "0 3 * * *", ScheduleRevision: 1}

	if err := a.claim(ctx, job); err != nil {
		t.Fatalf("claim on replica A: %v", err)
	}
	if err := b.claim(ctx, job); !errors.Is(err, errLockHeld) {
		t.Fatalf("replica B must skip while A's lease is active, got %v", err)
	}

	job.Name = "renamed"
	job.ScheduleRevision++
	if err := db.Model(&model.ScheduledJob{}).Where("id = ?", job.ID).
		Updates(map[string]any{"name": job.Name, "schedule_revision": job.ScheduleRevision}).Error; err != nil {
		t.Fatalf("rename job: %v", err)
	}
	if err := b.claim(ctx, job); !errors.Is(err, errLockHeld) {
		t.Fatalf("renaming a job must preserve its active lease, got %v", err)
	}

	other := jobSchedule{ID: insertJob(t, db, "other", job.Handler), Name: "other", Handler: job.Handler, CronExpr: job.CronExpr, ScheduleRevision: 1}
	if err := b.claim(ctx, other); err != nil {
		t.Fatalf("jobs using the same handler must have independent leases: %v", err)
	}

	if err := db.Model(&model.JobLock{}).Where("owner = ?", a.owner).
		Update("expires_at", time.Unix(0, 0)).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	if err := b.claim(ctx, job); err != nil {
		t.Fatalf("expired lease must be claimable: %v", err)
	}
}
