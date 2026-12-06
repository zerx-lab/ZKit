package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/glebarez/sqlite"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/service"
)

func TestExportFiltersMatchRPCLists(t *testing.T) {
	db := newExportTestDB(t, &model.User{}, &model.UserRole{}, &model.UserTOTP{}, &model.LoginLog{}, &model.OperationLog{})
	export, issuer := newExportTestHandler(t, db, nil)
	token := issueExportToken(t, issuer, model.RoleAdmin)
	start := time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	before, after := start.Add(-time.Second), end.Add(time.Second)
	startAt, endAt := start.Format(time.RFC3339), end.Format(time.RFC3339)

	t.Run("users", func(t *testing.T) {
		seedExportRows(t, db, []model.User{
			{ID: 1, Name: "needle in name", Email: "one@example.com"},
			{ID: 2, Name: "Another user", Email: "needle@example.com"},
			{ID: 3, Name: "Unmatched", Email: "three@example.com"},
			{ID: 4, Name: "Deleted needle", Email: "four@example.com", DeletedAt: gorm.DeletedAt{Time: start, Valid: true}},
		})
		users := service.NewUserService(db, nil, nil)
		params := url.Values{"keyword": {"needle"}}
		assertExportMatchesList(t, export, token, "users", params, []uint64{1, 2}, func(page *zerxv1.PageRequest) ([]uint64, int64, error) {
			res, err := users.ListUsers(t.Context(), connect.NewRequest(&zerxv1.ListUsersRequest{Page: page, Keyword: "needle"}))
			if err != nil {
				return nil, 0, err
			}
			return listRowIDs(res.Msg.GetUsers()), res.Msg.GetTotal(), nil
		})
	})

	logs := service.NewLogService(db)
	t.Run("login-logs", func(t *testing.T) {
		seedExportRows(t, db, []model.LoginLog{
			{ID: 1, CreatedAt: start, Email: "192.0.alice@example.com", Success: true},
			{ID: 2, CreatedAt: end, IP: "192.0.2.2", Success: true},
			{ID: 3, CreatedAt: start, Email: "192.0.bob@example.com"},
			{ID: 4, CreatedAt: end, IP: "192.0.2.3"},
			{ID: 5, CreatedAt: start, Email: "other@example.com", Success: true},
			{ID: 6, CreatedAt: end, IP: "198.51.100.1"},
			{ID: 7, CreatedAt: before, IP: "192.0.2.2", Success: true},
			{ID: 8, CreatedAt: after, Email: "192.0.bob@example.com"},
		})
		for _, tt := range []struct {
			name    string
			success int32
			want    []uint64
		}{
			{name: "successful", success: 1, want: []uint64{2, 1}},
			{name: "failed", success: 2, want: []uint64{4, 3}},
			{name: "both", want: []uint64{4, 3, 2, 1}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				params := url.Values{"keyword": {"192.0."}, "start_at": {startAt}, "end_at": {endAt}}
				if tt.success != 0 {
					params.Set("success", strconv.Itoa(int(tt.success)))
				}
				assertExportMatchesList(t, export, token, "login-logs", params, tt.want, func(page *zerxv1.PageRequest) ([]uint64, int64, error) {
					res, err := logs.ListLoginLogs(t.Context(), connect.NewRequest(&zerxv1.ListLoginLogsRequest{
						Page: page, Keyword: "192.0.", StartAt: startAt, EndAt: endAt, Success: tt.success,
					}))
					if err != nil {
						return nil, 0, err
					}
					return listRowIDs(res.Msg.GetLogs()), res.Msg.GetTotal(), nil
				})
			})
		}
	})

	seedExportRows(t, db, []model.OperationLog{
		{ID: 1, CreatedAt: start, Procedure: "/needle/UpdateUser", Method: "UpdateUser", Status: "permission_denied"},
		{ID: 2, CreatedAt: end, UserEmail: "needle@example.com", Method: "UpdateUser", Status: "permission_denied"},
		{ID: 3, CreatedAt: start, Procedure: "/needle/UpdateUser", Method: "UpdateUser", Status: "ok"},
		{ID: 4, CreatedAt: end, UserEmail: "needle@example.com", Method: "UpdateUser", Status: "ok"},
		{ID: 5, CreatedAt: start, UserEmail: "other@example.com", Method: "UpdateUser", Status: "permission_denied"},
		{ID: 6, CreatedAt: start, Procedure: "/needle/DeleteUser", Method: "DeleteUser", Status: "permission_denied"},
		{ID: 7, CreatedAt: before, Procedure: "/needle/UpdateUser", Method: "UpdateUser", Status: "permission_denied"},
		{ID: 8, CreatedAt: after, UserEmail: "needle@example.com", Method: "UpdateUser", Status: "permission_denied"},
		{ID: 9, CreatedAt: start, UserEmail: "needle@example.com", Method: "UpdateUser", Status: "internal"},
	})

	for _, tt := range []struct {
		name   string
		status string
		want   []uint64
	}{
		{name: "operation-logs", want: []uint64{9, 4, 3, 2, 1}},
		{name: "operation-logs-with-status", status: "ok", want: []uint64{4, 3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params := url.Values{"keyword": {"needle"}, "method": {"UpdateUser"}, "start_at": {startAt}, "end_at": {endAt}, "status": {tt.status}}
			assertExportMatchesList(t, export, token, "operation-logs", params, tt.want, func(page *zerxv1.PageRequest) ([]uint64, int64, error) {
				res, err := logs.ListOperationLogs(t.Context(), connect.NewRequest(&zerxv1.ListOperationLogsRequest{
					Page: page, Keyword: "needle", Status: tt.status, Method: "UpdateUser", StartAt: startAt, EndAt: endAt,
				}))
				if err != nil {
					return nil, 0, err
				}
				return listRowIDs(res.Msg.GetLogs()), res.Msg.GetTotal(), nil
			})
		})
	}

	for _, tt := range []struct {
		name   string
		status string
		want   []uint64
	}{
		{name: "error-logs", want: []uint64{9, 2, 1}},
		{name: "error-logs-with-status", status: "permission_denied", want: []uint64{2, 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params := url.Values{"keyword": {"needle"}, "method": {"UpdateUser"}, "start_at": {startAt}, "end_at": {endAt}, "status": {tt.status}}
			assertExportMatchesList(t, export, token, "error-logs", params, tt.want, func(page *zerxv1.PageRequest) ([]uint64, int64, error) {
				res, err := logs.ListErrorLogs(t.Context(), connect.NewRequest(&zerxv1.ListErrorLogsRequest{
					Page: page, Keyword: "needle", Status: tt.status, Method: "UpdateUser", StartAt: startAt, EndAt: endAt,
				}))
				if err != nil {
					return nil, 0, err
				}
				return listRowIDs(res.Msg.GetLogs()), res.Msg.GetTotal(), nil
			})
		})
	}
}

