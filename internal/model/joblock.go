package model

import "time"

// JobLock represents the legacy lease table retained by historical migrations.
// Scheduled jobs now claim their planned occurrence on ScheduledJob itself.
type JobLock struct {
	LockKey    string    `gorm:"column:lock_key;primaryKey"`
	Owner      string    `gorm:"column:owner"`
	AcquiredAt time.Time `gorm:"column:acquired_at"`
	ExpiresAt  time.Time `gorm:"column:expires_at;index"`
}
