package convtags

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type group = assistantwire.ConversationGroup

// Only the legacy tag writer's host ports are implemented. Its actual Editor and Book own all the state.
type tagBookHost struct{ *platformtest.FakeBase }

func (*tagBookHost) ValidConversationID(id string) bool { return id != "" }
func (*tagBookHost) GroupFields(struct{}) ([]group, []string) {
	panic("legacy writes never capture a profile")
}
func (*tagBookHost) WithGroupFields(struct{}, []group, []string) struct{} {
	panic("legacy writes never change a group")
}
func (*tagBookHost) LegacyGroups(context.Context) []group { return nil }
func (*tagBookHost) TagTarget(_ context.Context, _ settings.RevisionStore, _ *struct{}, machine, _ string) (string, int64, error) {
	return machine, 0, nil
}
func (*tagBookHost) CompareGroupRename(context.Context, GroupStore, map[string]int64, map[string]any, string, string) (map[string]int64, bool, error) {
	panic("legacy tag writes never rename groups")
}
func (*tagBookHost) InstallGroupProfile(context.Context, settings.RevisionStore, *struct{}) {
	panic("legacy tag writes never install a profile")
}
func (*tagBookHost) InvalidateGroupProfile(int64) {
	panic("legacy tag writes never invalidate a profile")
}
func (*tagBookHost) GroupsChanged(ctx context.Context) { panic("tag writes never emit a group change") }

func TestConversationTagsRecordsStayStableAcrossWrites(t *testing.T) {
	h := &tagBookHost{platformtest.NewBase(t)}
	b := new(Book[struct{}])
	writer := NewEditor[struct{}](h, new(sync.Mutex), b)
	set := func(id, tag string) {
		t.Helper()
		if changed, err := writer.ReplaceTags(t.Context(), "mac", id, []string{tag}, "user", nil); err != nil || !changed {
			t.Fatalf("write %s: changed=%v, err=%v", id, changed, err)
		}
	}
	set("a", "first")
	snapshot, ok := b.Records(t.Context(), h)
	if !ok || len(snapshot) != 1 {
		t.Fatal("initial snapshot not loaded")
	}
	set("a", "second")
	set("b", "other")
	if len(snapshot) != 1 || snapshot["a"] == nil || !slices.Equal(snapshot["a"].Tags, []string{"first"}) {
		t.Fatalf("later writes mutated the earlier publication: %v", snapshot)
	}
	delete(snapshot, "a")
	current, ok := b.Records(t.Context(), h)
	if !ok || len(current) != 2 || current["a"] == nil || !slices.Equal(current["a"].Tags, []string{"second"}) {
		t.Fatal("editing the published map mutated the book")
	}
}

func TestConversationTagsMembershipUsesOnlyManagerAndMachine(t *testing.T) {
	rows := []proto.Session{
		{Manager: "local", MachineID: "alias", SessionID: "s", Tags: RowTags([]string{"old"})},
		{Manager: "remote", MachineID: "machine", SessionID: "s", Tags: RowTags([]string{"remote-tag"})},
		{Manager: "local", MachineID: "other", SessionID: "s", Tags: RowTags([]string{"stale"})},
		{MachineID: "machine", SessionID: "s"},
	}
	same := func(a, b string) bool { return a == b || a == "alias" && b == "machine" }
	(Membership{}).Apply(rows, "local", same)
	if !HasTag(rows[0], "old") {
		t.Fatal("a legacy view lost its own tags")
	}
	rs := Records{}
	rs.put("machine", "s", []string{"current"}, "user")
	(Membership{rs}).Apply(rows, "local", same)
	if !HasTag(rows[0], "current") || !HasTag(rows[1], "remote-tag") || rows[2].Tags != nil || !HasTag(rows[3], "current") {
		t.Fatal("same session ID crossed its manager or machine boundary")
	}
	(*rows[0].Tags)[0] = "edited"
	if !HasTag(rows[3], "current") || rs["s"].Tags[0] != "current" {
		t.Fatal("a row mutated the membership snapshot")
	}
	(Membership{Records{}}).Apply(rows, "local", same)
	if rows[0].Tags != nil || !HasTag(rows[1], "remote-tag") || rows[3].Tags != nil {
		t.Fatal("an empty book did not clear just its own rows")
	}
}

