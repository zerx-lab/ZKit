package service

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/accounts"
	"github.com/zerx-lab/zkit/internal/audit"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/media"
	"github.com/zerx-lab/zkit/internal/model"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// UserService implements zerxv1connect.UserServiceHandler.
type UserService struct {
	db     *gorm.DB
	policy *auth.Policy
	media  *media.Media
}

var _ zerxv1connect.UserServiceHandler = (*UserService)(nil)

// NewUserService constructs the user handler.
func NewUserService(db *gorm.DB, policy *auth.Policy, m *media.Media) *UserService {
	return &UserService{db: db, policy: policy, media: m}
}

// ListUsers returns a page of users, optionally filtered by a keyword matched
// against name or email. Both paths share the same pagination.
func (s *UserService) ListUsers(ctx context.Context, req *connect.Request[zerxv1.ListUsersRequest]) (*connect.Response[zerxv1.ListUsersResponse], error) {
	_, pageSize, offset := normalizePage(req.Msg.GetPage().GetPage(), req.Msg.GetPage().GetPageSize())
	base := UsersQuery(s.db, req.Msg.GetKeyword())

	total, err := base.Count(ctx, "id")
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	users, err := base.
		Limit(pageSize).
		Offset(offset).
		Find(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	out, err := s.enrichUsers(ctx, users)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&zerxv1.ListUsersResponse{
		Users: out,
		Total: total,
	}), nil
}

// GetUser returns a single user by id.
func (s *UserService) GetUser(ctx context.Context, req *connect.Request[zerxv1.GetUserRequest]) (*connect.Response[zerxv1.User], error) {
	u, err := gorm.G[model.User](s.db).Where("id = ?", req.Msg.GetId()).First(ctx)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("user not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	roles, err := userRoleCodes(ctx, s.db, u.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	totpOn, err := userTOTPEnabled(ctx, s.db, u.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(toProtoUser(u, roles, totpOn, s.media)), nil
}

// CreateUser creates a user. Authorization is enforced by the Casbin interceptor.
func (s *UserService) CreateUser(ctx context.Context, req *connect.Request[zerxv1.CreateUserRequest]) (*connect.Response[zerxv1.User], error) {
	_, err := gorm.G[model.User](s.db).Where("email = ?", req.Msg.GetEmail()).First(ctx)
	switch {
	case err == nil:
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("email already in use"))
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	roles := unique(req.Msg.GetRoles())
	if ok, err := rolesExist(ctx, s.db, roles); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	} else if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("包含不存在的角色"))
	}

	if err := s.policy.Validate(req.Msg.GetPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	hash, err := auth.Hash(req.Msg.GetPassword())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	u := model.User{
		Email:        req.Msg.GetEmail(),
		Name:         req.Msg.GetName(),
		Nickname:     req.Msg.GetNickname(),
		Phone:        req.Msg.GetPhone(),
		PasswordHash: hash,
		Status:       true,
	}
	txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if slices.Contains(roles, model.RoleAdmin) {
			if err := accounts.LockAdminMembership(tx); err != nil {
				return err
			}
			claims, _ := auth.ClaimsFromContext(ctx)
			if err := accounts.RequireActiveAdmin(tx, claims); err != nil {
				return err
			}
		}
		if err := accounts.Create(tx, &u); err != nil {
			return err
		}
		ur := make([]model.UserRole, 0, len(roles))
		for _, r := range roles {
			ur = append(ur, model.UserRole{UserID: u.ID, RoleCode: r})
		}
		return tx.CreateInBatches(&ur, 100).Error
	})
	if errors.Is(txErr, gorm.ErrDuplicatedKey) {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("email already in use"))
	}
	if txErr != nil {
		return nil, userMutationError(txErr)
	}
	_ = s.policy.RecordHistory(ctx, s.db, u.ID, hash)
	audit.Record(ctx, auditJSON(map[string]any{"after": map[string]any{"id": u.ID, "email": u.Email, "name": u.Name, "roles": roles}}))

	return connect.NewResponse(toProtoUser(u, roles, false, s.media)), nil
}

