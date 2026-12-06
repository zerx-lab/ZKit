package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	casbin "github.com/casbin/casbin/v3"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/service"
)

// exportHandler streams an .xlsx export for users / operation-logs / login-logs
// / error-logs. It performs manual JWT auth and Casbin authorization against the
// corresponding List procedure (mirroring the interceptor rules).
func exportHandler(issuer *auth.Issuer, enforcer *casbin.SyncedCachedEnforcer, db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		resource := strings.TrimPrefix(r.URL.Path, "/api/export/")

		var proc string
		switch resource {
		case "users":
			proc = zerxv1connect.UserServiceListUsersProcedure
		case "operation-logs":
			proc = zerxv1connect.LogServiceListOperationLogsProcedure
		case "error-logs":
			proc = zerxv1connect.LogServiceListErrorLogsProcedure
		case "login-logs":
			proc = zerxv1connect.LogServiceListLoginLogsProcedure
		default:
			http.Error(w, "unknown export", http.StatusNotFound)
			return
		}
		if _, ok := authorizeHTTP(w, r, issuer, enforcer, proc); !ok {
			return
		}

		f := excelize.NewFile()
		defer func() { _ = f.Close() }()
		const sheet = "Sheet1"

		params := r.URL.Query()
		var err error
		switch resource {
		case "users":
			err = writeUsersSheet(r.Context(), db, f, sheet, params.Get("keyword"))
		case "login-logs":
			err = writeLoginLogsSheet(r.Context(), db, f, sheet, params)
		default: // operation-logs, error-logs
			err = writeOperationLogsSheet(r.Context(), db, f, sheet, params, resource == "error-logs")
		}
		if err != nil {
			http.Error(w, "export failed", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", "attachment; filename="+resource+".xlsx")
		_ = f.Write(w)
	}
}

func setRow(f *excelize.File, sheet string, row int, vals ...any) {
	cell, _ := excelize.CoordinatesToCellName(1, row)
	_ = f.SetSheetRow(sheet, cell, &vals)
}

func writeUsersSheet(ctx context.Context, db *gorm.DB, f *excelize.File, sheet, keyword string) error {
	setRow(f, sheet, 1, "ID", "Email", "Name", "Nickname", "Phone", "Roles", "Status", "CreatedAt")
	users, err := service.UsersQuery(db, keyword).Find(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		return nil
	}
	roleMap, err := allUserRoles(ctx, db)
	if err != nil {
		return err
	}
	for i := range users {
		u := users[i]
		setRow(f, sheet, i+2, u.ID, u.Email, u.Name, u.Nickname, u.Phone,
			strings.Join(roleMap[u.ID], ";"), u.Status, u.CreatedAt.Format(time.RFC3339))
	}
	return nil
}

func allUserRoles(ctx context.Context, db *gorm.DB) (map[uint64][]string, error) {
	rows, err := gorm.G[model.UserRole](db).Find(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64][]string)
	for i := range rows {
		out[rows[i].UserID] = append(out[rows[i].UserID], rows[i].RoleCode)
	}
	return out, nil
}

func writeOperationLogsSheet(ctx context.Context, db *gorm.DB, f *excelize.File, sheet string, params url.Values, errorsOnly bool) error {
	setRow(f, sheet, 1, "ID", "UserEmail", "Procedure", "Method", "IP", "Status", "Error", "LatencyMS", "CreatedAt")
	rows, err := service.OperationLogsQuery(db, service.OperationLogFilter{
		Keyword:    params.Get("keyword"),
		Status:     params.Get("status"),
		Method:     params.Get("method"),
		StartAt:    params.Get("start_at"),
		EndAt:      params.Get("end_at"),
		ErrorsOnly: errorsOnly,
	}).Find(ctx)
	if err != nil {
		return err
	}
	for i := range rows {
		o := rows[i]
		setRow(f, sheet, i+2, o.ID, o.UserEmail, o.Procedure, o.Method, o.IP, o.Status, o.Error, o.LatencyMS, o.CreatedAt.Format(time.RFC3339))
	}
	return nil
}

func writeLoginLogsSheet(ctx context.Context, db *gorm.DB, f *excelize.File, sheet string, params url.Values) error {
	setRow(f, sheet, 1, "ID", "Email", "IP", "Success", "Error", "CreatedAt")
	success, _ := strconv.ParseInt(params.Get("success"), 10, 32)
	rows, err := service.LoginLogsQuery(db, service.LoginLogFilter{
		Keyword: params.Get("keyword"),
		StartAt: params.Get("start_at"),
		EndAt:   params.Get("end_at"),
		Success: int32(success),
	}).Find(ctx)
	if err != nil {
		return err
	}
	for i := range rows {
		l := rows[i]
		setRow(f, sheet, i+2, l.ID, l.Email, l.IP, l.Success, l.Error, l.CreatedAt.Format(time.RFC3339))
	}
	return nil
}
