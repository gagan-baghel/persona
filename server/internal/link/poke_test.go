package link

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPokeEventNameIsPerLinkFile(t *testing.T) {
	dir := t.TempDir()
	a := PokeEventName(filepath.Join(dir, "a", "link.json"), PokeCheck)
	b := PokeEventName(filepath.Join(dir, "b", "link.json"), PokeCheck)
	requireThat(t, a != b, "two data directories share %q", a)
	requireThat(t, strings.HasPrefix(a, `Local\PersonaLink.`) && strings.HasSuffix(a, ".recheck"), "name %q", a)
	got := PokeEventName(filepath.Join(dir, "a", "link.json"), PokeRedial)
	requireThat(t, strings.HasSuffix(got, ".reconnect") && strings.TrimSuffix(got, ".reconnect") == strings.TrimSuffix(a, ".recheck"), "redial %q does not pair with check %q", got, a)
	// A relative path and the same file spelled absolutely are one link.json.
	t.Chdir(dir)
	rel := PokeEventName(filepath.Join("a", "link.json"), PokeCheck)
	requireThat(t, rel == a, "relative %q, absolute %q", rel, a)
}