// UpdateUser updates a user's profile, role, and status. Authorization is
// enforced by the Casbin interceptor.
func (s *UserService) UpdateUser(ctx context.Context, req *connect.Request[zerxv1.UpdateUserRequest]) (*connect.Response[zerxv1.User], error) {
	id := req.Msg.GetId()
	roles := unique(req.Msg.GetRoles())
	if ok, err := rolesExist(ctx, s.db, roles); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	} else if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("包含不存在的角色"))
	}

	// Select the columns explicitly so the boolean status (which may be false)
	// is persisted; other empty strings simply overwrite with the new value.
	updates := map[string]any{
		"name":     req.Msg.GetName(),
		"nickname": req.Msg.GetNickname(),
		"phone":    req.Msg.GetPhone(),
		"status":   req.Msg.GetStatus(),
	}
	assignsAdmin := slices.Contains(roles, model.RoleAdmin)
	var before, u model.User
	var beforeRoles []string
	var totpOn bool
	err := s.mutateUser(ctx, id, assignsAdmin, func(tx *gorm.DB, target model.User, currentRoles []string) error {
		before, beforeRoles = target, currentRoles
		if !req.Msg.GetStatus() || !assignsAdmin {
			if err := preserveActiveAdmin(tx, target, currentRoles); err != nil {
				return err
			}
		}
		if err := tx.Model(&model.User{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", id).Delete(&model.UserRole{}).Error; err != nil {
			return err
		}
		ur := make([]model.UserRole, 0, len(roles))
		for _, r := range roles {
			ur = append(ur, model.UserRole{UserID: id, RoleCode: r})
		}
		if err := tx.CreateInBatches(&ur, 100).Error; err != nil {
			return err
		}
		if !req.Msg.GetStatus() {
			if err := tx.Where("user_id = ?", id).Delete(&model.UserSession{}).Error; err != nil {
				return err
			}
		}
		var err error
		u, err = gorm.G[model.User](tx).Where("id = ?", id).First(ctx)
		if err != nil {
			return err
		}
		totpOn, err = userTOTPEnabled(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, auditJSON(map[string]any{
		"before": map[string]any{"name": before.Name, "nickname": before.Nickname, "phone": before.Phone, "status": before.Status, "roles": beforeRoles},
		"after":  map[string]any{"name": u.Name, "nickname": u.Nickname, "phone": u.Phone, "status": u.Status, "roles": roles},
	}))

	return connect.NewResponse(toProtoUser(u, roles, totpOn, s.media)), nil
}

// DeleteUser soft-deletes a user. The email is tombstoned so the unique index
// is released for re-registration, and per-user rows (roles, sessions, TOTP,
// recovery codes, password history, reset tokens) are removed in the same
// transaction. Authorization is enforced by the Casbin interceptor.
func (s *UserService) DeleteUser(ctx context.Context, req *connect.Request[zerxv1.DeleteUserRequest]) (*connect.Response[zerxv1.DeleteUserResponse], error) {
	id := req.Msg.GetId()
	var before model.User
	err := s.mutateUser(ctx, id, false, func(tx *gorm.DB, u model.User, roles []string) error {
		if err := preserveActiveAdmin(tx, u, roles); err != nil {
			return err
		}
		before = u
		if err := tx.Model(&model.User{}).Where("id = ?", id).Update("email", model.TombstoneEmail(u.ID, u.Email)).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", id).Delete(&model.User{}).Error; err != nil {
			return err
		}
		for _, m := range []any{
			&model.UserRole{},
			&model.UserSession{},
			&model.UserTOTP{},
			&model.TOTPRecoveryCode{},
			&model.PasswordHistory{},
			&model.PasswordResetToken{},
		} {
			if err := tx.Where("user_id = ?", id).Delete(m).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, auditJSON(map[string]any{"before": map[string]any{"id": before.ID, "email": before.Email, "name": before.Name}}))

	return connect.NewResponse(&zerxv1.DeleteUserResponse{}), nil
}

// ResetPassword sets a user's password and revokes all their sessions so the
// change takes effect immediately. Authorization is enforced by the Casbin
// interceptor.
func (s *UserService) ResetPassword(ctx context.Context, req *connect.Request[zerxv1.ResetPasswordRequest]) (*connect.Response[zerxv1.ResetPasswordResponse], error) {
	id := req.Msg.GetId()
	if err := s.policy.Validate(req.Msg.GetPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	hash, err := auth.Hash(req.Msg.GetPassword())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if err := s.mutateUser(ctx, id, false, func(tx *gorm.DB, _ model.User, _ []string) error {
		if err := s.policy.CheckHistory(ctx, tx, id, req.Msg.GetPassword()); err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		if err := tx.Model(&model.User{}).Where("id = ?", id).Update("password_hash", hash).Error; err != nil {
			return err
		}
		if err := s.policy.RecordHistory(ctx, tx, id, hash); err != nil {
			return err
		}
		return tx.Where("user_id = ?", id).Delete(&model.UserSession{}).Error
	}); err != nil {
		return nil, err
	}

	return connect.NewResponse(&zerxv1.ResetPasswordResponse{}), nil
}

// DisableUserTotp force-disables a user's 2FA. Authorization is enforced by the
// Casbin interceptor.
func (s *UserService) DisableUserTotp(ctx context.Context, req *connect.Request[zerxv1.DisableUserTotpRequest]) (*connect.Response[zerxv1.DisableUserTotpResponse], error) {
	id := req.Msg.GetId()
	if err := s.mutateUser(ctx, id, false, func(tx *gorm.DB, _ model.User, _ []string) error {
		if err := tx.Where("user_id = ?", id).Delete(&model.UserTOTP{}).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ?", id).Delete(&model.TOTPRecoveryCode{}).Error
	}); err != nil {
		return nil, err
	}
	audit.Record(ctx, auditJSON(map[string]any{"after": map[string]any{"user_id": id, "totp_enabled": false}}))

	return connect.NewResponse(&zerxv1.DisableUserTotpResponse{}), nil
}

// mutateUser checks target membership in the same transaction as the mutation.
func (s *UserService) mutateUser(ctx context.Context, id uint64, assignsAdmin bool, apply func(*gorm.DB, model.User, []string) error) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := accounts.LockAdminMembership(tx); err != nil {
			return err
		}
		u, err := gorm.G[model.User](tx).Where("id = ?", id).Take(ctx)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return connect.NewError(connect.CodeNotFound, errors.New("user not found"))
		}
		if err != nil {
			return err
		}
		roles, err := userRoleCodes(ctx, tx, id)
		if err != nil {
			return err
		}
		if assignsAdmin || slices.Contains(roles, model.RoleAdmin) {
			claims, _ := auth.ClaimsFromContext(ctx)
			if err := accounts.RequireActiveAdmin(tx, claims); err != nil {
				return err
			}
		}
		return apply(tx, u, roles)
	})
	return userMutationError(err)
}

func preserveActiveAdmin(tx *gorm.DB, u model.User, roles []string) error {
	if !u.Status || !slices.Contains(roles, model.RoleAdmin) {
		return nil
	}
	other, err := accounts.HasActiveAdmin(tx, u.ID)
	if err != nil {
		return err
	}
	if !other {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("cannot remove the last active administrator"))
	}
	return nil
}

func userMutationError(err error) error {
	if err == nil {
		return nil
	}
	if connectErr, ok := errors.AsType[*connect.Error](err); ok {
		return connectErr
	}
	if errors.Is(err, accounts.ErrAdminRequired) {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// enrichUsers builds proto users with roles and TOTP state in batch.
func (s *UserService) enrichUsers(ctx context.Context, users []model.User) ([]*zerxv1.User, error) {
	ids := make([]uint64, 0, len(users))
	for i := range users {
		ids = append(ids, users[i].ID)
	}
	rolesByUser, err := rolesByUserIDs(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	totpByUser, err := totpEnabledByUserIDs(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*zerxv1.User, 0, len(users))
	for i := range users {
		out = append(out, toProtoUser(users[i], rolesByUser[users[i].ID], totpByUser[users[i].ID], s.media))
	}

	return out, nil
}
