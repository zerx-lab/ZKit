package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScaffoldDerivedProject(t *testing.T) {
	src := t.TempDir()
	repo := filepath.Join("..", "..")
	for _, pattern := range []string{
		"go.mod", "go.sum", "Taskfile.yml", "taskfiles/backend.yml", "docker-compose.yml",
		".env.example", ".env.production.example", "buf.gen.yaml", "proto/zerx/v1/user.proto",
		"cmd/zkit/*.go", "internal/plugin/installer/*.go", "internal/config/config.go",
		"gen/go/zerx/v1/*.pb.go", "gen/go/zerx/v1/zerxv1connect/user.connect.go",
		"web/src/gen/zerx/v1/user_pb.ts", "web/package.json", "web/index.html", "web/public/theme-init.js",
	} {
		matches, err := filepath.Glob(filepath.Join(repo, pattern))
		if err != nil || len(matches) == 0 {
			t.Fatalf("find template files %s: %v", pattern, err)
		}
		for _, file := range matches {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			rel, err := filepath.Rel(repo, file)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			writeTemplateFile(t, src, rel, string(data))
		}
	}

	for _, tc := range []struct {
		name, childModule, childBrand, childDB, childShort string
		grandModule, grandBrand, grandDB, grandShort       string
	}{
		{"default-overlap", "example.com/app", "", "", "app", "example.com/next/app", "Next App", "nextdb", "app"},
		{"distinct-names", "example.com/relay", "Relay Console", "relay_catalog", "relay", "example.com/portal", "Portal Console", "portal_catalog", "portal"},
		{"same-names", "example.com/office", "office", "office", "office", "example.net/office", "office", "office", "office"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			child, grandchild := t.TempDir(), t.TempDir()
			first := newRootCmd()
			first.SetOut(&bytes.Buffer{})
			first.SetArgs([]string{"new", tc.childModule, child, "--from", src, "--agent", "none", "--brand", tc.childBrand, "--db", tc.childDB})
			if err := first.Execute(); err != nil {
				t.Fatal(err)
			}
			brand, db := tc.childBrand, tc.childDB
			if brand == "" {
				brand = tc.childShort
			}
			if db == "" {
				db = tc.childShort
			}
			assertScaffoldNames(t, src, child, tc.childModule, brand, db, tc.childShort)

			// Run the freshly derived CLI so the second pass consumes the first
			// pass's brand and database defaults, exactly as task new would.
			runScaffoldGo(t, child, "run", "./cmd/zkit", "new", tc.grandModule, grandchild, "--from", child, "--agent", "none", "--brand", tc.grandBrand, "--db", tc.grandDB)
			assertScaffoldNames(t, src, grandchild, tc.grandModule, tc.grandBrand, tc.grandDB, tc.grandShort)
			if tc.name == "default-overlap" {
				runScaffoldGo(t, grandchild, "test", "./internal/config", "./gen/go/zerx/v1/zerxv1connect")

				// The original CLI can also derive from the child via --from.
				other := t.TempDir()
				fromChild := newRootCmd()
				fromChild.SetOut(&bytes.Buffer{})
				fromChild.SetArgs([]string{"new", tc.grandModule, other, "--from", child, "--agent", "none", "--brand", tc.grandBrand, "--db", tc.grandDB})
				if err := fromChild.Execute(); err != nil {
					t.Fatal(err)
				}
				assertScaffoldNames(t, src, other, tc.grandModule, tc.grandBrand, tc.grandDB, tc.grandShort)
			}
		})
	}
}

