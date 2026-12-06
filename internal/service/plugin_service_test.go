package service

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/plugin"
)

const pluginTestModule = "github.com/example/app"

type lifecyclePlugin struct {
	name, service string
}

func (p lifecyclePlugin) Name() string       { return p.name }
func (p lifecyclePlugin) Services() []string { return []string{p.service} }
func (p lifecyclePlugin) TableNames() []string {
	return []string{"plg_" + p.name + "_items"}
}
func (p lifecyclePlugin) Migrations() []*gormigrate.Migration {
	return []*gormigrate.Migration{{ID: "plg_" + p.name + "_0001_items"}}
}
func (p lifecyclePlugin) JobHandlers() map[string]plugin.JobHandler {
	return map[string]plugin.JobHandler{p.name + "_run": {}}
}
func (p lifecyclePlugin) SeedMenus() []plugin.MenuNode {
	name := "plg_" + p.name
	return []plugin.MenuNode{{Name: name, Children: []plugin.MenuNode{{Name: name + "_items", Path: "/p/" + p.name}}}}
}
func (lifecyclePlugin) PublicPages() []plugin.PublicPage           { return nil }
func (lifecyclePlugin) PublicProcedures() []string                 { return nil }
func (lifecyclePlugin) SelfServeProcedures() []string              { return nil }
func (lifecyclePlugin) RegisterHandlers(plugin.RegFunc, plugin.Deps) {}

func TestPluginServiceRuntimeSwitchWithoutSource(t *testing.T) {
	p := lifecyclePlugin{"lab_ops", "zerx.v1.LabOpsService"}
	s, db := newPluginTestService(t, t.TempDir(), false, p)
	if info := pluginTestInfo(t, s, p.name); !info.GetEnabled() || info.GetPendingRemoval() {
		t.Fatalf("compiled plugin without sources should start enabled and toggleable: %v", info)
	}
	for _, enabled := range []bool{false, true} {
		resp, err := s.SetPluginEnabled(t.Context(), connect.NewRequest(&zerxv1.SetPluginEnabledRequest{Name: p.name, Enabled: enabled}))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Msg.GetEnabled() != enabled || resp.Msg.GetPendingRemoval() {
			t.Fatalf("enable=%v returned %v", enabled, resp.Msg)
		}
		assertPluginCount(t, db.Model(&model.PluginState{}).Where("name = ? AND enabled = ?", p.name, enabled), 1)
	}
}

func TestPluginServiceUninstallPurgesOnlyDeclaredResources(t *testing.T) {
	target := lifecyclePlugin{"lab_ops", "zerx.v1.LabOpsService"}
	prefixPeer := lifecyclePlugin{"lab_ops_tools", "zerx.v1.LabOpsServiceToolsService"}
	underscorePeer := lifecyclePlugin{"labxops", "zerx.v1.LabxopsService"}
	sourceOnly := lifecyclePlugin{"source_only", "zerx.v1.SourceOnlyService"}
	root := pluginTestRepo(t, target, prefixPeer, underscorePeer, sourceOnly)
	s, db := newPluginTestService(t, root, true, target, prefixPeer, underscorePeer)
	newEnforcer(t, db)
	persistence := make([]pluginTestData, 0, 4)
	for _, p := range []lifecyclePlugin{target, prefixPeer, underscorePeer, sourceOnly} {
		persistence = append(persistence, seedPluginTestData(t, db, p))
	}

	replica := newEnforcer(t, db)
	assertGrant := func(procedure string, want bool) {
		t.Helper()
		allowed, err := replica.Enforce(t.Context(), []string{"editor"}, procedure)
		if err != nil || allowed != want {
			t.Fatalf("authorize %q: allowed=%v err=%v, want %v", procedure, allowed, err, want)
		}
	}
	assertGrant(persistence[0].oldProcedure, true)
	assertGrant(persistence[1].api.Procedure, true)

	for _, name := range []string{sourceOnly.name, "unknown"} {
		if _, err := uninstallTestPlugin(s, t.Context(), name, true); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("uninstall unregistered plugin %q returned %v", name, err)
		}
	}
	if _, err := os.Stat(pluginTestSource(root, sourceOnly.name)); err != nil {
		t.Fatalf("source-only plugin changed: %v", err)
	}
	assertPluginTestData(t, db, persistence[3], 1)

	resp, err := uninstallTestPlugin(s, t.Context(), target.name, true)
	if err != nil || !resp.Msg.GetPendingRestart() {
		t.Fatalf("uninstall: %v %v", resp, err)
	}
	if _, err := os.Stat(pluginTestSource(root, target.name)); !os.IsNotExist(err) {
		t.Fatalf("removed plugin source: %v", err)
	}
	assertPluginTestData(t, db, persistence[0], 0)
	assertGrant(persistence[0].oldProcedure, false)
	assertGrant(persistence[1].api.Procedure, true)
	for _, keep := range persistence[1:] {
		assertPluginTestData(t, db, keep, 1)
		if _, err := os.Stat(pluginTestSource(root, keep.plugin.name)); err != nil {
			t.Fatalf("source for %q changed: %v", keep.plugin.name, err)
		}
	}
	if !pluginTestInfo(t, s, target.name).GetPendingRemoval() {
		t.Fatal("completed uninstall is missing pending_removal")
	}
	if pluginTestInfo(t, s, prefixPeer.name).GetPendingRemoval() {
		t.Fatal("uninstall marked a different plugin pending removal")
	}
	if _, err := s.SetPluginEnabled(t.Context(), connect.NewRequest(&zerxv1.SetPluginEnabledRequest{Name: target.name})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("toggle a pending plugin returned %v", err)
	}
}

