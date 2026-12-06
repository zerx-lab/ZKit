package auth

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/casbin"
)

// stubRequest is a minimal connect.AnyRequest for interceptor testing.
type stubRequest struct {
	connect.AnyRequest
	proc string
}

func (s stubRequest) Spec() connect.Spec { return connect.Spec{Procedure: s.proc} }

func TestCasbinInterceptorMultiRole(t *testing.T) {
	const proc = "/zerx.v1.UserService/ListUsers"

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	e, err := casbin.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := casbin.UpdatePolicies(t.Context(), db, func(tx *gorm.DB) error {
		return casbin.SetRoleProcedures(tx, "editor", []string{proc})
	}); err != nil {
		t.Fatal(err)
	}

	public := map[string]bool{}
	selfServe := map[string]bool{}
	interceptor := NewCasbinInterceptor(e, public, selfServe, nil)

	noop := connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&struct{}{}), nil
	})

	t.Run("admin bypasses casbin", func(t *testing.T) {
		ctx := WithClaims(context.Background(), &Claims{UserID: 1, Roles: []string{"admin"}})
		req := stubRequest{proc: proc}
		_, err := interceptor(noop)(ctx, req)
		if err != nil {
			t.Errorf("admin with Roles=[admin]: got error %v, want nil", err)
		}
	})

	t.Run("editor granted proc is allowed", func(t *testing.T) {
		ctx := WithClaims(context.Background(), &Claims{UserID: 2, Roles: []string{"editor"}})
		req := stubRequest{proc: proc}
		_, err := interceptor(noop)(ctx, req)
		if err != nil {
			t.Errorf("editor with granted proc: got error %v, want nil", err)
		}
	})

	t.Run("viewer not granted gets PermissionDenied", func(t *testing.T) {
		ctx := WithClaims(context.Background(), &Claims{UserID: 3, Roles: []string{"viewer"}})
		req := stubRequest{proc: proc}
		_, err := interceptor(noop)(ctx, req)
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("viewer without grant: got code %v, want PermissionDenied", connect.CodeOf(err))
		}
	})

	t.Run("multi-role any-match allows", func(t *testing.T) {
		// viewer+editor: editor has the grant, so allow.
		ctx := WithClaims(context.Background(), &Claims{UserID: 4, Roles: []string{"viewer", "editor"}})
		req := stubRequest{proc: proc}
		_, err := interceptor(noop)(ctx, req)
		if err != nil {
			t.Errorf("viewer+editor: got error %v, want nil", err)
		}
	})
}
