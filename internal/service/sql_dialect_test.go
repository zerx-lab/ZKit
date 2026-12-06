package service

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/database"
	"github.com/zerx-lab/zkit/internal/model"
)

// The MySQL DSN must point to a dedicated database without accounts. Bootstrap
// and query fixtures roll back, so the next run also covers startup on restart.
func TestCatalogAndAuditQueries(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql"} {
		t.Run(engine, func(t *testing.T) {
			dsn := ":memory:"
			if engine == "mysql" {
				dsn = os.Getenv("ZKIT_TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("set ZKIT_TEST_MYSQL_DSN for MySQL compatibility acceptance")
				}
			}
			db, err := database.Open(config.DBConfig{Driver: engine, DSN: dsn, MaxOpenConns: 1, MaxIdleConns: 1}, "test")
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			if err := database.Migrate(db, nil); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			if err := database.Seed(db, nil); err != nil {
				t.Fatalf("seed: %v", err)
			}
			tx := db.Begin()
			if tx.Error != nil {
				t.Fatal(tx.Error)
			}
			t.Cleanup(func() { _ = tx.Rollback().Error })
			prefix := uuid.NewString()
			testDialectAuth(t, tx, prefix)

			apis := []model.API{{Group: "B", Procedure: prefix + "A"}, {Group: "A", Procedure: prefix + "Z"}, {Group: "A", Procedure: prefix + "C"}}
			if err := tx.Create(&apis).Error; err != nil {
				t.Fatal(err)
			}
			catalog, err := NewApiService(tx).ListApis(t.Context(), connect.NewRequest(&zerxv1.ListApisRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			var selected []uint64
			seededLogin := 0
			for _, api := range catalog.Msg.GetApis() {
				if api.GetProcedure() == zerxv1connect.AuthServiceLoginProcedure {
					seededLogin++
				}
				if api.GetId() == apis[0].ID || api.GetId() == apis[1].ID || api.GetId() == apis[2].ID {
					selected = append(selected, api.GetId())
				}
			}
			if seededLogin != 1 {
				t.Fatalf("catalog has %d seeded Login entries, want 1", seededLogin)
			}
			if !slices.Equal(selected, []uint64{apis[2].ID, apis[1].ID, apis[0].ID}) {
				t.Fatalf("catalog order %v, want group then procedure", selected)
			}

			longProcedure := "/" + strings.Repeat("p", 200) + ".TestService/" + prefix
			logs := []model.OperationLog{{Procedure: longProcedure, Status: "error"}, {UserEmail: prefix + "@example.com", Status: "ok"}, {Procedure: "Unrelated", Status: "error"}}
			if err := tx.Create(&logs).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewLogService(tx)
			operations, err := svc.ListOperationLogs(t.Context(), connect.NewRequest(&zerxv1.ListOperationLogsRequest{Keyword: prefix}))
			if err != nil {
				t.Fatal(err)
			}
			var ids []uint64
			for _, row := range operations.Msg.GetLogs() {
				ids = append(ids, row.GetId())
			}
			if want := []uint64{logs[1].ID, logs[0].ID}; operations.Msg.GetTotal() != 2 || !slices.Equal(ids, want) {
				t.Fatalf("operation logs = %v (total %d), want %v", ids, operations.Msg.GetTotal(), want)
			}
			errors, err := svc.ListErrorLogs(t.Context(), connect.NewRequest(&zerxv1.ListErrorLogsRequest{Keyword: prefix}))
			if err != nil {
				t.Fatal(err)
			}
			rows := errors.Msg.GetLogs()
			if errors.Msg.GetTotal() != 1 || len(rows) != 1 || rows[0].GetId() != logs[0].ID || rows[0].GetProcedure() != longProcedure {
				t.Fatalf("error logs = %v (total %d), want the complete failed procedure", rows, errors.Msg.GetTotal())
			}
		})
	}
}

func testDialectAuth(t *testing.T, db *gorm.DB, prefix string) {
	t.Helper()
	// The address is valid and longer than MySQL's implicit VARCHAR(191).
	email := prefix + "@" + strings.Repeat(strings.Repeat("a", 58)+".", 3) + "example.com"
	const password = "password1"
	svc := newAuthService(t, db, config.AuthConfig{CaptchaThreshold: 2, LockThreshold: 5, LockFor: time.Hour})
	registered, err := svc.Register(t.Context(), connect.NewRequest(&zerxv1.RegisterRequest{Email: email, Name: "Admin", Password: password}))
	if err != nil {
		t.Fatalf("first registration: %v", err)
	}
	user := registered.Msg.GetUser()
	if user.GetEmail() != email || !slices.Equal(user.GetRoles(), []string{model.RoleAdmin}) {
		t.Fatalf("first account = email %q, roles %v, want %q and admin", user.GetEmail(), user.GetRoles(), email)
	}
	if _, err := svc.Login(t.Context(), connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: "wrong-password"})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("wrong password: %v, want unauthenticated", err)
	}
	attempts, err := gorm.G[model.LoginAttempt](db).Where("attempt_key LIKE ?", email+"|%").Count(t.Context(), "attempt_key")
	if err != nil || attempts != 1 {
		t.Fatalf("persisted login attempts = %d, err = %v, want 1", attempts, err)
	}
	loggedIn, err := svc.Login(t.Context(), connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: password}))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if loggedIn.Msg.GetUser().GetId() != user.GetId() || !slices.Equal(loggedIn.Msg.GetUser().GetRoles(), []string{model.RoleAdmin}) ||
		loggedIn.Msg.GetAccessToken() == "" || loggedIn.Msg.GetSessionId() == "" {
		t.Fatal("login did not return the registered administrator and a session")
	}

	// Register and Login write logs asynchronously. Wait for all three before
	// checking the failure filter or rolling back the fixtures.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	logs := NewLogService(db)
	for {
		res, err := logs.ListLoginLogs(ctx, connect.NewRequest(&zerxv1.ListLoginLogsRequest{Keyword: prefix}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.GetTotal() == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("login logs: got %d rows, want 3", res.Msg.GetTotal())
		case <-ticker.C:
		}
	}
	failed, err := logs.ListLoginLogs(t.Context(), connect.NewRequest(&zerxv1.ListLoginLogsRequest{Keyword: prefix, Success: 2}))
	if err != nil {
		t.Fatal(err)
	}
	rows := failed.Msg.GetLogs()
	if failed.Msg.GetTotal() != 1 || len(rows) != 1 || rows[0].GetSuccess() || rows[0].GetEmail() != email || rows[0].GetUserId() != user.GetId() {
		t.Fatalf("failed login logs = %v (total %d), want the rejected login", rows, failed.Msg.GetTotal())
	}
}
