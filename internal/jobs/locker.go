package jobs

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/model"
)

var errScheduleNotClaimed = errors.New("scheduled occurrence already claimed, overtaken, or obsolete")

// claimScheduled atomically advances the job's planned-time watermark. Older
// callbacks cannot replay after a later occurrence was admitted. The revision
// rejects callbacks from obsolete registrations without consuming a current tick.
func claimScheduled(ctx context.Context, db *gorm.DB, job jobSchedule, planned time.Time) error {
	planned = planned.UTC()
	result := db.WithContext(ctx).Model(&model.ScheduledJob{}).
		Where("id = ? AND enabled = ? AND schedule_revision = ?", job.ID, true, job.ScheduleRevision).
		Where("name = ? AND handler = ? AND cron_expr = ?", job.Name, job.Handler, job.CronExpr).
		Where("last_scheduled_at IS NULL OR last_scheduled_at < ?", planned).
		UpdateColumn("last_scheduled_at", planned)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errScheduleNotClaimed
	}
	return nil
}