func assertScaffoldNames(t *testing.T, src, dest, module, brand, db, short string) {
	t.Helper()
	for file, wants := range map[string][]string{
		"go.mod": {"module " + module + "\n"},
		"cmd/zkit/main.go": {`"` + module + `/internal/plugin/installer"`},
		"gen/go/zerx/v1/zerxv1connect/user.connect.go": {`"` + module + `/gen/go/zerx/v1"`, `"/zerx.v1.UserService/`},
		"proto/zerx/v1/user.proto": {`"` + module + `/gen/go/zerx/v1;zerxv1"`, "package zerx.v1;"},
		"buf.gen.yaml": {"out: gen/go", "opt: paths=source_relative"},
		"Taskfile.yml": {"bin/" + short + "{{", "go run ./cmd/zkit new", "MODULE: " + module + "\n"},
		"taskfiles/backend.yml": {"bin/" + short + "-linux-amd64", "go run ./cmd/zkit plugin"},
		"docker-compose.yml": {
			"  app:\n", "${ZKIT_APP_IMAGE:-" + short + ":latest}",
			"PGDATABASE: ${POSTGRES_DB:-" + db + "}", "POSTGRES_DB: ${POSTGRES_DB:-" + db + "}",
			"${ZKIT_PGDATA_VOLUME:-" + short + "_pgdata}", "${ZKIT_UPLOADS_VOLUME:-" + short + "_uploads}",
			"AUTH_DISABLE_PUBLIC_BOOTSTRAP: ${AUTH_DISABLE_PUBLIC_BOOTSTRAP:-true}",
		},
		".env.example": {"\nDB_DRIVER=sqlite\nDB_DSN=file:" + db + ".db?", "\n# DB_DRIVER=postgres\n# DB_DSN=postgresql://localhost:5432/" + db + "?", "SMTP_FROM_NAME=" + brand + "\n"},
		".env.production.example": {"POSTGRES_DB=" + db + "\n", "ZKIT_PGDATA_VOLUME=" + short + "_pgdata"},
		"internal/config/config.go": {`envDefault:"file:` + db + ".db?", `env:"SMTP_FROM_NAME" envDefault:"` + brand + `"`},
		"web/package.json": {`"name": "` + short + `-web"`},
		"web/index.html": {"<title>" + brand + "</title>"},
		"web/public/theme-init.js": {`"` + short + `.theme"`, `"` + short + `.accent"`},
	} {
		data, err := os.ReadFile(filepath.Join(dest, file))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q", file, want)
			}
		}
	}
	for _, file := range []string{"gen/go/zerx/v1/user.pb.go", "web/src/gen/zerx/v1/user_pb.ts"} {
		want, err := os.ReadFile(filepath.Join(src, file))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dest, file))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: descriptor changed or unavailable: %v", file, err)
		}
	}
	assertPathExists(t, dest, "internal/web/dist/.gitkeep", true)
}

func runScaffoldGo(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestScaffoldExcludesSecretEnv(t *testing.T) {
	for _, mode := range []string{"walk", "git"} {
		t.Run(mode, func(t *testing.T) {
			src, dest := t.TempDir(), t.TempDir()
			writeTemplateFile(t, src, "go.mod", "module example.com/zkit\n")
			secretFiles := []string{".env", ".env.production", ".env.production.local", "ops/.env.local"}
			for _, file := range secretFiles {
				writeTemplateFile(t, src, file, "JWT_SECRET=test-only\n")
			}
			examples := []string{".env.example", ".env.production.example"}
			for _, file := range examples {
				writeTemplateFile(t, src, file, "JWT_SECRET=\n")
			}
			if mode == "git" {
				if err := runGit(src, "init", "-q"); err != nil {
					t.Fatal(err)
				}
				if err := runGit(src, "add", "-f", "."); err != nil {
					t.Fatal(err)
				}
			}
			root := newRootCmd()
			root.SetOut(&bytes.Buffer{})
			root.SetArgs([]string{"new", "example.com/generated", dest, "--from", src, "--agent", "none"})
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			for _, file := range secretFiles {
				assertPathExists(t, dest, file, false)
			}
			for _, file := range examples {
				assertFileContents(t, dest, file, "JWT_SECRET=\n")
			}
		})
	}
}