// The write rules every path shares: trim, drop empties, de-duplicate to the first occurrence, then enforce the
// per-tag length and per-conversation count limits.
func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{"  planning ", "", "planning", "trip"})
	if err != nil || !reflect.DeepEqual(got, []string{"planning", "trip"}) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	if got, err = NormalizeTags(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty input must be a non-nil empty list: %v %v", got, err)
	}
	if _, err = NormalizeTags([]string{strings.Repeat("好", TagMaxRunes+1)}); !errors.Is(err, ErrTagTooLong) {
		t.Fatalf("over-long tag: %v", err)
	}
	eleven := make([]string, TagsMax+1)
	for i := range eleven {
		eleven[i] = "tag" + string(rune('a'+i))
	}
	if _, err = NormalizeTags(eleven); !errors.Is(err, ErrTagTooMany) {
		t.Fatalf("over-count: %v", err)
	}
}

func TestNormalizeFilters(t *testing.T) {
	got, err := NormalizeFilters([]string{" planning ", "", "planning", "trip"})
	if err != nil || !reflect.DeepEqual(got, []string{"planning", "trip"}) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	eleven := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	if got, err = NormalizeFilters(eleven); err != nil || len(got) != len(eleven) {
		t.Fatalf("filter entries do not use the per-conversation tag cap: %v %v", got, err)
	}
	tooMany := make([]string, FiltersMax+1)
	for i := range tooMany {
		tooMany[i] = strings.Repeat("x", i+1)
	}
	if _, err = NormalizeFilters(tooMany); err == nil {
		t.Fatal("oversized filter set accepted")
	}
}

