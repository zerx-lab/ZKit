package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/audit"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/plugin"
	"github.com/zerx-lab/zkit/internal/plugin/installer"
)

// PluginService exposes the compiled-in plugin registry, runtime enable/disable
// state, and scaffold-style install/uninstall of plugin source packages.
//
// Compile-time model: install/uninstall write source to disk and edit all.go but
// do NOT run new code in the current process; a rebuild + restart applies them
// (air auto-restarts in dev). Install/uninstall are admin-only AND gated by
// uploadAllowed (off in prod by default) since they write executable source.
type PluginService struct {
	state         *plugin.State
	db            *gorm.DB
	logger        *slog.Logger
	uploadAllowed bool
	projectRoot   string // repo root to write into
	module        string // Go module path (for all.go import lines)
	devGen        bool   // run `task gen` after install/uninstall (dev only)
	plugins       []plugin.Plugin

	mu             sync.RWMutex // serializes lifecycle changes and protects pendingRemoval
	pendingRemoval map[string]bool
}

var _ zerxv1connect.PluginServiceHandler = (*PluginService)(nil)

// NewPluginService constructs the handler. uploadAllowed/projectRoot/module/
// devGen configure install/uninstall; a zero PluginConfig disables uploads.
func NewPluginService(state *plugin.State, db *gorm.DB, logger *slog.Logger, uploadAllowed bool, projectRoot, module string, devGen bool) *PluginService {
	return &PluginService{
		state:          state,
		db:             db,
		logger:         logger,
		uploadAllowed:  uploadAllowed,
		projectRoot:    projectRoot,
		module:         module,
		devGen:         devGen,
		plugins:        plugin.All(),
		pendingRemoval: make(map[string]bool),
	}
}

func (s *PluginService) ListPlugins(_ context.Context, _ *connect.Request[zerxv1.ListPluginsRequest]) (*connect.Response[zerxv1.ListPluginsResponse], error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*zerxv1.PluginInfo, 0, len(s.plugins))
	for _, p := range s.plugins {
		out = append(out, s.toInfo(p))
	}
	return connect.NewResponse(&zerxv1.ListPluginsResponse{Plugins: out, UploadAllowed: s.uploadAllowed}), nil
}

// ListPublicPages is anonymous: it returns the public pages of enabled plugins
// for the unauthenticated /pub/$ route to resolve. Disabled plugins' pages are
// omitted (their route renders NotFound).
func (s *PluginService) ListPublicPages(_ context.Context, _ *connect.Request[zerxv1.ListPublicPagesRequest]) (*connect.Response[zerxv1.ListPublicPagesResponse], error) {
	pages := s.state.EnabledPublicPages()
	out := make([]*zerxv1.PluginPublicPage, 0, len(pages))
	for i := range pages {
		out = append(out, &zerxv1.PluginPublicPage{Path: pages[i].Path, Component: pages[i].Component, Title: pages[i].Title})
	}
	return connect.NewResponse(&zerxv1.ListPublicPagesResponse{Pages: out}), nil
}

// toInfo builds the admin-facing PluginInfo while the caller holds s.mu.
func (s *PluginService) toInfo(p plugin.Plugin) *zerxv1.PluginInfo {
	jobs := make([]string, 0, len(p.JobHandlers()))
	for k := range p.JobHandlers() {
		jobs = append(jobs, k)
	}
	var menus []*zerxv1.PluginMenu
	var collect func(nodes []plugin.MenuNode)
	collect = func(nodes []plugin.MenuNode) {
		for i := range nodes {
			menus = append(menus, &zerxv1.PluginMenu{Name: nodes[i].Name, Path: nodes[i].Path, Title: nodes[i].Title})
			collect(nodes[i].Children)
		}
	}
	collect(p.SeedMenus())
	pages := make([]*zerxv1.PluginPublicPage, 0, len(p.PublicPages()))
	for _, pg := range p.PublicPages() {
		pages = append(pages, &zerxv1.PluginPublicPage{Path: pg.Path, Component: pg.Component, Title: pg.Title})
	}
	return &zerxv1.PluginInfo{
		Name:           p.Name(),
		Enabled:        s.state.IsEnabled(p.Name()),
		PendingRemoval: s.pendingRemoval[p.Name()],
		Services:       p.Services(),
		Tables:         p.TableNames(),
		MigrationCount: int32(len(p.Migrations())),
		MenuCount:      int32(len(menus)),
		JobHandlers:    jobs,
		Menus:          menus,
		PublicPages:    pages,
	}
}

