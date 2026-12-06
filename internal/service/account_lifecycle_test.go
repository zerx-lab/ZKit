package service

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/database"
	"github.com/zerx-lab/zkit/internal/model"
)

func openLifecycleReplicas(t *testing.T) [2]*gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "accounts.db") + "?_pragma=journal_mode(WAL)"
	var replicas [2]*gorm.DB
	for i := range replicas {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		replicas[i] = db
	}
	if err := database.Migrate(replicas[0], nil); err != nil {
		t.Fatal(err)
	}
	if err := database.Seed(replicas[0], nil); err != nil {
		t.Fatal(err)
	}
	return replicas
}

func lifecycleRegister(ctx context.Context, svc *AuthService, email string) (*connect.Response[zerxv1.RegisterResponse], error) {
	return svc.Register(ctx, connect.NewRequest(&zerxv1.RegisterRequest{Email: email, Name: "Account", Password: "password1"}))
}

func TestRegisterConcurrentBootstrap(t *testing.T) {
	for _, closed := range []bool{false, true} {
		name := "open"
		if closed {
			name = "closed"
		}
		t.Run(name, func(t *testing.T) {
			replicas := openLifecycleReplicas(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var services [2]*AuthService
			ready := make(chan struct{}, 2)
			release := make(chan struct{})
			for i, db := range replicas {
				services[i] = newAuthService(t, db, config.AuthConfig{})
				if closed {
					if err := services[i].param.Set(ctx, siteRegisterEnabledKey, "false"); err != nil {
						t.Fatal(err)
					}
				}
				var first sync.Once
				// Both replicas complete their initial empty-site read before either
				// can enter its account creation transaction.
				if err := db.Callback().Query().After("gorm:query").Register("test:first_registration_read", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						first.Do(func() {
							ready <- struct{}{}
							select {
							case <-release:
							case <-ctx.Done():
							}
						})
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			type outcome struct {
				roles []string
				err   error
			}
			results := make(chan outcome, 2)
			for i, email := range []string{"one@example.com", "two@example.com"} {
				go func() {
					res, err := lifecycleRegister(ctx, services[i], email)
					if err != nil {
						results <- outcome{err: err}
						return
					}
					claims, err := services[i].issuer.ParseAccess(res.Msg.GetAccessToken())
					if err != nil {
						results <- outcome{err: err}
						return
					}
					results <- outcome{roles: claims.Roles}
				}()
			}
			for range services {
				select {
				case <-ready:
				case <-ctx.Done():
					t.Fatal("register calls did not reach the shared startup state")
				}
			}
			close(release)
			var admins, users, rejected int
			for range services {
				select {
				case result := <-results:
					switch {
					case closed && connect.CodeOf(result.err) == connect.CodeFailedPrecondition:
						rejected++
					case result.err != nil:
						t.Fatal(result.err)
					case slices.Equal(result.roles, []string{model.RoleAdmin}):
						admins++
					case slices.Equal(result.roles, []string{model.RoleUser}):
						users++
					default:
						t.Fatalf("unexpected token roles: %v", result.roles)
					}
				case <-ctx.Done():
					t.Fatal("registration timed out")
				}
			}
			if admins != 1 || (closed && rejected != 1) || (!closed && users != 1) {
				t.Fatalf("admins=%d users=%d rejected=%d", admins, users, rejected)
			}
			if n := countWhere(t, replicas[0], &model.UserRole{}, "role_code = ?", model.RoleAdmin); n != 1 {
				t.Fatalf("persisted admin memberships = %d", n)
			}
		})
	}
}

func TestRegisterBootstrapPolicyAndHistory(t *testing.T) {
	ctx := context.Background()
	t.Run("explicitly disabled", func(t *testing.T) {
		db := newTestDB(t)
		svc := newAuthService(t, db, config.AuthConfig{DisablePublicBootstrap: true})
		if _, err := lifecycleRegister(ctx, svc, "public@example.com"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("public bootstrap = %v", err)
		}
		seedUser(t, db, "offline@example.com", "password1", model.RoleAdmin)
		res, err := lifecycleRegister(ctx, svc, "usual@example.com")
		if err != nil || !slices.Equal(res.Msg.GetUser().GetRoles(), []string{model.RoleUser}) {
			t.Fatalf("ordinary registration after initialization: %v, %v", res, err)
		}
	})
	t.Run("historical accounts", func(t *testing.T) {
		db := newTestDB(t)
		svc := newAuthService(t, db, config.AuthConfig{})
		seedUser(t, db, "old@example.com", "password1", model.RoleAdmin)
		// Simulate an installation left with only deleted rows by an older release.
		if err := db.Where("email = ?", "old@example.com").Delete(&model.User{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := svc.param.Set(ctx, siteRegisterEnabledKey, "false"); err != nil {
			t.Fatal(err)
		}
		if _, err := lifecycleRegister(ctx, svc, "new@example.com"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("historically initialized closed registration = %v", err)
		}
		if err := svc.param.Set(ctx, siteRegisterEnabledKey, "true"); err != nil {
			t.Fatal(err)
		}
		res, err := lifecycleRegister(ctx, svc, "new@example.com")
		if err != nil || !slices.Equal(res.Msg.GetUser().GetRoles(), []string{model.RoleUser}) {
			t.Fatalf("registration reopened with historical users: %v, %v", res, err)
		}
		if _, err := lifecycleRegister(ctx, svc, "new@example.com"); connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Fatalf("duplicate email = %v", err)
		}
	})
}

func TestLastActiveAdminConcurrentMutations(t *testing.T) {
	replicas := openLifecycleReplicas(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	services := [2]*UserService{newUserService(t, replicas[0]), newUserService(t, replicas[1])}
	var ids [2]uint64
	for i, email := range []string{"first@example.com", "second@example.com"} {
		seedUser(t, replicas[0], email, "password1", model.RoleAdmin)
		u, err := gorm.G[model.User](replicas[0]).Where("email = ?", email).Take(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = u.ID
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := services[0].DeleteUser(adminContext(ctx, ids[0]), connect.NewRequest(&zerxv1.DeleteUserRequest{Id: ids[0]}))
		results <- err
	}()
	go func() {
		<-start
		_, err := services[1].UpdateUser(adminContext(ctx, ids[1]), connect.NewRequest(&zerxv1.UpdateUserRequest{
			Id: ids[1], Roles: []string{model.RoleUser}, Status: true,
		}))
		results <- err
	}()
	close(start)
	var succeeded, refused int
	for range 2 {
		select {
		case err := <-results:
			switch {
			case err == nil:
				succeeded++
			case connect.CodeOf(err) == connect.CodeFailedPrecondition:
				refused++
			default:
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("administrator mutations timed out")
		}
	}
	if succeeded != 1 || refused != 1 {
		t.Fatalf("concurrent outcomes: %d succeeded, %d refused", succeeded, refused)
	}
	var remaining model.UserRole
	if err := replicas[0].Where("role_code = ?", model.RoleAdmin).Take(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := services[0].UpdateUser(adminContext(ctx, remaining.UserID), connect.NewRequest(&zerxv1.UpdateUserRequest{
		Id: remaining.UserID, Name: "Renamed", Roles: []string{model.RoleAdmin}, Status: true,
	})); err != nil {
		t.Fatalf("profile update for last active admin: %v", err)
	}
	if _, err := services[0].UpdateUser(adminContext(ctx, remaining.UserID), connect.NewRequest(&zerxv1.UpdateUserRequest{
		Id: remaining.UserID, Roles: []string{model.RoleAdmin}, Status: false,
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("disable last active administrator = %v", err)
	}
}

func adminContext(ctx context.Context, id uint64) context.Context {
	return auth.WithClaims(ctx, &auth.Claims{UserID: id, Roles: []string{model.RoleAdmin}})
}

func TestDelegatedUserMutationsProtectAdminAccounts(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	svc := newUserService(t, db)
	seedUser(t, db, "admin@example.com", "password1", model.RoleAdmin)
	admin, err := gorm.G[model.User](db).Where("email = ?", "admin@example.com").Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Role{Code: "user_manager", Name: "User Manager"}).Error; err != nil {
		t.Fatal(err)
	}
	seedUser(t, db, "manager@example.com", "password1", "user_manager")
	manager, err := gorm.G[model.User](db).Where("email = ?", "manager@example.com").Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	delegated := auth.WithClaims(ctx, &auth.Claims{UserID: manager.ID, Roles: []string{"user_manager"}})
	create := func(ctx context.Context, roles ...string) (*connect.Response[zerxv1.User], error) {
		return svc.CreateUser(ctx, connect.NewRequest(&zerxv1.CreateUserRequest{
			Email: "managed@example.com", Name: "Managed", Password: "password1", Roles: roles,
		}))
	}
	if _, err := create(delegated, model.RoleUser, model.RoleAdmin); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("create admin using delegated policy = %v", err)
	}
	created, err := create(delegated, model.RoleUser)
	if err != nil {
		t.Fatalf("create ordinary user: %v", err)
	}
	ordinaryID := created.Msg.GetId()
	for _, tc := range []struct {
		name string
		call func(context.Context, uint64) error
	}{
		{"update", func(ctx context.Context, id uint64) error {
			_, err := svc.UpdateUser(ctx, connect.NewRequest(&zerxv1.UpdateUserRequest{Id: id, Roles: []string{model.RoleUser}, Status: true}))
			return err
		}},
		{"reset password", func(ctx context.Context, id uint64) error {
			_, err := svc.ResetPassword(ctx, connect.NewRequest(&zerxv1.ResetPasswordRequest{Id: id, Password: "password2"}))
			return err
		}},
		{"disable TOTP", func(ctx context.Context, id uint64) error {
			_, err := svc.DisableUserTotp(ctx, connect.NewRequest(&zerxv1.DisableUserTotpRequest{Id: id}))
			return err
		}},
		{"delete", func(ctx context.Context, id uint64) error {
			_, err := svc.DeleteUser(ctx, connect.NewRequest(&zerxv1.DeleteUserRequest{Id: id}))
			return err
		}},
	} {
		if err := tc.call(delegated, admin.ID); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("delegated %s on an admin = %v", tc.name, err)
		}
		if err := tc.call(adminContext(ctx, manager.ID), admin.ID); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s on an admin with stale admin claims = %v", tc.name, err)
		}
	}
	if _, err := svc.UpdateUser(delegated, connect.NewRequest(&zerxv1.UpdateUserRequest{Id: ordinaryID, Roles: []string{model.RoleAdmin}, Status: true})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("delegated role assignment = %v", err)
	}
	if _, err := svc.ResetPassword(delegated, connect.NewRequest(&zerxv1.ResetPasswordRequest{Id: ordinaryID, Password: "password2"})); err != nil {
		t.Fatalf("delegated ordinary password reset: %v", err)
	}
	if _, err := svc.DisableUserTotp(delegated, connect.NewRequest(&zerxv1.DisableUserTotpRequest{Id: ordinaryID})); err != nil {
		t.Fatalf("delegated ordinary TOTP disable: %v", err)
	}
	if _, err := svc.DeleteUser(delegated, connect.NewRequest(&zerxv1.DeleteUserRequest{Id: ordinaryID})); err != nil {
		t.Fatalf("delegated ordinary delete: %v", err)
	}
}

func TestAccountDisableRevokesRefresh(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	authSvc := newAuthService(t, db, config.AuthConfig{})
	users := newUserService(t, db)
	if _, err := lifecycleRegister(ctx, authSvc, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	ordinary, err := lifecycleRegister(ctx, authSvc, "ordinary@example.com")
	if err != nil {
		t.Fatal(err)
	}
	id := ordinary.Msg.GetUser().GetId()
	refresh := connect.NewRequest(&zerxv1.RefreshRequest{RefreshToken: ordinary.Msg.GetRefreshToken()})
	update := &zerxv1.UpdateUserRequest{Id: id, Name: "Ordinary", Roles: []string{model.RoleUser}, Status: true}
	if _, err := users.UpdateUser(ctx, connect.NewRequest(update)); err != nil {
		t.Fatal(err)
	}
	if _, err := authSvc.Refresh(ctx, refresh); err != nil {
		t.Fatalf("refresh after non-sensitive update: %v", err)
	}
	if err := db.Exec(`CREATE TRIGGER deny_session_delete BEFORE DELETE ON user_sessions BEGIN SELECT RAISE(ABORT, 'session delete failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	update.Status = false
	if _, err := users.UpdateUser(ctx, connect.NewRequest(update)); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("disable with session store failure = %v", err)
	}
	if _, err := authSvc.Refresh(ctx, refresh); err != nil {
		t.Fatalf("failed revocation must roll back disabled status: %v", err)
	}
	if err := db.Exec("DROP TRIGGER deny_session_delete").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := users.UpdateUser(ctx, connect.NewRequest(update)); err != nil {
		t.Fatal(err)
	}
	if n := countWhere(t, db, &model.UserSession{}, "user_id = ?", id); n != 0 {
		t.Fatalf("disabled user has %d sessions", n)
	}
	if _, err := authSvc.Refresh(ctx, refresh); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("refresh after disable = %v", err)
	}
	if err := db.Create(&model.UserSession{ID: ordinary.Msg.GetSessionId(), UserID: id, ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := authSvc.Refresh(ctx, refresh); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("disabled account with live session = %v", err)
	}
}