func TestPluginServiceUninstallCanRetrySourceAndDataFailures(t *testing.T) {
	p := lifecyclePlugin{"lab_ops", "zerx.v1.LabOpsService"}
	root := pluginTestRepo(t, p)
	s, db := newPluginTestService(t, root, true, p)
	newEnforcer(t, db)
	rows := seedPluginTestData(t, db, p)

	// A file at the component parent makes the subsequent directory deletion fail.
	obstruction := filepath.Join(root, "web", "src", "plugin-components")
	writePluginTestFile(t, obstruction, "keep")
	assertFailure := func() {
		t.Helper()
		if _, err := uninstallTestPlugin(s, t.Context(), p.name, true); connect.CodeOf(err) != connect.CodeInternal {
			t.Fatalf("uninstall failure returned %v", err)
		}
		if pluginTestInfo(t, s, p.name).GetPendingRemoval() {
			t.Fatal("incomplete uninstall is marked pending removal and cannot be retried from the UI")
		}
		assertPluginTestData(t, db, rows, 1)
	}
	assertFailure()
	if err := os.Remove(obstruction); err != nil {
		t.Fatal(err)
	}

	// Fail late in purge to check that catalog, policies and the migration ledger
	// remain together and that the same request still works after source deletion.
	execPluginTestSQL(t, db, `CREATE TRIGGER fail_plugin_purge BEFORE DELETE ON migrations
		WHEN OLD.id = 'plg_lab_ops_0001_items' BEGIN SELECT RAISE(ABORT, 'migration delete failed'); END`)
	assertFailure()
	execPluginTestSQL(t, db, "DROP TRIGGER fail_plugin_purge")
	if _, err := uninstallTestPlugin(s, t.Context(), p.name, true); err != nil {
		t.Fatalf("retry after repairing purge: %v", err)
	}
	assertPluginTestData(t, db, rows, 0)
	if !pluginTestInfo(t, s, p.name).GetPendingRemoval() {
		t.Fatal("retry succeeded without marking pending_removal")
	}
}

func TestPluginServiceUninstallKeepsDataWithoutPurge(t *testing.T) {
	p := lifecyclePlugin{"lab_ops", "zerx.v1.LabOpsService"}
	root := pluginTestRepo(t, p)
	s, db := newPluginTestService(t, root, true, p)
	newEnforcer(t, db)
	rows := seedPluginTestData(t, db, p)
	if _, err := uninstallTestPlugin(s, t.Context(), p.name, false); err != nil {
		t.Fatal(err)
	}
	assertPluginTestData(t, db, rows, 1)
	if !pluginTestInfo(t, s, p.name).GetPendingRemoval() {
		t.Fatal("source-only uninstall should mark pending_removal")
	}
}

func newPluginTestService(t *testing.T, root string, upload bool, registered ...plugin.Plugin) (*PluginService, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	state, err := plugin.NewState(db)
	if err != nil {
		t.Fatal(err)
	}
	s := NewPluginService(state, db, slog.Default(), upload, root, pluginTestModule, false)
	s.plugins = registered
	return s, db
}