func (s *PluginService) SetPluginEnabled(ctx context.Context, req *connect.Request[zerxv1.SetPluginEnabledRequest]) (*connect.Response[zerxv1.PluginInfo], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := req.Msg.GetName()
	target, err := s.registeredPlugin(name)
	if err != nil {
		return nil, err
	}
	if s.pendingRemoval[name] {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("plugin is pending removal: "+name))
	}

	if err := s.state.SetEnabled(ctx, name, req.Msg.GetEnabled()); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	audit.Record(ctx, auditJSON(map[string]any{"after": map[string]any{"name": name, "enabled": req.Msg.GetEnabled()}}))

	return connect.NewResponse(s.toInfo(target)), nil
}

// InstallPlugin unpacks an uploaded plugin source package and wires it into
// all.go. Admin-only (Casbin) + gated by uploadAllowed. Effect requires a
// rebuild/restart (auto via air in dev).
func (s *PluginService) InstallPlugin(ctx context.Context, req *connect.Request[zerxv1.InstallPluginRequest]) (*connect.Response[zerxv1.InstallPluginResponse], error) {
	if !s.uploadAllowed {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("plugin upload is disabled (set PLUGIN_UPLOAD_ENABLED=true to allow)"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := installer.Install(req.Msg.GetPackage(), s.projectRoot, s.module)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	delete(s.pendingRemoval, res.Name)
	// Record audit BEFORE kicking off gen: the async gen may trigger an air
	// rebuild that restarts this process.
	audit.Record(ctx, auditJSON(map[string]any{"after": map[string]any{"installed": res.Name}}))
	s.maybeGen()
	return connect.NewResponse(&zerxv1.InstallPluginResponse{
		Name:           res.Name,
		PendingRestart: true,
		Message:        pendingCode(s.devGen),
	}), nil
}

// UninstallPlugin removes a plugin's source + all.go lines, optionally purging
// its data. Admin-only + gated by uploadAllowed. Effect requires rebuild/restart.
func (s *PluginService) UninstallPlugin(ctx context.Context, req *connect.Request[zerxv1.UninstallPluginRequest]) (*connect.Response[zerxv1.UninstallPluginResponse], error) {
	if !s.uploadAllowed {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("plugin upload is disabled (set PLUGIN_UPLOAD_ENABLED=true to allow)"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := req.Msg.GetName()
	target, err := s.registeredPlugin(name)
	if err != nil {
		return nil, err
	}

	// Source removal is idempotent, so a failed delete or purge can be retried
	// with the same declarations from the current binary.
	if _, err := installer.Uninstall(s.projectRoot, s.module, name); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if req.Msg.GetPurgeData() {
		if err := s.teardownData(ctx, target); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("purge plugin %q: %w", name, err))
		}
	}
	s.pendingRemoval[name] = true
	audit.Record(ctx, auditJSON(map[string]any{"after": map[string]any{
		"uninstalled": name,
		"purged":      req.Msg.GetPurgeData(),
	}}))
	s.maybeGen()
	return connect.NewResponse(&zerxv1.UninstallPluginResponse{
		PendingRestart: true,
		Message:        pendingCode(s.devGen),
	}), nil
}

func (s *PluginService) registeredPlugin(name string) (plugin.Plugin, error) {
	for _, p := range s.plugins {
		if p.Name() == name {
			return p, nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown plugin: "+name))
}

// maybeGen runs `task gen` after a source change in dev so air rebuilds with
// generated code. It runs ASYNCHRONOUSLY in a detached background context: (1)
// the install/uninstall RPC returns immediately (task gen takes ~tens of
// seconds; blocking the request would look "unresponsive"), and (2) the detached
// context means air restarting this process (triggered by the very source change
// we just made) does not cancel the request ctx and kill the response. Files are
// already on disk when we return, so the operation has already succeeded; gen +
// rebuild is the eventual-consistency step. Best-effort; prod has no toolchain.
func (s *PluginService) maybeGen() {
	if !s.devGen {
		return
	}
	go func() {
		cmd := exec.CommandContext(context.Background(), "task", "gen")
		cmd.Dir = s.projectRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			s.logger.Warn("plugin: task gen failed (run it manually)", "err", err, "out", string(out))
		}
	}()
}

// pendingCode returns a locale-independent code the client localizes
// (pluginPage.pendingDev / pluginPage.pendingProd), avoiding a server-side
// hardcoded-language string in the toast.
func pendingCode(devGen bool) string {
	if devGen {
		return "dev"
	}
	return "prod"
}

// teardownData uses published declarations as ownership keys. Prefixes overlap
// for legal plugin names such as shop and shop_tools.
func (s *PluginService) teardownData(ctx context.Context, p plugin.Plugin) error {
	tables := p.TableNames()
	isMySQL := s.db.Name() == "mysql"
	// MySQL DROP TABLE implicitly commits. Keep it outside the policy transaction
	// and leave the migration ledger intact until all tables have been dropped.
	if isMySQL {
		if err := dropPluginTables(s.db.WithContext(ctx), tables); err != nil {
			return err
		}
	}
	return casbin.UpdatePolicies(ctx, s.db, func(tx *gorm.DB) error {
		if !isMySQL {
			if err := dropPluginTables(tx, tables); err != nil {
				return err
			}
		}
		if err := deletePluginMenus(tx, p.SeedMenus()); err != nil {
			return err
		}
		if err := deletePluginJobs(tx, p.JobHandlers()); err != nil {
			return err
		}
		if services := p.Services(); len(services) > 0 {
			if err := deletePluginAPIs(tx, services); err != nil {
				return err
			}
			if err := casbin.RemoveServices(tx, services); err != nil {
				return err
			}
		}
		if migrations := p.Migrations(); len(migrations) > 0 {
			ids := make([]string, 0, len(migrations))
			for _, m := range migrations {
				ids = append(ids, m.ID)
			}
			if err := pluginKeys(tx.Table("migrations"), "id", ids).Delete(nil).Error; err != nil {
				return fmt.Errorf("delete migrations: %w", err)
			}
		}
		return pluginKeys(tx, "name", []string{p.Name()}).Delete(&model.PluginState{}).Error
	})
}

func dropPluginTables(db *gorm.DB, tables []string) error {
	// The declarations normally follow migration order. Drop dependents first.
	// Avoid GORM's dialect-specific CASCADE or disabling foreign-key checks.
	for i := len(tables) - 1; i >= 0; i-- {
		if err := db.Exec("DROP TABLE IF EXISTS ?", clause.Table{Name: tables[i]}).Error; err != nil {
			return fmt.Errorf("drop table %s: %w", tables[i], err)
		}
	}
	return nil
}

func deletePluginMenus(tx *gorm.DB, nodes []plugin.MenuNode) error {
	if len(nodes) == 0 {
		return nil
	}
	var names []string
	var collect func([]plugin.MenuNode)
	collect = func(nodes []plugin.MenuNode) {
		for _, node := range nodes {
			names = append(names, node.Name)
			collect(node.Children)
		}
	}
	collect(nodes)
	menuIDs := pluginKeys(tx.Unscoped().Model(&model.Menu{}).Select("id"), "name", names)
	buttonIDs := tx.Unscoped().Model(&model.MenuButton{}).Select("id").Where("menu_id IN (?)", menuIDs)
	if err := tx.Where("button_id IN (?)", buttonIDs).Delete(&model.RoleButton{}).Error; err != nil {
		return fmt.Errorf("delete role buttons: %w", err)
	}
	if err := tx.Unscoped().Where("menu_id IN (?)", menuIDs).Delete(&model.MenuButton{}).Error; err != nil {
		return fmt.Errorf("delete menu buttons: %w", err)
	}
	if err := tx.Where("menu_id IN (?)", menuIDs).Delete(&model.RoleMenu{}).Error; err != nil {
		return fmt.Errorf("delete role menus: %w", err)
	}
	return pluginKeys(tx.Unscoped(), "name", names).Delete(&model.Menu{}).Error
}

func deletePluginJobs(tx *gorm.DB, handlers map[string]plugin.JobHandler) error {
	if len(handlers) == 0 {
		return nil
	}
	keys := slices.Collect(maps.Keys(handlers))
	jobIDs := pluginKeys(tx.Unscoped().Model(&model.ScheduledJob{}).Select("id"), "handler", keys)
	if err := tx.Where("job_id IN (?)", jobIDs).Delete(&model.JobExecution{}).Error; err != nil {
		return fmt.Errorf("delete job executions: %w", err)
	}
	return pluginKeys(tx.Unscoped(), "handler", keys).Delete(&model.ScheduledJob{}).Error
}

func deletePluginAPIs(tx *gorm.DB, services []string) error {
	var rows []struct {
		ID        uint64
		Procedure string
	}
	if err := tx.Unscoped().Model(&model.API{}).Select("id", "procedure").Find(&rows).Error; err != nil {
		return fmt.Errorf("list API catalog: %w", err)
	}
	var ids []uint64
	for _, row := range rows {
		path, valid := strings.CutPrefix(row.Procedure, "/")
		service, _, hasMethod := strings.Cut(path, "/")
		if valid && hasMethod && slices.Contains(services, service) {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return tx.Unscoped().Delete(&model.API{}, ids).Error
}

// pluginKeys uses case-sensitive equality, including on MySQL installations
// whose default collation would match different declared resource names.
func pluginKeys(db *gorm.DB, column string, keys []string) *gorm.DB {
	col := clause.Column{Name: column}
	if db.Name() == "mysql" {
		return db.Where("CAST(? AS BINARY) IN ?", col, keys)
	}
	return db.Where("? IN ?", col, keys)
}

