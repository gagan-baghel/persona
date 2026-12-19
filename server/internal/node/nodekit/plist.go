package nodekit

import (
	"context"
	"os/exec"
	"strings"
)

// PlistString extracts one raw string key from a macOS plist via plutil. It returns "" when plutil is absent (a
// non-Mac) or the key/file cannot be read; callers treat that as unknown.
func PlistString(ctx context.Context, plist, key string) string {
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", plist).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
