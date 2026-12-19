package memoryread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var (
	day     = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	created = day.Add(-time.Hour)
	errCode = errors.New("coded by the host")
)

// readerKey marks the ctx a test calls ExtensionMemory with. The root reads the reading extension's grant from ctx
// (extensionHides), so every Host call must get the caller's ctx.
type readerKey struct{}

// fakeHost answers the Host from a list of files per space, encoded and decoded as the node's answer is, and records
// every call whole.
type fakeHost struct {
	spaces  []string
	hidden  map[string]bool
	files   map[string][]map[string]any // the node's list for a space
	fail    map[string]error            // a space whose list fails
	readers []any                       // each MemorySpaces, ExtensionHides and Memory call's ctx value under readerKey
	hides   []string                    // each ExtensionHides call's space
	ops     []map[string]any            // each Memory call's op, as it was asked
	coded   []error                     // each CallError call's error
	logs    []string
}

func (h *fakeHost) MemorySpaces(ctx context.Context) []string {
	h.readers = append(h.readers, ctx.Value(readerKey{}))
	return h.spaces
}

func (h *fakeHost) ExtensionHides(ctx context.Context, space string) bool {
	h.readers = append(h.readers, ctx.Value(readerKey{}))
	h.hides = append(h.hides, space)
	return h.hidden[space]
}

