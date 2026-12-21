package kb

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// A chat's or project's meta.json is decoded once and read from the cache while the file stays as it was (#21982);
// a file rewritten through the store, replaced on disk directly, or edited in place under its old name is read again
// with its new content, and a deleted one is gone. A caller that changes what it read changes neither the cache nor
// the next reader's copy.
func TestMetaCacheReadsChangedFiles(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutChat(&Chat{ID: "c1", Name: "one", People: []string{"p1"}}); err != nil {
		t.Fatal(err)
	}
	read := func(what string) (*Chat, int64) {
		t.Helper()
		before := st.meta.misses.Load()
		c, ok := st.Chat("c1")
		if !ok {
			t.Fatalf("%s: chat gone", what)
		}
		return c, st.meta.misses.Load() - before
	}
	if c, misses := read("first"); c.Name != "one" || misses != 1 {
		t.Fatalf("first read: %q from %d file read(s); want one, 1", c.Name, misses)
	}
	c, misses := read("unchanged")
	if c.Name != "one" || misses != 0 || !c.Persisted {
		t.Fatalf("unchanged file: %q, %d file read(s), persisted %v; want one from the cache", c.Name, misses, c.Persisted)
	}
	c.Name, c.People[0] = "changed by a caller", "someone else"
	c.People = append(c.People, "p2")
	if c, _ := read("after a caller's change"); c.Name != "one" || !slices.Equal(c.People, []string{"p1"}) {
		t.Fatalf("a caller's change reached the cache: %+v", c)
	}

	if err := st.PutChat(&Chat{ID: "c1", Name: "two"}); err != nil {
		t.Fatal(err)
	}
	if c, misses := read("rewritten by the store"); c.Name != "two" || misses != 1 {
		t.Fatalf("rewritten through the store: %q from %d file read(s); want two, 1", c.Name, misses)
	}

	p := st.path(KindChat, "c1", "meta.json")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	// In place (same inode), same size, by hand: only the modification time tells.
	raw, _ := os.ReadFile(p)
	edited := []byte(strings.Replace(string(raw), `"name": "two"`, `"name": "TWO"`, 1))
	if string(edited) == string(raw) || len(edited) != len(raw) {
		t.Fatalf("no same-size edit of the name in:\n%s", raw)
	}
	if err := os.WriteFile(p, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, time.Now(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if c, misses := read("edited in place"); c.Name != "TWO" || misses != 1 {
		t.Fatalf("edited in place: %q from %d file read(s); want TWO, 1", c.Name, misses)
	}

	// Replaced by another writer: a new file renamed over it.
	other, _ := json.Marshal(Chat{ID: "c1", Name: "three"})
	if err := os.WriteFile(p+".new", other, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	if c, _ := read("replaced on disk"); c.Name != "three" {
		t.Fatalf("replaced on disk: %q; want three", c.Name)
	}

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Chat("c1"); ok {
		t.Fatal("a deleted meta.json still reads")
	}
	if _, ok := st.meta.entries[p]; ok {
		t.Fatal("a deleted meta.json stays in the cache")
	}
}

// Projects go through the cache too, and listing them reads each file once until one changes.
func TestMetaCacheProjectsListing(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"a", "b", "c"} {
		if err := st.PutProject(&Project{Slug: slug, Name: slug, Status: "active"}); err != nil {
			t.Fatal(err)
		}
	}
	before := st.meta.misses.Load()
	if n := len(st.Projects()); n != 3 {
		t.Fatalf("%d projects", n)
	}
	if n := len(st.Projects()); n != 3 || st.meta.misses.Load()-before != 3 {
		t.Fatalf("two listings read %d file(s); want 3", st.meta.misses.Load()-before)
	}
	p, _ := st.Project("b")
	p.Name = "B"
	if err := st.PutProject(p); err != nil {
		t.Fatal(err)
	}
	before = st.meta.misses.Load()
	var names []string
	for _, p := range st.Projects() {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"a", "B", "c"}) || st.meta.misses.Load()-before != 1 {
		t.Fatalf("after one changed: %v from %d file read(s); want a B c from 1", names, st.meta.misses.Load()-before)
	}
}

// The cache keeps at most metaCacheMax files, the one read longest ago going first.
func TestMetaCacheEvictsTheOldest(t *testing.T) {
	var m metaCache
	v := struct{ N int }{}
	for i := range metaCacheMax + 2 {
		v.N = i
		m.put(string(rune('a'+i%26))+string(rune(i)), metaStamp{size: int64(i)}, &v)
	}
	if len(m.entries) != metaCacheMax || m.order.Len() != metaCacheMax {
		t.Fatalf("%d entries, %d in order; want %d", len(m.entries), m.order.Len(), metaCacheMax)
	}
	if _, ok := m.entries[string(rune('a'))+string(rune(0))]; ok {
		t.Fatal("the oldest entry was kept")
	}
}

// cloneValue copies everything a pointer, slice, map or interface holds: changing any part of the copy of a project
// with every kind of field leaves the original as it was.
func TestCloneValueSharesNothing(t *testing.T) {
	at := time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)
	orig := Project{Slug: "p", Name: "P", Aliases: []string{"a"}, People: []string{"x"}, Moments: []ProjectMoment{{ID: "m", At: at}},
		Merge: &ProjectMerge{At: at, Aliases: []string{"old"}}, Milestones: []Milestone{{ID: "1", Title: "t"}},
		FieldCoverage: map[string]projectFieldRecord{"goal": {Writer: "w", Cutoff: &kbwire.ProjectCutoff{}}},
		Created:       at}
	orig.Tags = []string{"t1"}
	orig.Provenance = map[string]kbwire.Provenance{"tags": {}}
	orig.Excluded = map[string][]string{"tags": {"e"}}
	snapshot, _ := json.Marshal(orig)
	cp := cloneValue(reflect.ValueOf(orig)).Interface().(Project)
	if !reflect.DeepEqual(cp, orig) {
		t.Fatalf("the copy differs:\n%+v\n%+v", cp, orig)
	}
	cp.Aliases[0], cp.People[0], cp.Moments[0].ID, cp.Milestones[0].Title = "A", "X", "M", "T"
	cp.Merge.Aliases[0], cp.Merge.Status = "OLD", "done"
	rec := cp.FieldCoverage["goal"]
	rec.Writer = "W"
	cp.FieldCoverage["goal"] = rec
	cp.FieldCoverage["new"] = projectFieldRecord{}
	cp.Tags[0], cp.Excluded["tags"][0] = "T1", "E"
	cp.Provenance["more"] = kbwire.Provenance{}
	if after, _ := json.Marshal(orig); string(after) != string(snapshot) {
		t.Fatalf("changing the copy changed the original:\n%s\n%s", snapshot, after)
	}
	var nothing *Project
	if got := cloneValue(reflect.ValueOf(nothing)); !got.IsNil() {
		t.Fatal("a nil pointer was copied into a value")
	}
}

