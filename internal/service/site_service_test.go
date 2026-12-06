package service

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/media"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/param"
	"github.com/zerx-lab/zkit/internal/storage"
)

func newSiteService(t *testing.T) *SiteSettingsService {
	t.Helper()
	db := newTestDB(t)
	cache := param.New(db)
	if err := cache.Load(context.Background()); err != nil {
		t.Fatalf("load params: %v", err)
	}
	cfg := config.StorageConfig{Driver: "local", LocalDir: t.TempDir(), LocalBaseURL: "/uploads", SignedURLTTL: time.Hour}
	store, err := storage.New(cfg)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	return NewSiteSettingsService(db, cache, media.New(store, cfg, []byte("test-sign-key")), false)
}

func TestGetSiteSettingsRegisterDefaults(t *testing.T) {
	svc := newSiteService(t)
	res, err := svc.GetSiteSettings(context.Background(), connect.NewRequest(&zerxv1.GetSiteSettingsRequest{}))
	if err != nil {
		t.Fatalf("GetSiteSettings: %v", err)
	}
	if !res.Msg.GetRegisterEnabled() {
		t.Fatal("register_enabled default want true")
	}
	if !res.Msg.GetRegisterOpen() {
		t.Fatal("register_open want true by default")
	}
	if res.Msg.GetRegisterDefaultRole() != model.RoleUser {
		t.Fatalf("default role = %q, want user", res.Msg.GetRegisterDefaultRole())
	}
}

func TestUpdateSiteSettingsRejectsAdminDefaultRole(t *testing.T) {
	svc := newSiteService(t)
	_, err := svc.UpdateSiteSettings(context.Background(), connect.NewRequest(&zerxv1.UpdateSiteSettingsRequest{
		RegisterEnabled:     true,
		RegisterDefaultRole: model.RoleAdmin,
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("update admin default = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateSiteSettingsRejectsUnknownDefaultRole(t *testing.T) {
	svc := newSiteService(t)
	_, err := svc.UpdateSiteSettings(context.Background(), connect.NewRequest(&zerxv1.UpdateSiteSettingsRequest{
		RegisterDefaultRole: "missing",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("update missing role = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateSiteSettingsPreservesOtherSectionAcrossReplicas(t *testing.T) {
	ctx := context.Background()
	a := newSiteService(t)
	update := func(svc *SiteSettingsService, req *zerxv1.UpdateSiteSettingsRequest) *zerxv1.SiteSettings {
		t.Helper()
		res, err := svc.UpdateSiteSettings(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatalf("UpdateSiteSettings: %v", err)
		}
		return res.Msg
	}
	update(a, &zerxv1.UpdateSiteSettingsRequest{Name: "Old site", RegisterEnabled: true})
	otherCache := param.New(a.db)
	if err := otherCache.Load(ctx); err != nil {
		t.Fatal(err)
	}
	b := NewSiteSettingsService(a.db, otherCache, a.media, false)

	update(a, &zerxv1.UpdateSiteSettingsRequest{
		Scope: zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_REGISTRATION, Name: "Stale site", RegisterEnabled: false,
	})
	update(b, &zerxv1.UpdateSiteSettingsRequest{
		Scope: zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_IDENTITY, Name: "New site",
		Logo: "https://example.com/logo.png", Domain: "example.com", RegisterEnabled: true, RegisterDefaultRole: model.RoleAdmin,
	})
	if err := a.cache.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	settings := a.current(ctx)
	if settings.GetName() != "New site" || settings.GetLogo() != "https://example.com/logo.png" ||
		settings.GetDomain() != "example.com" || settings.GetRegisterEnabled() || settings.GetRegisterDefaultRole() != model.RoleUser {
		t.Fatalf("section writes clobbered settings: %v", settings)
	}

	legacy := update(a, &zerxv1.UpdateSiteSettingsRequest{Name: "Legacy site", RegisterEnabled: true})
	if legacy.GetName() != "Legacy site" || legacy.GetLogo() != "" || legacy.GetDomain() != "" || !legacy.GetRegisterEnabled() {
		t.Fatalf("unscoped write did not replace both sections: %v", legacy)
	}
}

func TestUpdateSiteSettingsRollsBackWholeSection(t *testing.T) {
	ctx := context.Background()
	svc := newSiteService(t)
	request := &zerxv1.UpdateSiteSettingsRequest{
		Scope: zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_IDENTITY,
		Name: "Original site", Logo: "https://example.com/original.png", Domain: "original.example.com",
	}
	if _, err := svc.UpdateSiteSettings(ctx, connect.NewRequest(request)); err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Exec(`CREATE TRIGGER reject_site_name BEFORE UPDATE ON sys_params
		WHEN NEW.key = 'site.name' BEGIN SELECT RAISE(ABORT, 'invalid site name'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateSiteSettings(ctx, connect.NewRequest(&zerxv1.UpdateSiteSettingsRequest{
		Scope: request.GetScope(), Name: "Rejected site", Logo: "https://example.com/new.png", Domain: "new.example.com",
	})); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("partially rejected section: %v", err)
	}
	check := func() {
		t.Helper()
		got := svc.current(ctx)
		if got.GetName() != request.GetName() || got.GetLogo() != request.GetLogo() || got.GetDomain() != request.GetDomain() {
			t.Fatalf("failed write exposed partial section: %v", got)
		}
	}
	check()
	if err := svc.cache.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestGetSiteSettingsRegisterOpenFollowsBootstrapPolicy(t *testing.T) {
	ctx := context.Background()
	svc := newSiteService(t)
	svc.disablePublicBootstrap = true
	if got := svc.current(ctx); !got.GetRegisterEnabled() || got.GetRegisterOpen() {
		t.Fatalf("offline bootstrap unexpectedly advertised public registration: %v", got)
	}
	user := model.User{Email: "historical@example.com", Name: "Historical", Status: true}
	if err := svc.db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if got := svc.current(ctx); !got.GetRegisterOpen() {
		t.Fatalf("initialized site with enabled registration should be open: %v", got)
	}
	if err := svc.db.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.cache.Set(ctx, siteRegisterEnabledKey, "false"); err != nil {
		t.Fatal(err)
	}
	svc.disablePublicBootstrap = false
	if got := svc.current(ctx); got.GetRegisterOpen() {
		t.Fatalf("historical account should not reopen bootstrap: %v", got)
	}
}

func TestGetSiteSettingsRegisterClosedWhenDisabled(t *testing.T) {
	db := newTestDB(t)
	cache := param.New(db)
	_ = cache.Load(context.Background())
	cfg := config.StorageConfig{Driver: "local", LocalDir: t.TempDir(), LocalBaseURL: "/uploads", SignedURLTTL: time.Hour}
	store, _ := storage.New(cfg)
	svc := NewSiteSettingsService(db, cache, media.New(store, cfg, []byte("test-sign-key")), false)
	seedUser(t, db, "a@b.com", "password1", model.RoleAdmin)
	if err := cache.Set(context.Background(), siteRegisterEnabledKey, "false"); err != nil {
		t.Fatalf("disable register: %v", err)
	}

	res, err := svc.GetSiteSettings(context.Background(), connect.NewRequest(&zerxv1.GetSiteSettingsRequest{}))
	if err != nil {
		t.Fatalf("GetSiteSettings: %v", err)
	}
	if res.Msg.GetRegisterEnabled() || res.Msg.GetRegisterOpen() {
		t.Fatal("register want closed after explicit disable")
	}
}
