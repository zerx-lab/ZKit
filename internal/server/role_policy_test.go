package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/service"
)

func TestRolePolicyReplication(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "policy.db") + "?_pragma=busy_timeout(3000)"
	testRolePolicyReplication(t, sqlite.Open(dsn))
}

func TestPostgresRolePolicyReplication(t *testing.T) {
	dsn := os.Getenv("ZKIT_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ZKIT_TEST_POSTGRES_DSN is unset")
	}
	testRolePolicyReplication(t, postgres.Open(dsn))
}

func testRolePolicyReplication(t *testing.T, dialector gorm.Dialector) {
	t.Helper()
	open := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(dialector, &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	dbA, dbB := open(), open()
	if err := dbA.AutoMigrate(&model.Role{}, &model.RoleMenu{}, &model.RoleButton{}, &model.UserRole{}, &model.API{}, &model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	const list = zerxv1connect.LogServiceListOperationLogsProcedure
	const listErrors = zerxv1connect.LogServiceListErrorLogsProcedure
	catalog := []model.API{{Procedure: list}, {Procedure: listErrors}}
	if err := dbA.Clauses(clause.OnConflict{DoNothing: true}).Create(&catalog).Error; err != nil {
		t.Fatal(err)
	}

	issuer := auth.NewIssuer(config.JWTConfig{Secret: "role-policy-replication-test", AccessTTL: time.Minute})
	replica := func(db *gorm.DB) *httptest.Server {
		t.Helper()
		e, err := casbin.New(db)
		if err != nil {
			t.Fatal(err)
		}
		opts := connect.WithInterceptors(auth.NewAuthInterceptor(issuer, nil), auth.NewCasbinInterceptor(e, nil, nil, nil))
		mux := http.NewServeMux()
		mux.Handle(zerxv1connect.NewRoleServiceHandler(service.NewRoleService(db), opts))
		mux.Handle(zerxv1connect.NewLogServiceHandler(service.NewLogService(db), opts))
		mux.Handle("/api/export/", exportHandler(issuer, e, db))
		s := httptest.NewServer(mux)
		t.Cleanup(s.Close)
		return s
	}
	a, b := replica(dbA), replica(dbB)
	rolesA := zerxv1connect.NewRoleServiceClient(a.Client(), a.URL)
	rolesB := zerxv1connect.NewRoleServiceClient(b.Client(), b.URL)
	logsB := zerxv1connect.NewLogServiceClient(b.Client(), b.URL)
	admin := issueExportToken(t, issuer, model.RoleAdmin)
	code := "editor_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	member := issueExportToken(t, issuer, code)
	ctx := t.Context()
	create := connect.NewRequest(&zerxv1.CreateRoleRequest{Code: code, Name: "Policy replication test"})
	create.Header().Set("Authorization", "Bearer "+admin)
	role, err := rolesA.CreateRole(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		id := role.Msg.GetId()
		if err := casbin.UpdatePolicies(cleanupCtx, dbA, func(tx *gorm.DB) error {
			if err := casbin.RemoveRole(tx, code); err != nil {
				return err
			}
			if err := tx.Where("role_code = ?", code).Delete(&model.RoleMenu{}).Error; err != nil {
				return err
			}
			if err := tx.Where("role_code = ?", code).Delete(&model.RoleButton{}).Error; err != nil {
				return err
			}
			return tx.Unscoped().Delete(&model.Role{}, id).Error
		}); err != nil {
			t.Errorf("clean up role %q: %v", code, err)
		}
	})
	set := func(client zerxv1connect.RoleServiceClient, procedures []string, menus, buttons []uint64) error {
		req := connect.NewRequest(&zerxv1.SetRolePermissionsRequest{RoleCode: code, Procedures: procedures, MenuIds: menus, ButtonIds: buttons})
		req.Header().Set("Authorization", "Bearer "+admin)
		_, err := client.SetRolePermissions(ctx, req)
		return err
	}
	assertAccess := func(allowed bool) {
		t.Helper()
		rpcReq := connect.NewRequest(&zerxv1.ListOperationLogsRequest{Keyword: code})
		rpcReq.Header().Set("Authorization", "Bearer "+member)
		_, err := logsB.ListOperationLogs(ctx, rpcReq)
		if allowed && err != nil || !allowed && connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("replica B RPC: allowed=%t, got %v", allowed, err)
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, b.URL+"/api/export/operation-logs?"+url.Values{"keyword": {code}}.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		httpReq.Header.Set("Authorization", "Bearer "+member)
		resp, err := b.Client().Do(httpReq)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		want := http.StatusForbidden
		if allowed {
			want = http.StatusOK
		}
		if resp.StatusCode != want {
			t.Fatalf("replica B export: got HTTP %d, want %d", resp.StatusCode, want)
		}
	}

	assertAccess(false)
	if err := set(rolesA, []string{list}, nil, nil); err != nil {
		t.Fatal(err)
	}
	assertAccess(true)
	if err := set(rolesA, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	assertAccess(false)

	start, done := make(chan struct{}), make(chan error, 2)
	go func() {
		<-start
		done <- set(rolesA, []string{list}, []uint64{1}, []uint64{2})
	}()
	go func() {
		<-start
		done <- set(rolesB, []string{listErrors}, []uint64{3}, []uint64{4})
	}()
	close(start)
	first, second := <-done, <-done
	if first != nil || second != nil {
		t.Fatalf("concurrent replacements failed: %v, %v", first, second)
	}
	get := connect.NewRequest(&zerxv1.GetRolePermissionsRequest{RoleCode: code})
	get.Header().Set("Authorization", "Bearer "+admin)
	permissions, err := rolesB.GetRolePermissions(ctx, get)
	if err != nil {
		t.Fatal(err)
	}
	got := permissions.Msg
	matches := func(procedure string, menu, button uint64) bool {
		return slices.Equal(got.GetProcedures(), []string{procedure}) &&
			slices.Equal(got.GetMenuIds(), []uint64{menu}) && slices.Equal(got.GetButtonIds(), []uint64{button})
	}
	if !matches(list, 1, 2) && !matches(listErrors, 3, 4) {
		t.Fatalf("concurrent replacements produced mixed permissions: %v", got)
	}
	if err := set(rolesA, []string{list}, nil, nil); err != nil {
		t.Fatal(err)
	}
	assertAccess(true)
	remove := connect.NewRequest(&zerxv1.DeleteRoleRequest{Id: role.Msg.GetId()})
	remove.Header().Set("Authorization", "Bearer "+admin)
	if _, err := rolesA.DeleteRole(ctx, remove); err != nil {
		t.Fatal(err)
	}
	assertAccess(false)
}
