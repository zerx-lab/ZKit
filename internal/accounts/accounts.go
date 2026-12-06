// Package accounts owns invariants shared by account writers and the offline administrator CLI.
package accounts

import (
	"context"
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/model"
)

var ErrAdminRequired = errors.New("only an active administrator can manage administrator accounts or roles")

// Initialized treats historical accounts as evidence of an initialized site.
// User deletion always keeps the soft-deleted row.
func Initialized(ctx context.Context, db *gorm.DB) (bool, error) {
	return hasUser(db.WithContext(ctx).Unscoped())
}

// LockAdminMembership serializes bootstrap and administrator membership changes.
// Use the seeded, non-deletable admin role, and lock it before any transaction
// reads. A write also acquires the SQLite writer lock before taking a snapshot.
func LockAdminMembership(tx *gorm.DB) error {
	if result := tx.Model(&model.Role{}).Where("code = ?", model.RoleAdmin).
		UpdateColumn("builtin", gorm.Expr("builtin")); result.Error != nil {
		return result.Error
	} else if result.RowsAffected != 0 {
		return nil
	}
	// MySQL can report zero for a no-op UPDATE. Confirm its locked row exists.
	var role model.Role
	return tx.Select("id").Where("code = ?", model.RoleAdmin).Take(&role).Error
}

// HasActiveAdmin reports whether any current admin other than exceptID is active.
// Check under LockAdminMembership when relying on the result for a write.
func HasActiveAdmin(tx *gorm.DB, exceptID uint64) (bool, error) {
	return hasUser(tx.Where("id <> ? AND status = ? AND id IN (?)", exceptID, true,
		tx.Model(&model.UserRole{}).Select("user_id").Where("role_code = ?", model.RoleAdmin)))
}

// RequireActiveAdmin checks the caller's live membership for writes involving an
// administrator account or the admin role. The JWT is necessary but can be stale.
func RequireActiveAdmin(tx *gorm.DB, claims *auth.Claims) error {
	if claims == nil || !slices.Contains(claims.Roles, model.RoleAdmin) {
		return ErrAdminRequired
	}
	active, err := hasUser(tx.Where("id = ? AND status = ? AND id IN (?)", claims.UserID, true,
		tx.Model(&model.UserRole{}).Select("user_id").Where("role_code = ?", model.RoleAdmin)))
	if err != nil {
		return err
	}
	if !active {
		return ErrAdminRequired
	}
	return nil
}

// Create maps a duplicate user key to gorm.ErrDuplicatedKey across all drivers.
func Create(tx *gorm.DB, user *model.User) error {
	err := tx.Create(user).Error
	if translator, ok := tx.Dialector.(gorm.ErrorTranslator); err != nil && ok {
		return translator.Translate(err)
	}
	return err
}

func hasUser(db *gorm.DB) (bool, error) {
	var user model.User
	err := db.Select("id").Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}
