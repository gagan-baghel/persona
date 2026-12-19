package knowledge

import (
	"context"
	"path/filepath"
	"strings"
)

func (c *Component) ReadOnly(ctx context.Context) bool {
	set := c.Settings(ctx)
	return set != nil && !set.Off && set.ReadOnly
}

func (c *Component) Writable(ctx context.Context) bool {
	set := c.Settings(ctx)
	return set != nil && !set.Off && !set.ReadOnly
}

// kbReadDirs preserves the configured, read-only Markdown search roots in both modes.
func kbReadDirs(dirs []string) []string {
	var out []string
	for _, dir := range dirs {
		if dir = ExpandHome(strings.TrimSpace(dir)); filepath.IsAbs(dir) {
			out = append(out, dir)
		}
	}
	return out
}
