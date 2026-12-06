package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestOfflineAdminBootstrapAndRecovery(t *testing.T) {
	t.Setenv("APP_ENV", "prod")
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("AUTH_DISABLE_PUBLIC_BOOTSTRAP", "true")
	t.Setenv("DB_DRIVER", "sqlite")
	dsn := filepath.Join(t.TempDir(), "offline.db")
	t.Setenv("DB_DSN", dsn)
	var out bytes.Buffer
	const email = "owner@example.com"
	run := func(pass string, args ...string) error {
		return runAdmin(t.Context(), args, strings.NewReader(pass+"\n"), &out)
	}
	if err := run("oldPassword1", "bootstrap", "--email", email, "--name", "Owner"); err != nil {
		t.Fatalf("offline bootstrap: %v", err)
	}
	if err := run("newPassword2", "bootstrap", "--email", "other@example.com", "--name", "Other"); err == nil {
		t.Fatal("offline bootstrap accepted initialized database")
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	var owner model.User
	if err := db.Where("email = ?", email).Take(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := run("newPassword2", "recover", "--email", "other@example.com", "--name", "Other"); err == nil {
		t.Fatal("recovery created a new admin while an active admin remained")
	}
	for _, row := range []any{
		&model.UserSession{ID: "old-session", UserID: owner.ID, ExpiresAt: time.Now().Add(time.Hour)},
		&model.UserTOTP{UserID: owner.ID, Secret: "test", Enabled: true},
		&model.TOTPRecoveryCode{UserID: owner.ID, CodeHash: "test"},
		&model.PasswordResetToken{UserID: owner.ID, TokenHash: "test", ExpiresAt: time.Now().Add(time.Hour)},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&owner).Update("status", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := run("newPassword2", "recover", "--email", email); err != nil {
		t.Fatalf("recover disabled administrator: %v", err)
	}
	if err := db.First(&owner).Error; err != nil || !owner.Status || auth.Verify(owner.PasswordHash, "newPassword2") != nil {
		t.Fatalf("recovered account status=%v, query error=%v", owner.Status, err)
	}
	for _, credentials := range []any{&model.UserSession{}, &model.UserTOTP{}, &model.TOTPRecoveryCode{}, &model.PasswordResetToken{}} {
		var remaining int64
		if err := db.Model(credentials).Where("user_id = ?", owner.ID).Count(&remaining).Error; err != nil || remaining != 0 {
			t.Fatalf("credentials %T remaining=%d, err=%v", credentials, remaining, err)
		}
	}
	if err := db.Delete(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := run("replacement1", "recover", "--email", "replacement@example.com", "--name", "Replacement"); err != nil {
		t.Fatalf("recover orphaned site: %v", err)
	}
	var replacement model.User
	if err := db.Where("email = ?", "replacement@example.com").Take(&replacement).Error; err != nil {
		t.Fatal(err)
	}
	var membership model.UserRole
	if err := db.Where("user_id = ? AND role_code = ?", replacement.ID, model.RoleAdmin).Take(&membership).Error; err != nil {
		t.Fatalf("replacement admin membership: %v", err)
	}
	if strings.Contains(out.String(), "Password") || strings.Contains(out.String(), "replacement1") {
		t.Fatal("CLI wrote supplied password to stdout")
	}
}
