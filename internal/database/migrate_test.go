package database

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/model"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

// TestMigrateSucceedsAndIsIdempotent verifies that Migrate runs on a fresh
// in-memory SQLite and that a second call is a no-op (idempotent).
func TestMigrateSucceedsAndIsIdempotent(t *testing.T) {
	db := openTestDB(t)

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	// Second run must not fail.
	if err := Migrate(db, nil); err != nil {
		t.Fatalf("second Migrate (idempotency): %v", err)
	}
}

// TestMigrateCreatesUserRolesTable checks that the user_roles table was created
// on a fresh database and that users.role column does NOT exist (it was only
// present in the old schema and is dropped by migration 0003).
func TestMigrateCreatesUserRolesTable(t *testing.T) {
	db := openTestDB(t)

	if err := Migrate(db, nil); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	if !db.Migrator().HasTable("user_roles") {
		t.Error("user_roles table not found after migrate")
	}

	if db.Migrator().HasColumn("users", "role") {
		t.Error("users.role column still exists after migrate (should have been dropped by 0003)")
	}
}

func TestMigrateBackfillsBuiltinJobIdentity(t *testing.T) {
	db := openTestDB(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	migrator := db.Migrator()
	if err := migrator.DropIndex(&model.ScheduledJob{}, "BuiltinKey"); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE scheduled_jobs DROP COLUMN builtin_key").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE scheduled_jobs DROP COLUMN last_scheduled_at").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM migrations WHERE id = ?", scheduledJobIdentityMigration.ID).Error; err != nil {
		t.Fatal(err)
	}
	legacy := []model.ScheduledJob{
		{Name: "legacy renamed logs", Handler: "log_cleanup", CronExpr: "0 5 * * *"},
		{Name: "legacy deleted sessions", Handler: "custom_cleanup", CronExpr: "0 5 * * *", Description: "清理已过期的用户会话"},
		{Name: "custom extra logs", Handler: "log_cleanup", CronExpr: "0 6 * * *", Enabled: true},
	}
	if err := db.Omit("BuiltinKey", "LastScheduledAt").Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&legacy[1]).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	if err := Seed(db, nil); err != nil {
		t.Fatal(err)
	}
	var jobs []model.ScheduledJob
	if err := db.Unscoped().Order("id ASC").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 4 {
		t.Fatalf("want original rows plus one previously unseeded job, got %+v", jobs)
	}
	for i, before := range legacy {
		after := jobs[i]
		if after.ID != before.ID || after.Name != before.Name || after.Handler != before.Handler ||
			after.CronExpr != before.CronExpr || after.Description != before.Description ||
			after.Enabled != before.Enabled || after.DeletedAt.Valid != before.DeletedAt.Valid ||
			!after.DeletedAt.Time.Equal(before.DeletedAt.Time) {
			t.Fatalf("legacy job changed: before=%+v after=%+v", before, after)
		}
	}
	if jobs[0].BuiltinKey == nil || *jobs[0].BuiltinKey != "log_cleanup" ||
		jobs[1].BuiltinKey == nil || *jobs[1].BuiltinKey != "session_cleanup" || jobs[2].BuiltinKey != nil {
		t.Fatalf("wrong built-in identities recovered: %+v", jobs)
	}
	if jobs[3].Handler != "auth_state_cleanup" || !jobs[3].Enabled {
		t.Fatalf("missing active built-in auth cleanup: %+v", jobs[3])
	}
}

func TestMigrateBackfillsJobRevision(t *testing.T) {
	db := openTestDB(t)
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	job := model.ScheduledJob{Name: "legacy", Handler: "log_cleanup", CronExpr: "0 3 * * *"}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	// Restore the previous scheduled_jobs schema while preserving its data.
	if err := db.Exec("ALTER TABLE scheduled_jobs DROP COLUMN schedule_revision").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM migrations WHERE id = ?", "0010_scheduled_job_revision").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	var migrated model.ScheduledJob
	if err := db.First(&migrated, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if migrated.ScheduleRevision != 1 || migrated.Enabled || migrated.Name != job.Name {
		t.Fatalf("legacy job changed unexpectedly: %+v", migrated)
	}
}