func (h *fakeHost) Memory(ctx context.Context, op map[string]any, out any) error {
	h.readers = append(h.readers, ctx.Value(readerKey{}))
	h.ops = append(h.ops, maps.Clone(op))
	space, _ := op["space"].(string)
	if err := h.fail[space]; err != nil {
		return err
	}
	b, err := json.Marshal(map[string]any{"files": h.files[space]})
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (h *fakeHost) CallError(err error) error {
	h.coded = append(h.coded, err)
	return fmt.Errorf("%w: %w", errCode, err)
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func file(name, content string) map[string]any {
	return map[string]any{"name": name, "content": content, "updated_at": day}
}

// readMemory is ExtensionMemory on h, called with a ctx that carries the test's name under readerKey. It fails t
// unless each Host call that takes a ctx got that one: MemorySpaces once, then every ExtensionHides and Memory call.
func readMemory(t *testing.T, h *fakeHost, p assistantwire.AssistantMemoryParams) (assistantwire.AssistantMemoryResult, error) {
	t.Helper()
	readers, hides, ops := len(h.readers), len(h.hides), len(h.ops)
	got, err := New(h).ExtensionMemory(context.WithValue(context.Background(), readerKey{}, t.Name()), p)
	want := slices.Repeat([]any{t.Name()}, 1+len(h.hides)-hides+len(h.ops)-ops)
	if !reflect.DeepEqual(h.readers[readers:], want) {
		t.Errorf("the Host's calls got the readers %v, want the caller's %q in each of %d", h.readers[readers:], t.Name(),
			len(want))
	}
	return got, err
}

// Every space the reading extension may be shown is listed, the main track's first: a hidden one is never asked for, a
// track whose list fails is logged and left out, the index is no entry, and the frontmatter is read.
func TestExtensionMemoryReadsEveryShownSpace(t *testing.T) {
	travel := file("travel.md", "---\nname: travel\ndescription: \"Prefers window seats\"\nmetadata:\n  type: user\n---\n\nWindow seats.\n")
	travel["created_at"] = created
	h := &fakeHost{
		spaces: []string{"", "travel", "secret", "broken"},
		hidden: map[string]bool{"secret": true},
		files: map[string][]map[string]any{
			"": {file("MEMORY.md", "- [Work](work.md) — short replies"), file("plain.md", "no frontmatter here"),
				file("work.md", "---\ndescription: Short replies\ntype: feedback\n---\nBe brief.")},
			"travel": {file("MEMORY.md", "- [Travel](travel.md)"), travel},
			"secret": {file("secret.md", "never read")},
		},
		fail: map[string]error{"broken": errors.New("node gone")},
	}
	got, err := readMemory(t, h, assistantwire.AssistantMemoryParams{})
	if err != nil {
		t.Fatal(err)
	}
	want := assistantwire.AssistantMemoryResult{Entries: []assistantwire.AssistantMemoryEntry{
		{Name: "plain.md", Size: len("no frontmatter here"), Modified: day},
		{Name: "work.md", Description: "Short replies", Type: "feedback",
			Size: len("---\ndescription: Short replies\ntype: feedback\n---\nBe brief."), Modified: day},
		{Name: "travel.md", Description: "Prefers window seats", Type: "user", Size: len(travel["content"].(string)),
			Created: &created, Modified: day, Track: "travel"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries\n got %+v\nwant %+v", got, want)
	}
	if want := []string{"", "travel", "secret", "broken"}; !reflect.DeepEqual(h.hides, want) {
		t.Errorf("hides asked for %q, want %q", h.hides, want)
	}
	wantOps := []map[string]any{{"op": "list", "space": ""}, {"op": "list", "space": "travel"},
		{"op": "list", "space": "broken"}}
	if !reflect.DeepEqual(h.ops, wantOps) {
		t.Errorf("memory asked %v, want %v", h.ops, wantOps)
	}
	if want := []string{"extension memory: track broken: node gone"}; !reflect.DeepEqual(h.logs, want) {
		t.Errorf("logs %q, want %q", h.logs, want)
	}
	if h.coded != nil {
		t.Errorf("coded %v", h.coded)
	}
}

// The main track's failure is the answer, coded by the host, and the tracks after it are not asked for.
func TestExtensionMemoryMainTrackFailureIsTheAnswer(t *testing.T) {
	offline := errors.New("offline")
	h := &fakeHost{spaces: []string{"", "travel"}, fail: map[string]error{"": offline},
		files: map[string][]map[string]any{"travel": {file("travel.md", "x")}}}
	got, err := readMemory(t, h, assistantwire.AssistantMemoryParams{IncludeContent: true})
	if !errors.Is(err, errCode) || !errors.Is(err, offline) {
		t.Fatalf("err %v, want the host's code of %v", err, offline)
	}
	if !reflect.DeepEqual(h.coded, []error{offline}) {
		t.Errorf("coded %v", h.coded)
	}
	if want := []map[string]any{{"op": "list", "space": ""}}; !reflect.DeepEqual(h.ops, want) {
		t.Errorf("memory asked %v, want %v", h.ops, want)
	}
	if got.Entries == nil || len(got.Entries) != 0 || h.logs != nil {
		t.Errorf("result %+v, logs %q", got, h.logs)
	}
}

// Each entry's text is cut at AssistantMemoryEntryMax bytes, never inside a character, and the texts stop once the
// page holds AssistantMemoryTotalMax bytes of them, across the spaces: an entry that no longer fits comes without its
// text, and a later one that still fits keeps its. Without include_content no entry has a text.
func TestExtensionMemoryContentBounds(t *testing.T) {
	long := "a" + strings.Repeat("é", assistantwire.AssistantMemoryEntryMax/2) // one byte over, the cut inside an é
	full := strings.Repeat("x", assistantwire.AssistantMemoryEntryMax)
	h := &fakeHost{spaces: []string{"", "travel"}, files: map[string][]map[string]any{}}
	h.files[""] = append(h.files[""], file("long.md", long))
	want := []assistantwire.AssistantMemoryEntry{{Name: "long.md", Size: len(long), Modified: day, Truncated: true,
		Content: long[:assistantwire.AssistantMemoryEntryMax-1]}}
	left := assistantwire.AssistantMemoryTotalMax - (assistantwire.AssistantMemoryEntryMax - 1)
	for i := 0; left > len(full)+1; i++ { // whole entries until one more leaves a single byte
		name := fmt.Sprintf("full-%02d.md", i)
		h.files[""] = append(h.files[""], file(name, full))
		want = append(want, assistantwire.AssistantMemoryEntry{Name: name, Size: len(full), Modified: day, Content: full})
		left -= len(full)
	}
	if left != len(full)+1 {
		t.Fatalf("the bounds changed: %d bytes left", left)
	}
	h.files[""] = append(h.files[""], file("last-full.md", full)) // leaves one byte
	h.files["travel"] = []map[string]any{file("MEMORY.md", "index"), file("two.md", "yz"), file("one.md", "q"),
		file("empty.md", "")}
	want = append(want,
		assistantwire.AssistantMemoryEntry{Name: "last-full.md", Size: len(full), Modified: day, Content: full},
		assistantwire.AssistantMemoryEntry{Name: "two.md", Size: 2, Modified: day, Truncated: true, Track: "travel"},
		assistantwire.AssistantMemoryEntry{Name: "one.md", Size: 1, Modified: day, Content: "q", Track: "travel"},
		assistantwire.AssistantMemoryEntry{Name: "empty.md", Modified: day, Track: "travel"})
	got, err := readMemory(t, h, assistantwire.AssistantMemoryParams{IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Entries, want) {
		t.Fatalf("got %d entries, want %d; first difference: %s", len(got.Entries), len(want), firstDiff(got.Entries, want))
	}

	got, err = readMemory(t, h, assistantwire.AssistantMemoryParams{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		want[i].Content, want[i].Truncated = "", false
	}
	if !reflect.DeepEqual(got.Entries, want) {
		t.Fatalf("without content: first difference: %s", firstDiff(got.Entries, want))
	}
}

func firstDiff(got, want []assistantwire.AssistantMemoryEntry) string {
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			g, w := got[i], want[i]
			g.Content, w.Content = fmt.Sprintf("%d bytes", len(g.Content)), fmt.Sprintf("%d bytes", len(w.Content))
			return fmt.Sprintf("entry %d: got %+v, want %+v", i, g, w)
		}
	}
	return fmt.Sprintf("lengths %d and %d", len(got), len(want))
}

// No memory written is no entries, which the apps read as an empty list, never null.
func TestExtensionMemoryWithoutFilesIsAnEmptyList(t *testing.T) {
	h := &fakeHost{spaces: []string{""}, files: map[string][]map[string]any{}}
	got, err := readMemory(t, h, assistantwire.AssistantMemoryParams{IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil || string(b) != `{"entries":[]}` {
		t.Fatalf("encoded %s, %v", b, err)
	}
}

func TestCutUTF8(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abé€", 3, "ab"}, {"abé€", 5, "abé"}, {"abé€", 7, "abé€"}, {"abc", 5, "abc"}, {"é", 1, ""}, {"", 0, ""}} {
		if got := cutUTF8(c.in, c.n); got != c.want {
			t.Errorf("cutUTF8(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestMemoryFrontmatter(t *testing.T) {
	for _, c := range []struct{ in, desc, typ string }{
		{"---\ndescription: a\ntype: b\n---\nx", "a", "b"},
		{"\xef\xbb\xbf---\r\ndescription: 'a: b'\r\n---\r\n", "a: b", ""}, // after a byte-order mark
		{"---\nmetadata:\n  type: project\ndescription: d\n---", "d", "project"},
		{"---\ntype: a\nmetadata:\n  type: b\n---", "", "a"}, // a top-level type beats metadata's, above it
		{"---\nmetadata:\n  type: b\ntype: a\n---", "", "a"}, // or below it
		{"---\ndescription: never closed\n", "", ""},
		{"text\n---\ndescription: not at the top\n---", "", ""},
		{"", "", ""},
	} {
		if d, ty := memoryFrontmatter(c.in); d != c.desc || ty != c.typ {
			t.Errorf("%q: %q %q, want %q %q", c.in, d, ty, c.desc, c.typ)
		}
	}
}