func pluginTestInfo(t *testing.T, s *PluginService, name string) *zerxv1.PluginInfo {
	t.Helper()
	resp, err := s.ListPlugins(t.Context(), connect.NewRequest(&zerxv1.ListPluginsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range resp.Msg.GetPlugins() {
		if info.GetName() == name {
			return info
		}
	}
	t.Fatalf("compiled plugin %q missing from list", name)
	return nil
}

func uninstallTestPlugin(s *PluginService, ctx context.Context, name string, purge bool) (*connect.Response[zerxv1.UninstallPluginResponse], error) {
	return s.UninstallPlugin(ctx, connect.NewRequest(&zerxv1.UninstallPluginRequest{Name: name, PurgeData: purge}))
}

func pluginTestRepo(t *testing.T, plugins ...lifecyclePlugin) string {
	t.Helper()
	root := t.TempDir()
	var imports, register strings.Builder
	fmt.Fprintf(&imports, "\t%q\n", pluginTestModule+"/internal/plugin")
	for _, p := range plugins {
		fmt.Fprintf(&imports, "\t%q\n", pluginTestModule+"/internal/plugin/impl/"+p.name)
		fmt.Fprintf(&register, "\tplugin.Register(%s.New())\n", p.name)
		writePluginTestFile(t, pluginTestSource(root, p.name), "package "+p.name+"\n")
	}
	all := "package plugins\n\nimport (\n" + imports.String() + "\t// plugin-import-anchor\n)\n\n" +
		"var _ = plugin.All\n\nfunc Register() {\n" + register.String() + "\t// plugin-register-anchor\n}\n"
	writePluginTestFile(t, filepath.Join(root, "internal", "plugins", "all.go"), all)
	return root
}

func pluginTestSource(root, name string) string {
	return filepath.Join(root, "internal", "plugin", "impl", name, "plugin.go")
}

func writePluginTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type pluginTestData struct {
	plugin       lifecyclePlugin
	group, menu  model.Menu
	button       model.MenuButton
	job          model.ScheduledJob
	api          model.API
	oldProcedure string
}

func seedPluginTestData(t *testing.T, db *gorm.DB, p lifecyclePlugin) pluginTestData {
	t.Helper()
	data := pluginTestData{plugin: p, oldProcedure: "/" + p.service + "/OldMethod"}
	menus := p.SeedMenus()
	data.group.Name = menus[0].Name
	createPluginTestRow(t, db, &data.group)
	data.menu = model.Menu{Name: menus[0].Children[0].Name, ParentID: data.group.ID}
	createPluginTestRow(t, db, &data.menu)
	data.button = model.MenuButton{MenuID: data.menu.ID, Code: "item:create"}
	createPluginTestRow(t, db, &data.button)
	createPluginTestRow(t, db, &model.RoleMenu{MenuID: data.menu.ID, RoleCode: "editor"})
	createPluginTestRow(t, db, &model.RoleButton{ButtonID: data.button.ID, RoleCode: "editor"})
	data.job = model.ScheduledJob{Name: p.name, Handler: p.name + "_run", CronExpr: "*/10 * * * *"}
	createPluginTestRow(t, db, &data.job)
	createPluginTestRow(t, db, &model.JobExecution{JobID: data.job.ID, Status: "ok"})
	data.api = model.API{Procedure: "/" + p.service + "/List", Service: p.service}
	createPluginTestRow(t, db, &data.api)
	for _, procedure := range []string{data.api.Procedure, data.oldProcedure} {
		execPluginTestSQL(t, db, "INSERT INTO casbin_rule (ptype, v0, v1) VALUES (?, ?, ?)", "p", "editor", procedure)
	}
	createPluginTestRow(t, db, &model.PluginState{Name: p.name, Enabled: true})
	execPluginTestSQL(t, db, "INSERT INTO migrations (id) VALUES (?)", p.Migrations()[0].ID)
	execPluginTestSQL(t, db, "CREATE TABLE "+p.TableNames()[0]+" (id INTEGER PRIMARY KEY)")

	for _, row := range []any{&data.menu, &data.button, &data.job, &data.api} {
		if err := db.Delete(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return data
}

func assertPluginTestData(t *testing.T, db *gorm.DB, data pluginTestData, want int64) {
	t.Helper()
	p := data.plugin
	if got := db.Migrator().HasTable(p.TableNames()[0]); got != (want == 1) {
		t.Errorf("plugin table %q presence = %v, want %v", p.TableNames()[0], got, want == 1)
	}
	assertPluginCount(t, db.Unscoped().Model(&model.Menu{}).Where("id = ?", data.group.ID), want)
	assertPluginCount(t, db.Unscoped().Model(&model.Menu{}).Where("id = ?", data.menu.ID), want)
	assertPluginCount(t, db.Unscoped().Model(&model.MenuButton{}).Where("id = ?", data.button.ID), want)
	assertPluginCount(t, db.Model(&model.RoleMenu{}).Where("menu_id = ?", data.menu.ID), want)
	assertPluginCount(t, db.Model(&model.RoleButton{}).Where("button_id = ?", data.button.ID), want)
	assertPluginCount(t, db.Unscoped().Model(&model.ScheduledJob{}).Where("id = ?", data.job.ID), want)
	assertPluginCount(t, db.Model(&model.JobExecution{}).Where("job_id = ?", data.job.ID), want)
	assertPluginCount(t, db.Unscoped().Model(&model.API{}).Where("id = ?", data.api.ID), want)
	assertPluginCount(t, db.Table("casbin_rule").Where("ptype = ? AND v1 = ?", "p", data.api.Procedure), want)
	assertPluginCount(t, db.Table("casbin_rule").Where("ptype = ? AND v1 = ?", "p", data.oldProcedure), want)
	assertPluginCount(t, db.Table("migrations").Where("id = ?", p.Migrations()[0].ID), want)
	assertPluginCount(t, db.Model(&model.PluginState{}).Where("name = ?", p.name), want)
}

func assertPluginCount(t *testing.T, q *gorm.DB, want int64) {
	t.Helper()
	var got int64
	if err := q.Count(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s matching rows = %d, want %d", q.Statement.Table, got, want)
	}
}

func createPluginTestRow(t *testing.T, db *gorm.DB, row any) {
	t.Helper()
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
}

func execPluginTestSQL(t *testing.T, db *gorm.DB, query string, args ...any) {
	t.Helper()
	if err := db.Exec(query, args...).Error; err != nil {
		t.Fatal(err)
	}
}