func TestNormalizeGroups(t *testing.T) {
	if got, err := NormalizeGroups(nil); got != nil || err != nil {
		t.Fatalf("nil is nothing written: %v %v", got, err)
	}
	if got, err := NormalizeGroups([]group{}); got == nil || len(got) != 0 || err != nil {
		t.Fatalf("an empty list is a real choice: %v %v", got, err)
	}
	got, err := NormalizeGroups([]group{{Tag: " planning ", Color: "pink"}, {Tag: "trip"}, {Tag: "planning", Color: "teal"}, {Tag: "home"}})
	want := []group{{Tag: "planning", Color: "pink"}, {Tag: "trip", Color: "blue"}, {Tag: "home", Color: "green"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("normalize: %v %v", got, err)
	}
	for name, in := range map[string][]group{
		"empty name": {{Tag: "  "}}, "long name": {{Tag: strings.Repeat("x", TagMaxRunes+1)}}, "unknown color": {{Tag: "a", Color: "red"}},
	} {
		if _, err := NormalizeGroups(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	tooMany := make([]group, GroupsMax+1)
	for i := range tooMany {
		tooMany[i].Tag = strings.Repeat("g", i+1)
	}
	if _, err := NormalizeGroups(tooMany); !errors.Is(err, errGroupsTooMany) {
		t.Fatalf("too many groups: %v", err)
	}
}

// A new group takes the first color nobody has, blue first and gray last; past eight they repeat from blue.
func TestNextColor(t *testing.T) {
	var groups []group
	var got []string
	for range 10 {
		c := nextColor(groups)
		got = append(got, c)
		groups = append(groups, group{Tag: c, Color: c})
	}
	want := []string{"blue", "green", "amber", "orange", "pink", "purple", "teal", "gray", "blue", "green"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("colors %v, want %v", got, want)
	}
	if c := nextColor([]group{{Tag: "a", Color: "green"}}); c != "blue" {
		t.Fatalf("a free blue goes first: %s", c)
	}
}

// Never set, the groups are the filter entries the sidebar grouped by before; once set, the saved list stands, an empty
// one included.
func TestGroupsFallBackToTheFilterEntries(t *testing.T) {
	if got := Groups(nil, nil); got != nil {
		t.Fatalf("neither: %v", got)
	}
	got := Groups(nil, []string{"planning", "trip"})
	if want := []group{{Tag: "planning", Color: "blue"}, {Tag: "trip", Color: "green"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("derived: %v", got)
	}
	if got := Groups([]group{}, []string{"planning"}); got == nil || len(got) != 0 {
		t.Fatalf("a saved empty list stands: %v", got)
	}
}

func TestGroupOfAndMoved(t *testing.T) {
	groups := []group{{Tag: "planning"}, {Tag: "trip"}}
	if g := GroupOf([]string{"misc", "trip", "planning"}, groups); g != "planning" {
		t.Fatalf("first group in list order: %q", g)
	}
	if g := GroupOf([]string{"misc"}, groups); g != "" {
		t.Fatalf("no group: %q", g)
	}
	cases := []struct {
		tags  []string
		group string
		want  []string
	}{
		{[]string{"misc", "planning", "trip"}, "home", []string{"misc", "home"}}, // every group tag goes, the new one comes last
		{[]string{"trip", "misc"}, "trip", []string{"trip", "misc"}},             // already there: nothing moves
		{[]string{"planning", "misc", "trip"}, "", []string{"misc"}},             // out of every group
		{nil, "planning", []string{"planning"}},
	}
	for _, c := range cases {
		if got, err := Moved(c.tags, groups, c.group); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Moved(%v, %q) = %v %v, want %v", c.tags, c.group, got, err, c.want)
		}
	}
	full := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	if _, err := Moved(full, groups, "trip"); !errors.Is(err, ErrTagTooMany) {
		t.Fatalf("an eleventh tag: %v", err)
	}
	if got, err := Moved(append(full[:9:9], "planning"), groups, "trip"); err != nil || got[9] != "trip" {
		t.Fatalf("a group tag's place is reused: %v %v", got, err)
	}
}

func TestRenamed(t *testing.T) {
	if got, ok := Renamed([]string{"a", "planning", "b"}, "planning", "plans"); !ok || !reflect.DeepEqual(got, []string{"a", "plans", "b"}) {
		t.Fatalf("renamed in place: %v %v", got, ok)
	}
	if got, ok := Renamed([]string{"plans", "planning"}, "planning", "plans"); !ok || !reflect.DeepEqual(got, []string{"plans"}) {
		t.Fatalf("kept once: %v %v", got, ok)
	}
	if _, ok := Renamed([]string{"a"}, "planning", "plans"); ok {
		t.Fatal("a chat without the tag is untouched")
	}
}

// A tag write keeps one group tag: the one the chat is moving to (new to it), else the first in list order.
func TestOneGroup(t *testing.T) {
	groups := []group{{Tag: "planning"}, {Tag: "trip"}, {Tag: "home"}}
	cases := []struct {
		prev, next, want []string
	}{
		{[]string{"planning", "misc"}, []string{"planning", "misc", "trip"}, []string{"misc", "trip"}}, // added trip: it moves there
		{nil, []string{"home", "trip", "misc"}, []string{"trip", "misc"}},                              // both new: first in list order
		{[]string{"trip", "home"}, []string{"trip", "home"}, []string{"trip"}},                         // neither new (old data): first in list order
		{[]string{"misc"}, []string{"misc", "trip"}, []string{"misc", "trip"}},                         // one group tag: as it is
		{nil, []string{"misc"}, []string{"misc"}},
	}
	for _, c := range cases {
		if got := OneGroup(c.prev, c.next, groups); !reflect.DeepEqual(got, c.want) {
			t.Errorf("OneGroup(%v, %v) = %v, want %v", c.prev, c.next, got, c.want)
		}
	}
}
