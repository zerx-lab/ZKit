package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootBareShowsCommandList(t *testing.T) {
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{})
	if err := root.Execute(); err != nil {
		t.Fatalf("bare invocation returned error: %v", err)
	}
	got := out.String()
	for _, want := range []string{"Available Commands", "new", "plugin"} {
		if !strings.Contains(got, want) {
			t.Errorf("help output missing %q; got:\n%s", want, got)
		}
	}
}

func TestUnknownCommandErrors(t *testing.T) {
	root := newRootCmd()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"frobnicate"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for unknown command")
	}
	if !strings.Contains(err.Error(), "unknown command") {
		t.Errorf("expected unknown command error, got: %v", err)
	}
}

func TestNewRequiresModuleArg(t *testing.T) {
	root := newRootCmd()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"new"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected error when 'new' has no module arg")
	}
}

func TestPluginListsSubcommands(t *testing.T) {
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"plugin"})
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin invocation returned error: %v", err)
	}
	got := out.String()
	for _, want := range []string{"new", "pack"} {
		if !strings.Contains(got, want) {
			t.Errorf("plugin help missing %q; got:\n%s", want, got)
		}
	}
}

func TestNewAgentFlagRejectsUnknownTarget(t *testing.T) {
	root := newRootCmd()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"new", "example.com/acme", "--agent", "cursor"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for unknown agent target")
	}
	for _, want := range []string{"invalid argument", agentTargetValues} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("agent error missing %q; got: %v", want, err)
		}
	}
}

func TestFilterAgentAssets(t *testing.T) {
	files := []string{
		"README.md",
		"AGENTS.md",
		filepath.FromSlash(".agents/skills/zerx/SKILL.md"),
		filepath.FromSlash(".omp/config.yml"),
		filepath.FromSlash(".pi/settings.json"),
		filepath.FromSlash(".claude/settings.json"),
		filepath.FromSlash(".opencode/plugins/arch-guard.ts"),
		filepath.FromSlash("tools/arch-guard/match.mjs"),
		filepath.FromSlash("tools/release/main.go"),
	}
	tests := []struct {
		target agentTarget
		want   []string
	}{
		{agentAll, files},
		{agentOMP, filesAt(files, 0, 1, 2, 3, 8)},
		{agentPi, filesAt(files, 0, 1, 2, 4, 7, 8)},
		{agentClaude, filesAt(files, 0, 1, 2, 5, 7, 8)},
		{agentOpenCode, filesAt(files, 0, 1, 2, 6, 7, 8)},
		{agentCodex, filesAt(files, 0, 1, 2, 8)},
		{agentNone, filesAt(files, 0, 8)},
	}
	for _, tt := range tests {
		t.Run(string(tt.target), func(t *testing.T) {
			got := filterAgentAssets(append([]string(nil), files...), tt.target)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Fatalf("filtered paths:\n%v\nwant:\n%v", got, tt.want)
			}
		})
	}
}

func TestRunNewAppliesAgentFilter(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module example.com/template\n\ngo 1.26\n")
	for _, rel := range []string{
		"README.md",
		"AGENTS.md",
		".agents/skills/zerx/SKILL.md",
		".omp/config.yml",
		".pi/settings.json",
		".claude/settings.json",
		".opencode/plugins/arch-guard.ts",
		"tools/arch-guard/match.mjs",
	} {
		writeTemplateFile(t, src, rel, rel)
	}

	dest := filepath.Join(t.TempDir(), "generated")
	if err := runNew("example.com/generated", dest, "", "", src, agentPi, io.Discard); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	for _, rel := range []string{
		"README.md",
		"AGENTS.md",
		".agents/skills/zerx/SKILL.md",
		".pi/settings.json",
		"tools/arch-guard/match.mjs",
	} {
		assertPathExists(t, dest, rel, true)
	}
	for _, rel := range []string{
		".omp/config.yml",
		".claude/settings.json",
		".opencode/plugins/arch-guard.ts",
	} {
		assertPathExists(t, dest, rel, false)
	}
}

func TestFilterDestOmitsProjectMemory(t *testing.T) {
	srcRoot := filepath.Join(t.TempDir(), "src")
	destAbs := filepath.Join(t.TempDir(), "dest")
	var files []string
	for _, rel := range []string{
		"AGENTS.md",
		".agents/memory/MEMORY.md",
		".agents/memory/foo.md",
		".agents/memoryx/a.md",
		".agents/skills/zerx-memory/SKILL.md",
	} {
		files = append(files, filepath.FromSlash(rel))
	}
	got := filterDest(srcRoot, destAbs, files)
	want := []string{
		"AGENTS.md",
		filepath.FromSlash(".agents/memoryx/a.md"),
		filepath.FromSlash(".agents/skills/zerx-memory/SKILL.md"),
	}
	if len(got) != len(want) {
		t.Fatalf("filterDest = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filterDest = %v, want %v", got, want)
		}
	}
}

