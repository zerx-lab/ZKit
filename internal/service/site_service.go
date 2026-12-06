package service

import (
	"context"
	"errors"
	"maps"
	"slices"

	"connectrpc.com/connect"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/accounts"
	"github.com/zerx-lab/zkit/internal/audit"
	"github.com/zerx-lab/zkit/internal/media"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/param"
)

// Fixed parameter keys backing the site settings.
const (
	siteNameKey                = "site.name"
	siteLogoKey                = "site.logo"
	siteDomainKey              = "site.domain"
	siteRegisterEnabledKey     = "site.register_enabled"
	siteRegisterDefaultRoleKey = "site.register_default_role"
)

// SiteSettingsService implements zerxv1connect.SiteSettingsServiceHandler,
// persisting site-wide presentation settings as fixed-key system parameters.
type SiteSettingsService struct {
	db                     *gorm.DB
	cache                  *param.Cache
	media                  *media.Media
	disablePublicBootstrap bool
}

var _ zerxv1connect.SiteSettingsServiceHandler = (*SiteSettingsService)(nil)

// NewSiteSettingsService constructs the site settings handler.
func NewSiteSettingsService(db *gorm.DB, cache *param.Cache, m *media.Media, disablePublicBootstrap bool) *SiteSettingsService {
	return &SiteSettingsService{db: db, cache: cache, media: m, disablePublicBootstrap: disablePublicBootstrap}
}

func siteRegisterEnabled(cache *param.Cache) bool {
	v, ok := cache.Get(siteRegisterEnabledKey)
	if !ok || v == "" {
		return true
	}
	return v != "false"
}

func siteRegisterDefaultRole(cache *param.Cache) string {
	v, _ := cache.Get(siteRegisterDefaultRoleKey)
	return defaultRegistrationRole(v)
}

func defaultRegistrationRole(role string) string {
	if role == "" {
		return model.RoleUser
	}
	return role
}

func boolParam(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func (s *SiteSettingsService) current(ctx context.Context) *zerxv1.SiteSettings {
	values := s.cache.Values(siteNameKey, siteLogoKey, siteDomainKey, siteRegisterEnabledKey, siteRegisterDefaultRoleKey)
	enabled := values[3] != "false"
	initialized, err := accounts.Initialized(ctx, s.db)
	return &zerxv1.SiteSettings{
		Name:                values[0],
		Logo:                s.media.ResolveLogo(values[1]),
		Domain:              values[2],
		RegisterEnabled:     enabled,
		RegisterOpen:        err == nil && ((initialized && enabled) || (!initialized && !s.disablePublicBootstrap)),
		RegisterDefaultRole: defaultRegistrationRole(values[4]),
	}
}

func (s *SiteSettingsService) GetSiteSettings(ctx context.Context, _ *connect.Request[zerxv1.GetSiteSettingsRequest]) (*connect.Response[zerxv1.SiteSettings], error) {
	return connect.NewResponse(s.current(ctx)), nil
}

func (s *SiteSettingsService) UpdateSiteSettings(ctx context.Context, req *connect.Request[zerxv1.UpdateSiteSettingsRequest]) (*connect.Response[zerxv1.SiteSettings], error) {
	scope := req.Msg.GetScope()
	const (
		all          = zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_UNSPECIFIED
		identity     = zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_IDENTITY
		registration = zerxv1.SiteSettingsUpdateScope_SITE_SETTINGS_UPDATE_SCOPE_REGISTRATION
	)
	if scope != all && scope != identity && scope != registration {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unknown site settings update scope"))
	}

	updates := make(map[string]string, 5)
	if scope == all || scope == identity {
		updates[siteNameKey] = req.Msg.GetName()
		updates[siteLogoKey] = s.media.NormalizeStored(req.Msg.GetLogo())
		updates[siteDomainKey] = req.Msg.GetDomain()
	}
	if scope == all || scope == registration {
		roleCode := defaultRegistrationRole(req.Msg.GetRegisterDefaultRole())
		if roleCode == model.RoleAdmin {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("register default role cannot be admin"))
		}
		if _, err := gorm.G[model.Role](s.db).Where("code = ?", roleCode).First(ctx); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("register default role not found"))
			}
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		updates[siteRegisterEnabledKey] = boolParam(req.Msg.GetRegisterEnabled())
		updates[siteRegisterDefaultRoleKey] = roleCode
	}

	keys := slices.Collect(maps.Keys(updates))
	previous := s.cache.Values(keys...)
	if err := s.cache.SetMany(ctx, updates); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	before := make(map[string]string, len(keys))
	for i, key := range keys {
		before[key] = previous[i]
	}
	audit.Record(ctx, auditJSON(map[string]any{"before": before, "after": updates}))
	return connect.NewResponse(s.current(ctx)), nil
}
