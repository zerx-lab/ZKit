package main

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Each plugin owns one proto and its generated clients, plus its Go and web directories.
func templatePlugins(files []string) map[string]bool {
	names := make(map[string]bool)
	for _, file := range files {
		rel, ok := strings.CutPrefix(filepath.ToSlash(file), "internal/plugin/impl/")
		if name, _, nested := strings.Cut(rel, "/"); ok && nested {
			names[name] = true
		}
	}
	return names
}

var protoService = regexp.MustCompile(`(?m)^\s*service\s+(\w+)\s*\{`)

func pluginAsset(rel string, names map[string]bool) bool {
	for _, root := range []string{"internal/plugin/impl/", "web/src/plugin-components/"} {
		if sub, ok := strings.CutPrefix(rel, root); ok {
			name, _, _ := strings.Cut(sub, "/")
			return names[name]
		}
	}
	dir, file := path.Split(rel)
	switch dir {
	case "proto/zerx/v1/":
		return names[strings.TrimSuffix(file, ".proto")]
	case "gen/go/zerx/v1/":
		return names[strings.TrimSuffix(file, ".pb.go")]
	case "gen/go/zerx/v1/zerxv1connect/":
		return names[strings.TrimSuffix(file, ".connect.go")]
	case "web/src/gen/zerx/v1/":
		if name, _, ok := strings.Cut(file, "-"); ok {
			return names[name]
		}
		return names[strings.TrimSuffix(file, "_pb.ts")]
	}
	return false
}