func TestRunNewOmitsProjectMemory(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module example.com/template\n\ngo 1.26\n")
	for _, rel := range []string{
		"AGENTS.md",
		".agents/memory/AREAS.md",
		".agents/memory/MEMORY.md",
		".agents/memory/MEMORY.billing.md",
		".agents/memory/foo.md",
		".agents/skills/zerx-memory/SKILL.md",
	} {
		writeTemplateFile(t, src, rel, "template "+rel)
	}
	writeTemplateFile(t, src, ".agents/skills/zerx-memory/assets/AREAS.md", "empty areas")
	writeTemplateFile(t, src, ".agents/skills/zerx-memory/assets/MEMORY.md", "empty index")

	for _, tt := range []struct {
		target agentTarget
		seeded bool
	}{{agentAll, true}, {agentCodex, true}, {agentNone, false}} {
		t.Run(string(tt.target), func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "generated")
			if err := runNew("example.com/generated", dest, "", "", src, tt.target, io.Discard); err != nil {
				t.Fatalf("runNew: %v", err)
			}
			assertPathExists(t, dest, ".agents/memory/foo.md", false)
			assertPathExists(t, dest, ".agents/memory/MEMORY.billing.md", false)
			if !tt.seeded {
				assertPathExists(t, dest, ".agents/memory", false)
				return
			}
			for rel, want := range map[string]string{
				".agents/memory/AREAS.md":  "empty areas",
				".agents/memory/MEMORY.md": "empty index",
			} {
				got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
				if err != nil || string(got) != want {
					t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
				}
			}
		})
	}
}

func TestRunNewRejectsUnavailableAgentAssets(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module example.com/template\n\ngo 1.26\n")
	writeTemplateFile(t, src, "AGENTS.md", "shared")
	writeTemplateFile(t, src, ".omp/config.yml", "omp")

	dest := filepath.Join(t.TempDir(), "generated")
	err := runNew("example.com/generated", dest, "", "", src, agentPi, io.Discard)
	if err == nil {
		t.Fatal("expected unavailable pi assets to fail")
	}
	for _, want := range []string{"required pi agent assets", ".pi", "tools/arch-guard"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("unavailable-agent error missing %q; got: %v", want, err)
		}
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Errorf("failed scaffold should not create destination, got: %v", statErr)
	}
}

