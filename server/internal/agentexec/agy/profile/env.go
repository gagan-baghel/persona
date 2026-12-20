package profile

import (
	"os"
	"slices"
	"strings"
)

// processEnv replaces the named environment entries with env and appends them.
func processEnv(base []string, env map[string]string) []string {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	out := withoutEnv(base, names)
	for name, value := range env {
		out = append(out, name+"="+value)
	}
	return out
}

func withoutEnv(environ, clear []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		for _, c := range clear {
			if p, ok := strings.CutSuffix(c, "*"); ok && strings.HasPrefix(key, p) || key == c {
				return true
			}
		}
		return false
	})
}

// openNoBlockInRoot opens a root-relative file without following a symlink or
// waiting on a FIFO; the platform flags are readNoFollow.
func openNoBlockInRoot(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, readNoFollow, 0)
}
