package database

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/model"
)

var scheduledJobIdentityMigration = &gormigrate.Migration{
	ID:      "0011_scheduled_job_identity",
	Migrate: migrateScheduledJobIdentity,
}

func migrateScheduledJobIdentity(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ScheduledJob{}); err != nil {
		return err
	}
	// Historical jobs had no immutable identity. Prefer rows retaining their
	// default name or description, then match by handler for renamed jobs.
	// Include soft deletes and leave any existing schedules and histories intact.
	legacy := []struct{ key, name, description string }{
		{"log_cleanup", "每日日志清理", "清理 30 天前的操作日志与登录日志"},
		{"session_cleanup", "每日会话清理", "清理已过期的用户会话"},
		{"auth_state_cleanup", "认证状态清理", "清理过期的验证码与登录失败记录"},
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, byHandler := range []bool{false, true} {
			for _, seed := range legacy {
				query := tx.Unscoped().Select("id", "builtin_key").Where("builtin_key = ?", seed.key)
				if byHandler {
					query = query.Or("builtin_key IS NULL AND handler = ?", seed.key)
				} else {
					query = query.Or("builtin_key IS NULL AND (name = ? OR description = ?)", seed.name, seed.description)
				}
				var job model.ScheduledJob
				result := query.Order("CASE WHEN builtin_key IS NULL THEN 1 ELSE 0 END").Order("id ASC").Limit(1).Find(&job)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 0 && job.BuiltinKey == nil {
					if err := tx.Unscoped().Model(&job).UpdateColumn("builtin_key", seed.key).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}