func TestRunNewOmitsTemplatePlugins(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module example.com/template\n")
	writeTemplateFile(t, src, "internal/plugins/all.go", `package plugins
import (
	"example.com/template/internal/plugin"
	"example.com/template/internal/plugin/impl/shop"
	// plugin-import-anchor
)
var _ = plugin.All
func Register() {
	plugin.Register(shop.New())
	// plugin-register-anchor
}
`)
	assets := []string{
		"internal/plugin/impl/shop/plugin.go", "web/src/plugin-components/shop/Landing.tsx",
		"gen/go/zerx/v1/shop.pb.go", "gen/go/zerx/v1/zerxv1connect/shop.connect.go",
		"web/src/gen/zerx/v1/shop_pb.ts", "web/src/gen/zerx/v1/shop-ShopProductService_connectquery.ts",
	}
	for _, file := range assets {
		writeTemplateFile(t, src, file, "")
	}
	writeTemplateFile(t, src, "proto/zerx/v1/shop.proto", "service ShopProductService {}\n")
	dest := t.TempDir()
	if err := runNew("example.com/generated", dest, "", "", src, agentNone, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, file := range append(assets, "proto/zerx/v1/shop.proto") {
		assertPathExists(t, dest, file, false)
	}
	registry, err := os.ReadFile(filepath.Join(dest, "internal/plugins/all.go"))
	if err != nil || bytes.Contains(registry, []byte("shop")) {
		t.Fatalf("unexpected registry: %s (%v)", registry, err)
	}
}

func TestRunNewKeepsModulePathsConsistent(t *testing.T) {
	const templateModule = "github.com/acme/zkit"
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module "+templateModule+"\n")
	const protoDir = "proto/zerx/v1/"
	protoFiles := []string{protoDir + "common.proto", protoDir + "user.proto"}
	for _, file := range protoFiles {
		writeTemplateFile(t, src, file, "syntax = \"proto3\";\npackage zerx.v1;\noption go_package = \""+templateModule+"/gen/go/zerx/v1;zerxv1\";\n")
	}
	writeTemplateFile(t, src, "Taskfile.yml", "MODULE: "+templateModule+"\nBIN: bin/zkit\ncommand: go run ./cmd/zkit\n")
	writeTemplateFile(t, src, "taskfiles/backend.yml", "MODULE: "+templateModule+"\nBIN: bin/zkit\n")
	const bufConfig = "version: v2\nplugins:\n  - local: protoc-gen-go\n    out: gen/go\n    opt:\n      - Mzerx/v1/common.proto="
	writeTemplateFile(t, src, "buf.gen.yaml", bufConfig+templateModule+"/gen/go/zerx/v1\n")
	writeTemplateFile(t, src, "gen/go/zerx/v1/zerxv1connect/user.connect.go", "package zerxv1connect\nimport \""+templateModule+"/gen/go/zerx/v1\"\n")

	for _, tc := range []struct{ module, short string }{
		{"github.com/acme/zkit-admin", "zkitadmin"},
		{"github.com/acme/zkitadmin-console", "zkitadminconsole"},
	} {
		dest := t.TempDir()
		if err := runNew(tc.module, dest, "", "", src, agentNone, io.Discard); err != nil {
			t.Fatalf("scaffold %s: %v", tc.module, err)
		}
		wants := map[string]string{
			"go.mod":                                     "module " + tc.module + "\n",
			"Taskfile.yml":                               "MODULE: " + tc.module + "\nBIN: bin/" + tc.short + "\ncommand: go run ./cmd/zkit\n",
			"taskfiles/backend.yml":                      "MODULE: " + tc.module + "\nBIN: bin/" + tc.short + "\n",
			"buf.gen.yaml":                               bufConfig + tc.module + "/gen/go/zerx/v1\n",
			"gen/go/zerx/v1/zerxv1connect/user.connect.go": "package zerxv1connect\nimport \"" + tc.module + "/gen/go/zerx/v1\"\n",
		}
		for _, file := range protoFiles {
			wants[file] = "syntax = \"proto3\";\npackage zerx.v1;\noption go_package = \"" + tc.module + "/gen/go/zerx/v1;zerxv1\";\n"
		}
		for file, want := range wants {
			assertFileContents(t, dest, file, want)
		}
		src = dest
	}
}

func TestRunNewRenamesScopedStorageKeys(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module github.com/acme/zkit\n")
	files := map[string]string{
		"web/public/theme-init.js": `const modeKey = "zerx.theme", accentKey = "zerx.accent";`,
		"web/src/lib/use-sidebar-groups.ts": `const STORAGE_KEY = "zerx.sidebar.closed";`,
		"web/src/routes/_authed/route.tsx": `const COLLAPSED_KEY = "zerx.sidebar.collapsed";`,
		"web/src/lib/unrelated.ts": `const other = "zerx.accent.other", namespace = "zerx.v1";`,
	}
	for file, data := range files {
		writeTemplateFile(t, src, file, data)
	}

	for _, tc := range []struct{ module, prefix string }{
		{"github.com/acme/zkit-admin", "zkitadmin"},
		{"github.com/acme/console", "console"},
	} {
		dest := t.TempDir()
		if err := runNew(tc.module, dest, "", "", src, agentNone, io.Discard); err != nil {
			t.Fatalf("scaffold %s: %v", tc.module, err)
		}
		assertFileContents(t, dest, "web/public/theme-init.js", `const modeKey = "`+tc.prefix+`.theme", accentKey = "`+tc.prefix+`.accent";`)
		assertFileContents(t, dest, "web/src/lib/use-sidebar-groups.ts", `const STORAGE_KEY = "`+tc.prefix+`.sidebar.closed";`)
		assertFileContents(t, dest, "web/src/routes/_authed/route.tsx", `const COLLAPSED_KEY = "`+tc.prefix+`.sidebar.collapsed";`)
		assertFileContents(t, dest, "web/src/lib/unrelated.ts", files["web/src/lib/unrelated.ts"])
		src = dest
	}
}

func TestNewPrintsDevelopmentSteps(t *testing.T) {
	src := t.TempDir()
	writeTemplateFile(t, src, "go.mod", "module github.com/acme/zkit\n")
	dest := t.TempDir()
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"new", "github.com/acme/admin", dest, "--from", src, "--agent", "none"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	_, next, ok := strings.Cut(out.String(), "Next steps:\n")
	if !ok {
		t.Fatalf("missing first-run instructions: %q", out.String())
	}
	var commands []string
	for _, line := range strings.Split(strings.TrimSpace(next), "\n") {
		command, _, _ := strings.Cut(line, " #")
		commands = append(commands, strings.TrimSpace(command))
	}
	want := "cd " + dest + "\ntask sync\ntask dev:backend\ntask dev:web"
	if got := strings.Join(commands, "\n"); got != want {
		t.Errorf("first-run commands:\n%s\nwant:\n%s", got, want)
	}
}

func assertFileContents(t *testing.T, root, rel, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if got := string(data); got != want {
		t.Errorf("%s = %q, want %q", rel, got, want)
	}
}

func filesAt(files []string, indexes ...int) []string {
	selected := make([]string, 0, len(indexes))
	for _, index := range indexes {
		selected = append(selected, files[index])
	}
	return selected
}

func writeTemplateFile(t *testing.T, root, rel, content string) {
	t.Helper()
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatalf("create parent for %s: %v", rel, err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func assertPathExists(t *testing.T, root, rel string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if want && err != nil {
		t.Errorf("expected %s to exist: %v", rel, err)
	}
	if !want && !os.IsNotExist(err) {
		t.Errorf("expected %s to be absent, got: %v", rel, err)
	}
}
