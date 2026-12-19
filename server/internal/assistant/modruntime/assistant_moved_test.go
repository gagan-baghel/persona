package modruntime_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/modruntime"
)

// The manager's log names the loaded modules, or none (scripts/ci/core-only-smoke.py reads the line of a core-only build).
func TestLoadedModulesNamesThemOrNone(t *testing.T) {
	if got := modruntime.LoadedNames(kernel.New(nil, nil, nil)); got != "none" {
		t.Fatalf("no modules: %q, want none", got)
	}
	if got := modruntime.LoadedNames(nil); got != "none" {
		t.Fatalf("nil kernel: %q, want none", got)
	}
	var want []string
	for _, m := range kernel.Builtin() {
		want = append(want, m.Info().ID)
	}
	k := kernel.New(kernel.Builtin(), nil, nil)
	if len(k.Modules()) != len(want) {
		t.Skip("a built-in module does not load here; the kernel's tests say why")
	}
	if got := modruntime.LoadedNames(k); len(want) > 0 && got != strings.Join(want, ", ") {
		t.Fatalf("loaded %q, want %q", got, strings.Join(want, ", "))
	}
}