func TestMetaCacheTypedCloneIsolation(t *testing.T) {
	at := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	pinned := "keep"
	origProject := Project{
		Slug:       "p1",
		Name:       "Alpha",
		Aliases:    []string{"a1"},
		People:     []string{"u1"},
		Chats:      []string{"c1"},
		Items:      []string{"docs/1"},
		Dirs:       []string{"m:/repo"},
		Keywords:   []string{"kw"},
		Moments:    []ProjectMoment{{ID: "m1", Note: "n1", At: at}},
		SourceURLs: []string{"https://example.com"},
		Merge: &ProjectMerge{
			At:       at,
			Status:   "active",
			Aliases:  []string{"old"},
			People:   []string{"u2"},
			Chats:    []string{"c2"},
			Items:    []string{"docs/2"},
			Dirs:     []string{"m:/old"},
			Keywords: []string{"oldkw"},
			Moments:  []string{"m2"},
			Evicted:  []ProjectMoment{{ID: "e1", At: at}},
			Moved:    []string{"docs/3"},
			Pinned:   &pinned,
			Locks:    &MergeLocks{Fields: []string{"goal"}, Locked: true},
			Excluded: map[string][]string{"chats": {"c9"}},
			Children: []TreeMove{{Slug: "sub", To: "p1"}},
		},
		FieldCoverage: map[string]projectFieldRecord{
			"goal": {
				Writer:       "w1",
				Cutoff:       &kbwire.ProjectCutoff{TimelineFrom: 1, TimelineThrough: 10, Sources: []kbwire.ProjectEvidenceRef{{Ref: "r1"}}},
				BeforeRezone: &projectTimelineRange{From: 0, Through: 5, Hash: "h1"},
			},
		},
		Milestones: []Milestone{{ID: "ms1", Title: "Launch"}},
		Created:    at,
		Updated:    at,
		Tagging: kbwire.Tagging{
			Tags:         []string{"t1"},
			LockedFields: []string{"name"},
			Provenance:   map[string]kbwire.Provenance{"name": {By: "ext:a", At: at, Evidence: []kbwire.Evidence{{Chat: "c1", Day: "2026-12-15"}}}},
			Excluded:     map[string][]string{"people": {"u9"}},
		},
	}
	origChat := Chat{
		ID:       "c1",
		Name:     "Chat One",
		People:   []string{"u1"},
		Projects: []string{"p1"},
		Tagging: kbwire.Tagging{
			Tags:         []string{"t1"},
			LockedFields: []string{"tags"},
			Provenance:   map[string]kbwire.Provenance{"tags": {By: "ext:b", At: at, Evidence: []kbwire.Evidence{{Chat: "c1", Day: "2026-12-15"}}}},
			Excluded:     map[string][]string{"projects": {"p9"}},
		},
	}

	var cache metaCache
	stamp := metaStamp{size: 10, mod: 20, inode: 30}
	projInput := cloneProject(origProject)
	chatInput := cloneChat(origChat)
	cache.put("project/meta.json", stamp, &projInput)
	cache.put("chat/meta.json", stamp, &chatInput)

	var gotProj Project
	if !cache.get("project/meta.json", stamp, &gotProj) {
		t.Fatal("cached project missed")
	}
	if !reflect.DeepEqual(gotProj, origProject) {
		t.Fatalf("cached project mismatch:\ngot:  %+v\nwant: %+v", gotProj, origProject)
	}
	// Mutate every nested slice, pointer, and map on the returned copy.
	gotProj.Aliases[0], gotProj.People[0], gotProj.Chats[0], gotProj.Items[0] = "X", "X", "X", "X"
	gotProj.Dirs[0], gotProj.Keywords[0], gotProj.SourceURLs[0] = "X", "X", "X"
	gotProj.Moments[0].ID, gotProj.Milestones[0].Title = "X", "X"
	*gotProj.Merge.Pinned = "mutated"
	gotProj.Merge.Locks.Fields[0] = "mutated"
	gotProj.Merge.Excluded["chats"][0] = "mutated"
	gotProj.Merge.Children[0].Slug = "mutated"
	gotProj.FieldCoverage["goal"].Cutoff.Sources[0].Ref = "mutated"
	gotProj.FieldCoverage["goal"].BeforeRezone.Hash = "mutated"
	gotProj.Tags[0], gotProj.LockedFields[0] = "mutated", "mutated"
	gotProj.Provenance["name"].Evidence[0].Chat = "mutated"
	gotProj.Excluded["people"][0] = "mutated"

	var secondProj Project
	if !cache.get("project/meta.json", stamp, &secondProj) || !reflect.DeepEqual(secondProj, origProject) {
		t.Fatal("caller mutation leaked into cached Project")
	}

	var gotChat Chat
	if !cache.get("chat/meta.json", stamp, &gotChat) || !reflect.DeepEqual(gotChat, origChat) {
		t.Fatal("cached chat mismatch")
	}
	gotChat.People[0], gotChat.Projects[0], gotChat.Tags[0], gotChat.LockedFields[0] = "X", "X", "X", "X"
	gotChat.Provenance["tags"].Evidence[0].Chat = "X"
	gotChat.Excluded["projects"][0] = "X"

	var secondChat Chat
	if !cache.get("chat/meta.json", stamp, &secondChat) || !reflect.DeepEqual(secondChat, origChat) {
		t.Fatal("caller mutation leaked into cached Chat")
	}
}
