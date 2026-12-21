package larkcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A profile change between selecting the cache key and spawning the CLI must
// never let one account fill another account's cache.
func TestCacheAndCommandUseSameProfile(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(context.Context, *Runner) error
	}{
		{"auth", func(ctx context.Context, r *Runner) error { _, err := r.AuthStatus(ctx); return err }},
		{"fresh", func(ctx context.Context, r *Runner) error { _, err := r.FreshAuthStatus(ctx); return err }},
		{"chat", func(ctx context.Context, r *Runner) error {
			_, err := r.GetChatAs(ctx, "user", "oc_example")
			return err
		}},
		{"members", func(ctx context.Context, r *Runner) error {
			_, err := r.ListChatMembersAs(ctx, "bot", "oc_example")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "args")
			t.Setenv("PROFILE_LOG", log)
			bin := writeHardeningScript(t, `printf '%s\n' "$*" > "$PROFILE_LOG"
printf '{"ok":true,"data":{"users":[],"bots":[]}}'`)
			calls := 0
			r := New(Config{Bin: bin, ResolveProfile: func(context.Context) (string, error) {
				calls++
				if calls == 1 {
					return "first", nil
				}
				return "second", nil
			}})
			if err := tc.read(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(log)
			if err != nil || !strings.HasPrefix(string(raw), "--profile first ") {
				t.Fatalf("profile used on cache miss = %q, %v", raw, err)
			}
		})
	}
}
