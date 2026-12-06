package service

import (
	"fmt"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/model"
)

func newDictTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "dict.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(0)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Dictionary{}, &model.DictionaryItem{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestListDictsPaginatesAfterLastPageDeletion(t *testing.T) {
	db := newDictTestDB(t)
	svc := NewDictService(db)
	ctx := t.Context()
	dicts := make([]model.Dictionary, 101)
	for i := range dicts {
		dicts[i].Type = fmt.Sprintf("type-%d", i+1)
		dicts[i].Name = fmt.Sprintf("Dictionary %d", i+1)
	}
	if err := db.Create(&dicts).Error; err != nil {
		t.Fatal(err)
	}

	list := func(page int32) *zerxv1.ListDictsResponse {
		t.Helper()
		res, err := svc.ListDicts(ctx, connect.NewRequest(&zerxv1.ListDictsRequest{
			Page: &zerxv1.PageRequest{Page: page, PageSize: 100},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	firstPage := list(1)
	if got := firstPage.GetDicts(); len(got) != 100 || got[99].GetId() != dicts[99].ID || firstPage.GetTotal() != 101 {
		t.Fatalf("first page has %d rows and total %d", len(got), firstPage.GetTotal())
	}
	secondPage := list(2)
	rows := secondPage.GetDicts()
	if len(rows) != 1 || rows[0].GetId() != dicts[100].ID || secondPage.GetTotal() != 101 {
		t.Fatalf("second page = %v, total = %d", rows, secondPage.GetTotal())
	}
	if _, err := svc.DeleteDict(ctx, connect.NewRequest(&zerxv1.DeleteDictRequest{Id: rows[0].GetId()})); err != nil {
		t.Fatal(err)
	}
	after := list(2)
	if len(after.GetDicts()) != 0 || after.GetTotal() != 100 {
		t.Fatalf("page two after deletion should be empty with total 100, got %v", after)
	}
}

func TestCreateDictItemRequiresLiveDictionary(t *testing.T) {
	db := newDictTestDB(t)
	svc := NewDictService(db)
	ctx := t.Context()
	live := model.Dictionary{Type: "live"}
	deleted := model.Dictionary{Type: "deleted"}
	for _, dict := range []*model.Dictionary{&live, &deleted} {
		if err := db.Create(dict).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.DeleteDict(ctx, connect.NewRequest(&zerxv1.DeleteDictRequest{Id: deleted.ID})); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		id   uint64
	}{
		{name: "deleted", id: deleted.ID},
		{name: "missing", id: deleted.ID + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateDictItem(t.Context(), connect.NewRequest(&zerxv1.CreateDictItemRequest{
				DictId: tc.id, Label: "Orphan", Value: "orphan",
			}))
			if connect.CodeOf(err) != connect.CodeNotFound {
				t.Fatalf("CreateDictItem = %v, want NotFound", err)
			}
			var count int64
			if err := db.Unscoped().Model(&model.DictionaryItem{}).Where("dict_id = ?", tc.id).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Errorf("items written for dictionary %d = %d, want 0", tc.id, count)
			}
		})
	}

	created, err := svc.CreateDictItem(ctx, connect.NewRequest(&zerxv1.CreateDictItemRequest{
		DictId: live.ID, Label: "Live", Value: "live",
	}))
	if err != nil {
		t.Fatal(err)
	}
	listed, err := svc.ListDictItems(ctx, connect.NewRequest(&zerxv1.ListDictItemsRequest{DictId: live.ID}))
	if err != nil {
		t.Fatal(err)
	}
	items := listed.Msg.GetItems()
	if len(items) != 1 || items[0].GetId() != created.Msg.GetId() || items[0].GetValue() != "live" {
		t.Errorf("listed items = %v, want the newly created item", items)
	}
}

func TestUpdateDictItemRejectsDeletedDictionary(t *testing.T) {
	db := newDictTestDB(t)
	svc := NewDictService(db)
	dict := model.Dictionary{Type: "deleted"}
	if err := db.Create(&dict).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&dict).Error; err != nil {
		t.Fatal(err)
	}
	// Older writes could leave a live item attached to a deleted dictionary.
	orphan := model.DictionaryItem{DictID: dict.ID, Label: "Orphan", Value: "orphan"}
	if err := db.Create(&orphan).Error; err != nil {
		t.Fatal(err)
	}
	_, err := svc.UpdateDictItem(t.Context(), connect.NewRequest(&zerxv1.UpdateDictItemRequest{
		Id: orphan.ID, Label: "Changed", Value: "changed",
	}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("UpdateDictItem = %v, want NotFound", err)
	}
	var saved model.DictionaryItem
	if err := db.First(&saved, orphan.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Value != orphan.Value {
		t.Errorf("saved value = %q, want %q", saved.Value, orphan.Value)
	}
}

func TestCreateDictItemOverlapsDeleteDict(t *testing.T) {
	db := newDictTestDB(t)
	svc := NewDictService(db)
	ctx := t.Context()
	dict := model.Dictionary{Type: "concurrent"}
	if err := db.Create(&dict).Error; err != nil {
		t.Fatal(err)
	}
	deleteReq := connect.NewRequest(&zerxv1.DeleteDictRequest{Id: dict.ID})
	var deleteErr error
	// Start deletion on a separate connection just before the item insert.
	// Fail-fast lock handling lets us exercise the overlap without sleeping.
	if err := db.Callback().Create().Before("gorm:create").Register("test:delete_dictionary", func(*gorm.DB) {
		_, deleteErr = svc.DeleteDict(ctx, deleteReq)
	}); err != nil {
		t.Fatal(err)
	}
	_, createErr := svc.CreateDictItem(ctx, connect.NewRequest(&zerxv1.CreateDictItemRequest{
		DictId: dict.ID, Label: "Concurrent", Value: "concurrent",
	}))
	if deleteErr == nil {
		if connect.CodeOf(createErr) != connect.CodeNotFound {
			t.Fatalf("CreateDictItem after successful concurrent deletion = %v, want NotFound", createErr)
		}
	} else {
		if createErr != nil || connect.CodeOf(deleteErr) != connect.CodeInternal {
			t.Fatalf("concurrent CreateDictItem = %v, DeleteDict = %v", createErr, deleteErr)
		}
		if _, err := svc.DeleteDict(ctx, deleteReq); err != nil {
			t.Fatalf("DeleteDict after CreateDictItem completed: %v", err)
		}
	}

	listed, err := svc.ListDictItems(ctx, connect.NewRequest(&zerxv1.ListDictItemsRequest{DictId: dict.ID}))
	if err != nil {
		t.Fatal(err)
	}
	if items := listed.Msg.GetItems(); len(items) != 0 {
		t.Errorf("deleted dictionary has live items: %v", items)
	}
}
