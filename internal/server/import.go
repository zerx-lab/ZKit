package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"buf.build/go/protovalidate"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/accounts"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/model"
)

type importRowError struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

type importSummary struct {
	Created int              `json:"created"`
	Failed  []importRowError `json:"failed"`
}

// importUsersTemplateHandler returns an .xlsx template for user import.
func importUsersTemplateHandler(issuer *auth.Issuer, enforcer *casbin.Enforcer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := authorizeHTTP(w, r, issuer, enforcer, zerxv1connect.UserServiceCreateUserProcedure); !ok {
			return
		}
		f := excelize.NewFile()
		defer func() { _ = f.Close() }()
		const sheet = "Sheet1"
		setRow(f, sheet, 1, "email", "name", "password", "roles", "nickname", "phone")
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", "attachment; filename=users_template.xlsx")
		_ = f.Write(w)
	}
}

// importUsersHandler bulk-creates users from an uploaded .xlsx. Each row is
// validated independently; failures are reported per-row without aborting.
func importUsersHandler(issuer *auth.Issuer, enforcer *casbin.Enforcer, db *gorm.DB, policy *auth.Policy, opLog *opLogWriter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		claims, ok := authorizeHTTP(w, r, issuer, enforcer, zerxv1connect.UserServiceCreateUserProcedure)
		if !ok {
			return
		}
		aw, finish := opLog.httpWrite(w, r, claims.UserID, "ImportUsers")
		w = aw
		defer finish()
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer func() { _ = file.Close() }()

		xf, err := excelize.OpenReader(file)
		if err != nil {
			http.Error(w, "invalid xlsx", http.StatusBadRequest)
			return
		}
		defer func() { _ = xf.Close() }()

		sheet := xf.GetSheetName(0)
		rows, err := xf.GetRows(sheet)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}

		ctx := r.Context()
		validRoles, err := allRoleCodes(ctx, db)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}

		summary := importSummary{Failed: []importRowError{}}
		for i, row := range rows {
			if i == 0 {
				continue // header
			}
			if !slices.ContainsFunc(row, func(cell string) bool { return strings.TrimSpace(cell) != "" }) {
				continue
			}
			email := strings.TrimSpace(at(row, 0))
			name := strings.TrimSpace(at(row, 1))
			password := at(row, 2)
			rolesRaw := at(row, 3)
			nickname := at(row, 4)
			phone := at(row, 5)

			if reason := importOne(ctx, db, policy, claims, validRoles, email, name, password, rolesRaw, nickname, phone); reason != "" {
				summary.Failed = append(summary.Failed, importRowError{Row: i + 1, Reason: reason})
				continue
			}
			summary.Created++
		}

		aw.detail = fmt.Sprintf(`{"created":%d,"failed":%d}`, summary.Created, len(summary.Failed))
		aw.partial = len(summary.Failed) > 0
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(summary)
	}
}

func importOne(ctx context.Context, db *gorm.DB, policy *auth.Policy, claims *auth.Claims, validRoles map[string]bool, email, name, password, rolesRaw, nickname, phone string) string {
	if email == "" {
		return "邮箱不能为空"
	}
	roles := splitRoles(rolesRaw)
	req := &zerxv1.CreateUserRequest{Email: email, Name: name, Password: password, Roles: roles, Nickname: nickname, Phone: phone}
	if err := protovalidate.Validate(req); err != nil {
		return err.Error()
	}
	if err := policy.Validate(password); err != nil {
		return err.Error()
	}
	for _, rc := range roles {
		if !validRoles[rc] {
			return "角色不存在: " + rc
		}
	}
	assignsAdmin := slices.Contains(roles, model.RoleAdmin)
	if assignsAdmin && !slices.Contains(claims.Roles, model.RoleAdmin) {
		return "只有启用的管理员可分配管理员角色"
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return "密码加密失败"
	}
	u := model.User{Email: email, Name: name, Nickname: nickname, Phone: phone, PasswordHash: hash, Status: true}
	txErr := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if assignsAdmin {
			if err := accounts.LockAdminMembership(tx); err != nil {
				return err
			}
			if err := accounts.RequireActiveAdmin(tx, claims); err != nil {
				return err
			}
		}
		if err := accounts.Create(tx, &u); err != nil {
			return err
		}
		ur := make([]model.UserRole, 0, len(roles))
		for _, rc := range roles {
			ur = append(ur, model.UserRole{UserID: u.ID, RoleCode: rc})
		}
		return tx.CreateInBatches(&ur, 100).Error
	})
	switch {
	case errors.Is(txErr, accounts.ErrAdminRequired):
		return "只有启用的管理员可分配管理员角色"
	case errors.Is(txErr, gorm.ErrDuplicatedKey):
		return "邮箱已存在"
	case txErr != nil:
		return "创建失败"
	}
	return ""
}

func allRoleCodes(ctx context.Context, db *gorm.DB) (map[string]bool, error) {
	roles, err := gorm.G[model.Role](db).Find(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(roles))
	for i := range roles {
		out[roles[i].Code] = true
	}
	return out, nil
}

func splitRoles(s string) []string {
	parts := strings.Split(s, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func at(row []string, i int) string {
	if i < len(row) {
		return row[i]
	}
	return ""
}
