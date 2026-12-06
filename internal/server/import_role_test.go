package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestImportUsersDelegatedRoleAssignment(t *testing.T) {
	db := newExportTestDB(t, &model.OperationLog{}, &model.Role{}, &model.User{}, &model.UserRole{})
	for _, code := range []string{model.RoleUser, model.RoleAdmin, "user_manager"} {
		if err := db.Create(&model.Role{Code: code, Name: code}).Error; err != nil {
			t.Fatal(err)
		}
	}
	admin := model.User{Email: "admin@example.com", Status: true, PasswordHash: "unused"}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserRole{UserID: admin.ID, RoleCode: model.RoleAdmin}).Error; err != nil {
		t.Fatal(err)
	}
	enforcer, err := casbin.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := casbin.UpdatePolicies(t.Context(), db, func(tx *gorm.DB) error {
		return casbin.SetRoleProcedures(tx, "user_manager", []string{zerxv1connect.UserServiceCreateUserProcedure})
	}); err != nil {
		t.Fatal(err)
	}
	writer := newOpLogWriter(db, slog.Default())
	t.Cleanup(func() { _ = writer.Close(context.Background()) })
	issuer := auth.NewIssuer(config.JWTConfig{Secret: "test", AccessTTL: time.Minute})
	handler := importUsersHandler(issuer, enforcer, db, auth.NewPolicy(config.PasswordPolicyConfig{MinLength: 8}), writer)
	post := func(actorID uint64, role, emailPrefix string) importSummary {
		t.Helper()
		token, err := issuer.IssueAccess(actorID, []string{role})
		if err != nil {
			t.Fatal(err)
		}
		xf := excelize.NewFile()
		defer func() { _ = xf.Close() }()
		sheet := xf.GetSheetName(0)
		setRow(xf, sheet, 1, "email", "name", "password", "roles")
		setRow(xf, sheet, 2, emailPrefix+"-admin@example.com", "Admin", "validPass8", "user; admin")
		setRow(xf, sheet, 3, emailPrefix+"-user@example.com", "User", "validPass8", "user; user")
		buf, err := xf.WriteToBuffer()
		if err != nil {
			t.Fatal(err)
		}
		res := postUpload(t, handler, token, "users.xlsx", buf.String())
		if res.Code != http.StatusOK {
			t.Fatalf("import HTTP %d: %s", res.Code, res.Body.String())
		}
		var summary importSummary
		if err := json.NewDecoder(res.Body).Decode(&summary); err != nil {
			t.Fatal(err)
		}
		return summary
	}
	for _, tc := range []struct{ role, prefix string }{{"user_manager", "delegated"}, {model.RoleAdmin, "stale"}} {
		summary := post(admin.ID+1, tc.role, tc.prefix)
		if summary.Created != 1 || len(summary.Failed) != 1 || summary.Failed[0].Row != 2 {
			t.Fatalf("%s import: %+v", tc.prefix, summary)
		}
	}
	if summary := post(admin.ID, model.RoleAdmin, "trusted"); summary.Created != 2 || len(summary.Failed) != 0 {
		t.Fatalf("active admin import: %+v", summary)
	}
	var admins []string
	if err := db.Model(&model.User{}).Where("id IN (?)", db.Model(&model.UserRole{}).Select("user_id").Where("role_code = ?", model.RoleAdmin)).Order("email").Pluck("email", &admins).Error; err != nil {
		t.Fatal(err)
	}
	if len(admins) != 2 || admins[0] != admin.Email || admins[1] != "trusted-admin@example.com" {
		t.Fatalf("imported admin accounts: %v", admins)
	}
}
