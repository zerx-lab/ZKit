package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestImportUsersWorkbook(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.OperationLog{}, &model.Role{}, &model.User{}, &model.UserRole{}); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{model.RoleUser, model.RoleAdmin} {
		if err := db.Create(&model.Role{Code: code, Name: code}).Error; err != nil {
			t.Fatal(err)
		}
	}
	issuer := auth.NewIssuer(config.JWTConfig{Secret: "test", AccessTTL: time.Minute})
	token, err := issuer.IssueAccess(1, []string{model.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/import/users/template", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	importUsersTemplateHandler(issuer, nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("download template: %d", rec.Code)
	}
	writer := newOpLogWriter(db, slog.Default())
	t.Cleanup(func() { _ = writer.Close(context.Background()) })
	importFile := importUsersHandler(issuer, nil, db, auth.NewPolicy(config.PasswordPolicyConfig{MinLength: 8}), writer)
	post := func(content string) importSummary {
		t.Helper()
		res := postUpload(t, importFile, token, "users.xlsx", content)
		var summary importSummary
		if res.Code != http.StatusOK {
			t.Fatalf("import: %d %s", res.Code, res.Body.String())
		}
		if err := json.NewDecoder(res.Body).Decode(&summary); err != nil {
			t.Fatal(err)
		}
		return summary
	}
	if summary := post(rec.Body.String()); summary.Created != 0 || len(summary.Failed) != 0 {
		t.Fatalf("untouched template must import no accounts: %+v", summary)
	}
	xf, err := excelize.OpenReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = xf.Close() })
	sheet := xf.GetSheetName(0)
	setRow(xf, sheet, 2, " ", "  ")
	setRow(xf, sheet, 3, "", "Missing email", "validPass8", model.RoleUser)
	setRow(xf, sheet, 4, "invalid@@example.com", "Invalid email", "validPass8", model.RoleUser)
	setRow(xf, sheet, 5, "valid@example.com", "Valid", "validPass8", model.RoleUser)
	buf, err := xf.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	summary := post(buf.String())
	if summary.Created != 1 || len(summary.Failed) != 2 || summary.Failed[0].Row != 3 || summary.Failed[1].Row != 4 || summary.Failed[0].Reason == "" || summary.Failed[1].Reason == "" {
		t.Fatalf("unexpected import summary: %+v", summary)
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	var entries []model.OperationLog
	if err := db.Order("id ASC").Find(&entries).Error; err != nil || len(entries) != 2 {
		t.Fatalf("import operation logs = %v, err = %v", entries, err)
	}
	for _, entry := range entries {
		if entry.UserID != 1 || entry.Method != "ImportUsers" {
			t.Fatalf("unexpected import audit: %+v", entry)
		}
	}
	if entries[0].Status != "ok" || entries[1].Status != "partial" || entries[1].Detail != `{"created":1,"failed":2}` {
		t.Fatalf("unexpected row outcomes: %+v", entries)
	}
	var emails []string
	if err := db.Model(&model.User{}).Pluck("email", &emails).Error; err != nil || !slices.Equal(emails, []string{"valid@example.com"}) {
		t.Fatalf("imported emails = %v, err=%v", emails, err)
	}
}
