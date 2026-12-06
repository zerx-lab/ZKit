package service

import (
	"slices"
	"testing"

	"connectrpc.com/connect"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestRolePolicyReplacementRollsBackAllPermissions(t *testing.T) {
	db := newTestDB(t)
	e := newEnforcer(t, db)
	roles := NewRoleService(db)
	ctx := t.Context()
	const role = model.RoleUser
	const before = zerxv1connect.UserServiceListUsersProcedure
	const after = zerxv1connect.UserServiceCreateUserProcedure
	set := func(procedure string, menu, button uint64) error {
		_, err := roles.SetRolePermissions(ctx, connect.NewRequest(&zerxv1.SetRolePermissionsRequest{
			RoleCode: role, Procedures: []string{procedure}, MenuIds: []uint64{menu}, ButtonIds: []uint64{button},
		}))
		return err
	}
	if err := set(before, 1, 2); err != nil {
		t.Fatal(err)
	}
	if !enforceProc(t, e, role, before) {
		t.Fatal("initial grant missing")
	}
	if err := db.Exec(`CREATE TRIGGER fail_policy_insert BEFORE INSERT ON casbin_rule
		BEGIN SELECT RAISE(ABORT, 'policy write rejected by database'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := set(after, 3, 4); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("failed write returned %v", err)
	}
	got, err := roles.GetRolePermissions(ctx, connect.NewRequest(&zerxv1.GetRolePermissionsRequest{RoleCode: role}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Msg.GetProcedures(), []string{before}) ||
		!slices.Equal(got.Msg.GetMenuIds(), []uint64{1}) || !slices.Equal(got.Msg.GetButtonIds(), []uint64{2}) {
		t.Fatalf("failed replacement changed permissions: %v", got.Msg)
	}
	if !enforceProc(t, e, role, before) || enforceProc(t, e, role, after) {
		t.Fatal("failed replacement changed authorization")
	}
}

func TestAPIPolicyCleanup(t *testing.T) {
	db := newTestDB(t)
	e := newEnforcer(t, db)
	apis, roles := NewApiService(db), NewRoleService(db)
	ctx := t.Context()
	const role = model.RoleUser
	const live = zerxv1connect.UserServiceListUsersProcedure
	const removed = zerxv1connect.UserServiceCreateUserProcedure
	const orphan = "/zerx.v1.OldService/RemovedMethod"
	if err := casbin.UpdatePolicies(ctx, db, func(tx *gorm.DB) error {
		return casbin.SetRoleProcedures(tx, role, []string{live, removed, orphan})
	}); err != nil {
		t.Fatal(err)
	}
	if !enforceProc(t, e, role, orphan) || !enforceProc(t, e, role, removed) {
		t.Fatal("expected retained legacy grants before cleanup")
	}
	if _, err := apis.SyncApis(ctx, connect.NewRequest(&zerxv1.SyncApisRequest{})); err != nil {
		t.Fatal(err)
	}
	if enforceProc(t, e, role, orphan) || !enforceProc(t, e, role, live) {
		t.Fatal("catalog sync should remove only orphan grants")
	}

	api, err := gorm.G[model.API](db).Where("procedure = ?", removed).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apis.DeleteApi(ctx, connect.NewRequest(&zerxv1.DeleteApiRequest{Id: api.ID})); err != nil {
		t.Fatal(err)
	}
	if enforceProc(t, e, role, removed) || !enforceProc(t, e, role, live) {
		t.Fatal("deleting an API should revoke only the grants for that API")
	}
	if _, err := roles.SetRolePermissions(ctx, connect.NewRequest(&zerxv1.SetRolePermissionsRequest{
		RoleCode: role, Procedures: []string{removed},
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("recreating a grant for a deleted catalog entry returned %v", err)
	}
	if enforceProc(t, e, role, removed) || !enforceProc(t, e, role, live) {
		t.Fatal("invalid replacement changed authorization")
	}
}
