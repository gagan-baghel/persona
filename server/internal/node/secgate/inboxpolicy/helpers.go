package inboxpolicy

import (
	"path/filepath"
	"slices"
	"strings"
)

func cloneStrings(in []string) []string { return slices.Clone(in) }

func cleanPath(p string) string { return filepath.Clean(p) }

func isAbs(p string) bool { return filepath.IsAbs(p) }

func lowerTrimSlash(p string) string {
	return strings.ToLower(strings.TrimSpace(filepath.ToSlash(p)))
}
