package service

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestMenuParentValidationKeepsTreeReachable(t *testing.T) {
	db := newTestDB(t)
	svc := NewMenuService(db, nil)
	ctx := t.Context()

	create := func(name string, parentID uint64) uint64 {
		t.Helper()
		res, err := svc.CreateMenu(ctx, connect.NewRequest(&zerxv1.CreateMenuRequest{
			Name: name, Title: name, ParentId: parentID,
		}))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return res.Msg.GetId()
	}
	root := create("parent-check-root", 0)
	child := create("parent-check-child", root)
	grandchild := create("parent-check-grandchild", child)
	other := create("parent-check-other", 0)
	deleted := create("parent-check-deleted", 0)
	if _, err := svc.DeleteMenu(ctx, connect.NewRequest(&zerxv1.DeleteMenuRequest{Id: deleted})); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		id   uint64
	}{
		{name: "missing", id: deleted + 1},
		{name: "deleted", id: deleted},
	} {
		t.Run("create/"+tc.name, func(t *testing.T) {
			name := "parent-check-orphan-" + tc.name
			_, err := svc.CreateMenu(t.Context(), connect.NewRequest(&zerxv1.CreateMenuRequest{
				Name: name, Title: name, ParentId: tc.id,
			}))
			if connect.CodeOf(err) != connect.CodeNotFound {
				t.Fatalf("create with %s parent: %v, want NotFound", tc.name, err)
			}
			if n := countWhere(t, db.Unscoped(), &model.Menu{}, "name = ?", name); n != 0 {
				t.Errorf("rejected creation left %d rows", n)
			}
		})
	}

	for _, tc := range []struct {
		name string
		id   uint64
		code connect.Code
	}{
		{name: "missing", id: deleted + 1, code: connect.CodeNotFound},
		{name: "deleted", id: deleted, code: connect.CodeNotFound},
		{name: "self", id: root, code: connect.CodeInvalidArgument},
		{name: "descendant", id: grandchild, code: connect.CodeInvalidArgument},
	} {
		t.Run("update/"+tc.name, func(t *testing.T) {
			_, err := svc.UpdateMenu(t.Context(), connect.NewRequest(&zerxv1.UpdateMenuRequest{
				Id: root, Name: "invalid-update", Title: "invalid-update", ParentId: tc.id,
			}))
			if connect.CodeOf(err) != tc.code {
				t.Errorf("update with %s parent: %v, want %v", tc.name, err, tc.code)
			}
		})
	}

	list := func() []*zerxv1.Menu {
		t.Helper()
		res, err := svc.ListMenus(ctx, connect.NewRequest(&zerxv1.ListMenusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetMenus()
	}
	findMenu := func(menus []*zerxv1.Menu, id uint64) *zerxv1.Menu {
		t.Helper()
		index := slices.IndexFunc(menus, func(menu *zerxv1.Menu) bool { return menu.GetId() == id })
		if index < 0 {
			t.Fatalf("menu %d missing at expected level", id)
		}
		return menus[index]
	}
	original := findMenu(list(), root)
	if original.GetTitle() != "parent-check-root" {
		t.Errorf("rejected update changed root title to %q", original.GetTitle())
	}
	findMenu(findMenu(original.GetChildren(), child).GetChildren(), grandchild)

	for _, target := range []uint64{other, 0} {
		_, err := svc.UpdateMenu(ctx, connect.NewRequest(&zerxv1.UpdateMenuRequest{
			Id: root, Name: "parent-check-root", Title: "parent-check-root", ParentId: target,
		}))
		if err != nil {
			t.Fatalf("move menu below %d: %v", target, err)
		}
		level := list()
		if target != 0 {
			level = findMenu(level, target).GetChildren()
		}
		moved := findMenu(level, root)
		findMenu(findMenu(moved.GetChildren(), child).GetChildren(), grandchild)
	}
}
