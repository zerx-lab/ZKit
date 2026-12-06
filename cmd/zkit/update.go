package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

func newUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "update",
		Short:        "Upgrade the installed CLI to the latest release using Go",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         runUpdate,
	}
}

func runUpdate(cmd *cobra.Command, _ []string) error {
	const modulePath = "github.com/zerx-lab/zkit"
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	lookup := exec.CommandContext(cmd.Context(), "go", "list", "-m", "-f", "{{.Version}}", modulePath+"@latest")
	lookup.Dir = dir
	lookup.Env = append(os.Environ(), "GOPROXY=direct")
	lookup.Stderr = cmd.ErrOrStderr()
	out, err := lookup.Output()
	if err != nil {
		return fmt.Errorf("checking latest zkit release: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if !semver.IsValid(version) || semver.Prerelease(version) != "" {
		return fmt.Errorf("expected a release version, got %q", version)
	}
	if semver.Compare(selfVersion(), version) >= 0 {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Already up to date (latest release %s)\n", version)
		return err
	}
	stage, err := os.MkdirTemp(dir, ".zkit-update-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	install := exec.CommandContext(cmd.Context(), "go", "install", modulePath+"/cmd/zkit@"+version)
	install.Dir = stage
	install.Env = append(os.Environ(), "GOPROXY=direct", "GOBIN="+stage, "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	install.Stderr = cmd.ErrOrStderr()
	if err := install.Run(); err != nil {
		return fmt.Errorf("installing zkit %s: %w", version, err)
	}
	name := "zkit"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.Rename(filepath.Join(stage, name), exe); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated zkit to %s\n", version)
	return err
}
