package casbin

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestPolicyReloadFailsClosed(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	e, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	roles := []string{"editor"}
	const proc = "/zerx.v1.UserService/ListUsers"
	if err := UpdatePolicies(ctx, db, func(tx *gorm.DB) error {
		return SetRoleProcedures(tx, roles[0], []string{proc})
	}); err != nil {
		t.Fatal(err)
	}
	if allowed, err := e.Enforce(ctx, roles, proc); err != nil || !allowed {
		t.Fatalf("valid grant: allowed=%v, err=%v", allowed, err)
	}
	if err := UpdatePolicies(ctx, db, func(tx *gorm.DB) error {
		return tx.Migrator().DropTable("casbin_rule")
	}); err != nil {
		t.Fatal(err)
	}
	if allowed, err := e.Enforce(ctx, roles, proc); err == nil || allowed {
		t.Fatalf("unavailable policy table: allowed=%v, err=%v", allowed, err)
	}
}
