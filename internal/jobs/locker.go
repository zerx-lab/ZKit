package jobs

import (
	"context"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/zerx-lab/zkit/internal/model"
)

var (
	errLockHeld         = errors.New("job lease already held")
	errObsoleteSchedule = errors.New("job schedule no longer current")
)

// dbLocker backs scheduled runs with leases on immutable job IDs. Locks are
// released only by TTL expiry, which tolerates clock skew between replicas.
//
// Constraint: ttl must satisfy maxClockSkew (NTP < 1s) < ttl < the smallest
// cron interval (60s for 5-field CronJob). Built-in cleanup jobs run sub-second,
// far below the 30s ttl, so no in-flight job is double-fired. A new job whose
// runtime exceeds the ttl, deployed multi-replica, requires raising the ttl.
type dbLocker struct {
	db    *gorm.DB
	owner string
	ttl   time.Duration
}

// claim validates the scheduled callback and acquires its lease in one
// transaction. A stale callback cannot consume the current schedule's lease.
func (l *dbLocker) claim(ctx context.Context, job jobSchedule) error {
	key := "scheduled-job:" + strconv.FormatUint(job.ID, 10)
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Start with a write so SQLite does not need to upgrade a read lock.
		// On conflict this leaves the existing lease untouched.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&model.JobLock{LockKey: key, ExpiresAt: time.Unix(0, 0)}).Error; err != nil {
			return err
		}
		// Serialize admission with job updates and deletion. SQLite already
		// holds the database write lock from the insert above.
		var current jobSchedule
		err := enabledSchedules(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", job.ID).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errObsoleteSchedule
		}
		if err != nil {
			return err
		}
		if current != job {
			return errObsoleteSchedule
		}
		now := time.Now()
		res := tx.Model(&model.JobLock{}).
			Where("lock_key = ? AND expires_at < ?", key, now).
			Updates(map[string]any{"owner": l.owner, "acquired_at": now, "expires_at": now.Add(l.ttl)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errLockHeld
		}
		return nil
	})
}
