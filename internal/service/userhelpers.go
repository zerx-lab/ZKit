package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/zerx-lab/zkit/internal/model"
)

// auditJSON marshals an audit-detail map; on error returns an empty object.
func auditJSON(v map[string]any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// userRoleCodes returns the role codes assigned to a user.
func userRoleCodes(ctx context.Context, db *gorm.DB, userID uint64) ([]string, error) {
	rows, err := gorm.G[model.UserRole](db).Where("user_id = ?", userID).Find(ctx)
	if err != nil {
		return nil, err
	}
	codes := make([]string, 0, len(rows))
	for i := range rows {
		codes = append(codes, rows[i].RoleCode)
	}

	return codes, nil
}

// rolesByUserIDs returns a map of user ID to role codes for the given users
// (single query, avoiding N+1).
func rolesByUserIDs(ctx context.Context, db *gorm.DB, ids []uint64) (map[uint64][]string, error) {
	out := make(map[uint64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := gorm.G[model.UserRole](db).Where("user_id IN ?", ids).Find(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].UserID] = append(out[rows[i].UserID], rows[i].RoleCode)
	}

	return out, nil
}

// totpEnabledByUserIDs returns a map of user ID to TOTP-enabled state.
func totpEnabledByUserIDs(ctx context.Context, db *gorm.DB, ids []uint64) (map[uint64]bool, error) {
	out := make(map[uint64]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := gorm.G[model.UserTOTP](db).Where("user_id IN ? AND enabled = ?", ids, true).Find(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].UserID] = true
	}

	return out, nil
}

func lookupUserTOTP(ctx context.Context, db *gorm.DB, userID uint64) (model.UserTOTP, error) {
	t, err := gorm.G[model.UserTOTP](db).Where("user_id = ?", userID).First(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.UserTOTP{}, nil
	}
	return t, err
}

// userTOTPEnabled reports whether a single user has 2FA enabled.
func userTOTPEnabled(ctx context.Context, db *gorm.DB, userID uint64) (bool, error) {
	t, err := lookupUserTOTP(ctx, db, userID)
	return t.Enabled, err
}

// rolesExist reports whether every code is present in the roles table.
func rolesExist(ctx context.Context, db *gorm.DB, codes []string) (bool, error) {
	if len(codes) == 0 {
		return false, nil
	}
	n, err := gorm.G[model.Role](db).Where("code IN ?", codes).Count(ctx, "code")
	if err != nil {
		return false, err
	}

	return int(n) == len(unique(codes)), nil
}

func unique(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}

	return out
}

// savePendingTOTP starts or replaces an unused enrollment without changing an active factor.
func savePendingTOTP(ctx context.Context, db *gorm.DB, userID uint64, secret string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&model.UserTOTP{UserID: userID, Secret: secret}).Error; err != nil {
			return err
		}
		// Use a conditional UPDATE since MySQL does not support an upsert WHERE clause.
		res := tx.Model(&model.UserTOTP{}).Where("user_id = ? AND enabled = ?", userID, false).
			Updates(map[string]any{"secret": secret, "last_used_step": 0, "confirmed_at": nil})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			var factor model.UserTOTP
			if err := tx.Select("enabled").Where("user_id = ?", userID).First(&factor).Error; err != nil {
				return err
			}
			if factor.Enabled {
				return errTOTPAlreadyEnabled
			}
		}
		return nil
	})
}

// encodePNG encodes an image to PNG bytes.
func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