func TestErrorLogExportRequiresErrorLogPermission(t *testing.T) {
	db := newExportTestDB(t, &model.OperationLog{})
	export, issuer := newExportTestHandler(t, db, map[string]string{
		"operation-reader": zerxv1connect.LogServiceListOperationLogsProcedure,
		"error-reader":     zerxv1connect.LogServiceListErrorLogsProcedure,
	})
	for _, tt := range []struct {
		role          string
		wantOperation int
		wantError     int
	}{
		{role: "operation-reader", wantOperation: http.StatusOK, wantError: http.StatusForbidden},
		{role: "error-reader", wantOperation: http.StatusForbidden, wantError: http.StatusOK},
		{wantOperation: http.StatusUnauthorized, wantError: http.StatusUnauthorized},
	} {
		var token string
		if tt.role != "" {
			token = issueExportToken(t, issuer, tt.role)
		}
		if got := getExport(export, token, "operation-logs", nil); got.Code != tt.wantOperation {
			t.Errorf("role %q: operation-logs status = %d, want %d", tt.role, got.Code, tt.wantOperation)
		}
		if got := getExport(export, token, "error-logs", nil); got.Code != tt.wantError {
			t.Errorf("role %q: error-logs status = %d, want %d", tt.role, got.Code, tt.wantError)
		}
	}
}

func newExportTestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open export test db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get export test db connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate export test db: %v", err)
	}
	return db
}

func newExportTestHandler(t *testing.T, db *gorm.DB, grants map[string]string) (http.Handler, *auth.Issuer) {
	t.Helper()
	enforcer, err := casbin.New(db)
	if err != nil {
		t.Fatalf("create export enforcer: %v", err)
	}
	if len(grants) > 0 {
		if err := casbin.UpdatePolicies(t.Context(), db, func(tx *gorm.DB) error {
			for role, procedure := range grants {
				if err := casbin.SetRoleProcedures(tx, role, []string{procedure}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("set export grants: %v", err)
		}
	}
	issuer := auth.NewIssuer(config.JWTConfig{Secret: "test", AccessTTL: time.Minute})
	return exportHandler(issuer, enforcer, db), issuer
}

func issueExportToken(t *testing.T, issuer *auth.Issuer, role string) string {
	t.Helper()
	token, err := issuer.IssueAccess(1, []string{role})
	if err != nil {
		t.Fatalf("issue export access token: %v", err)
	}
	return token
}

func seedExportRows[T any](t *testing.T, db *gorm.DB, rows []T) {
	t.Helper()
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed export records: %v", err)
	}
}

func listRowIDs[T interface{ GetId() uint64 }](rows []T) []uint64 {
	ids := make([]uint64, len(rows))
	for i, row := range rows {
		ids[i] = row.GetId()
	}
	return ids
}

func getExport(export http.Handler, token, resource string, params url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/export/"+resource+"?"+params.Encode(), nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	export.ServeHTTP(rec, req)
	return rec
}

func assertExportMatchesList(t *testing.T, export http.Handler, token, resource string, params url.Values, want []uint64, list func(*zerxv1.PageRequest) ([]uint64, int64, error)) {
	t.Helper()
	listed := make([]uint64, 0, len(want))
	for i := range want {
		page := int32(i + 1)
		ids, total, err := list(&zerxv1.PageRequest{Page: page, PageSize: 1})
		if err != nil {
			t.Fatalf("list page %d: %v", page, err)
		}
		if len(ids) != 1 || total != int64(len(want)) {
			t.Fatalf("list page %d returned IDs %v and total %d, want one row and total %d", page, ids, total, len(want))
		}
		listed = append(listed, ids[0])
	}
	if !slices.Equal(listed, want) {
		t.Fatalf("listed IDs = %v, want %v", listed, want)
	}

	rec := getExport(export, token, resource, params)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d, want 200: %s", rec.Code, rec.Body)
	}
	workbook, err := excelize.OpenReader(rec.Body)
	if err != nil {
		t.Fatalf("open XLSX: %v", err)
	}
	defer func() { _ = workbook.Close() }()
	rows, err := workbook.GetRows("Sheet1")
	if err != nil || len(rows) == 0 || len(rows[0]) == 0 || rows[0][0] != "ID" {
		t.Fatalf("read XLSX with ID column: rows = %v, err = %v", rows, err)
	}
	exported := make([]uint64, 0, len(rows)-1)
	for _, row := range rows[1:] {
		if len(row) == 0 {
			t.Fatal("empty data row in XLSX")
		}
		id, err := strconv.ParseUint(row[0], 10, 64)
		if err != nil {
			t.Fatalf("invalid XLSX ID %q: %v", row[0], err)
		}
		exported = append(exported, id)
	}
	if !slices.Equal(exported, listed) {
		t.Errorf("exported IDs = %v, list IDs = %v", exported, listed)
	}
}
