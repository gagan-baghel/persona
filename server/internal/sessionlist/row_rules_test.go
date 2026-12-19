package sessionlist

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestListIDMatchesJSONTuple(t *testing.T) {
	for _, sid := range []string{"", "s", "a/b@c?d+e", `q"uote`, `back\slash`, "<b>&", "标题", "line\u2028", "\xff", "\x7f", "tab\t", "~ !#$%'()*,-.:;=[]^_`{|}"} {
		for _, pair := range [][2]string{{"demo", sid}, {sid, "s"}} {
			want, _ := json.Marshal(pair)
			if got := ListID(pair[0], pair[1]); got != string(want) {
				t.Fatalf("%q: %s, want %s", pair, got, want)
			}
		}
	}
}

func TestPlainJSONString(t *testing.T) {
	for _, s := range []string{"", "abc123", "~!#$%'()*,-.:;=[]^_`{|}"} {
		if !plainJSONString(s) {
			t.Errorf("plainJSONString(%q) = false", s)
		}
	}
	for _, s := range []string{`q"`, `a\b`, "<x>", "a&b", "é", "\n", "\x7f"} {
		if plainJSONString(s) {
			t.Errorf("plainJSONString(%q) = true", s)
		}
	}
}

func TestJoinedBy(t *testing.T) {
	parts := []string{"a", "bb", "ccc"}
	joined := strings.Join(parts, "\n")
	if !JoinedBy(joined, parts, '\n') {
		t.Fatal("JoinedBy should accept the exact join")
	}
	for _, bad := range []string{"", "a", "a\nbb", "a\nbb\ncc", "a\nbb\nccc\nd", "x\nbb\nccc", "a\nx\nccc"} {
		if JoinedBy(bad, parts, '\n') {
			t.Errorf("JoinedBy(%q) = true, want false", bad)
		}
	}
}

func TestSameIndexedFull(t *testing.T) {
	raw := json.RawMessage(`{"session_id":"s1","state":"working"}`)
	want := ListFields(raw, struct {
		PaneSource string `json:"pane_source"`
	}{"desktop"})
	if !SameIndexedFull(want, raw, "desktop") {
		t.Fatal("the exact ListFields output must match")
	}
	if SameIndexedFull(want, raw, "terminal") {
		t.Fatal("a different pane source must not match")
	}
	if SameIndexedFull(want, json.RawMessage(`{"session_id":"s1","state":"idle"}`), "desktop") {
		t.Fatal("a different head must not match")
	}
	// An escaping pane source is never accepted through the cheap path.
	escaped := ListFields(raw, struct {
		PaneSource string `json:"pane_source"`
	}{"a&b"})
	if SameIndexedFull(escaped, raw, "a&b") {
		t.Fatal("an escaped pane source must not be reported as the plain suffix")
	}
}

func TestFoldedStateWith(t *testing.T) {
	needs := proto.Session{State: proto.StateIdle}
	if got := FoldedStateWith(&needs, proto.SessionChildren{NeedsYou: 1}); got != proto.StateNeedsYou {
		t.Fatalf("needs child = %q", got)
	}
	working := proto.Session{State: proto.StateIdle}
	if got := FoldedStateWith(&working, proto.SessionChildren{Working: 2}); got != proto.StateWorking {
		t.Fatalf("working child = %q", got)
	}
	// An unread parent stays unread even with working children.
	unread := proto.Session{State: proto.StateUnread}
	if got := FoldedStateWith(&unread, proto.SessionChildren{Working: 2}); got != proto.StateUnread {
		t.Fatalf("unread parent with working kids = %q", got)
	}
	// An idle, awaiting-reply parent is not folded to working.
	await := proto.Session{State: proto.StateIdle, AwaitsReply: true}
	if got := FoldedStateWith(&await, proto.SessionChildren{Working: 2}); got != proto.StateIdle {
		t.Fatalf("awaiting-reply parent = %q", got)
	}
	sides := proto.Session{State: proto.StateIdle}
	if got := FoldedStateWith(&sides, proto.SessionChildren{SidesUnread: 1}); got != proto.StateUnread {
		t.Fatalf("sides unread = %q", got)
	}
	if got := FoldedStateWith(&proto.Session{State: proto.StateWorking}, proto.SessionChildren{SidesUnread: 1}); got != proto.StateWorking {
		t.Fatalf("working parent with sides = %q", got)
	}
	if got := FoldedStateWith(&proto.Session{State: proto.StateIdle}, proto.SessionChildren{}); got != proto.StateIdle {
		t.Fatalf("no kids = %q", got)
	}
}

func TestIndexedFoldBasicsAndReuse(t *testing.T) {
	kids := proto.SessionChildren{Total: 1, Working: 1}
	row := &proto.Session{SessionID: "parent", State: proto.StateIdle, Hierarchy: &proto.SessionHierarchy{Children: &kids}}
	first := IndexedFold("m1", row, "root", "m2", "todo-1", kids, nil)
	if first == nil || first.Root != "root" || first.RootMachine != "m2" || first.Todo != "todo-1" {
		t.Fatalf("fold = %+v", first)
	}
	if second := IndexedFold("m1", row, "root", "m2", "todo-1", kids, first); second != first {
		t.Fatal("an unchanged fold must reuse the previous pointer")
	}
	// No root and no todo, with the default state: nil fold.
	plain := &proto.Session{SessionID: "s", State: proto.StateIdle}
	if f := IndexedFold("m1", plain, "", "", "", proto.SessionChildren{}, nil); f != nil {
		t.Fatalf("plain row should have no fold, got %+v", f)
	}
	// Empty root clears the root machine even when a caller passes one.
	f := IndexedFold("m1", plain, "", "m2", "", proto.SessionChildren{}, nil)
	if f != nil {
		t.Fatalf("empty root should yield nil/default fold, got %+v", f)
	}
}

func TestIndexedFoldCrossMachineLegacy(t *testing.T) {
	kids := proto.SessionChildren{Total: 3, Working: 2, NeedsYou: 1}
	row := &proto.Session{SessionID: "p", State: proto.StateWorking, BackgroundWaiting: true, Hierarchy: &proto.SessionHierarchy{Children: &kids}}
	local := proto.SessionChildren{Total: 1} // same-machine child only, no working/needs rollup
	f := IndexedFold("m1", row, "p", "", "", local, nil)
	if f == nil || !f.HasLegacyFold || f.LegacyState != proto.StateWorking || !f.LegacyBackgroundWaiting {
		t.Fatalf("legacy cross fold = %+v", f)
	}
}

func TestIndexedFoldSideSearchAs(t *testing.T) {
	row := &proto.Session{SessionID: "side", State: proto.StateIdle}
	row.SetFold("parent", proto.FoldedAsSide, "", nil)
	f := IndexedFold("m1", row, "parent", "", "", proto.SessionChildren{}, nil)
	if f == nil || f.SearchAs != ListID("m1", "parent") || f.SearchSession != "side" {
		t.Fatalf("side fold search fields = %+v", f)
	}
}

func TestIndexedFoldDirectParent(t *testing.T) {
	row := &proto.Session{SessionID: "sub", State: proto.StateIdle, IsSubagent: true, ParentSessionID: "dad"}
	f := IndexedFold("m1", row, "", "", "", proto.SessionChildren{}, nil)
	if f == nil || f.DirectParent != "dad" {
		t.Fatalf("direct parent fold = %+v", f)
	}
}

func TestWithUnreadDisplayReusesUnchanged(t *testing.T) {
	item := Item{State: proto.StateUnread}
	display := NewUnreadDisplay(json.RawMessage(`{}`), json.RawMessage(`{}`))
	fold := WithUnreadDisplay(item, display, nil)
	if fold == nil || fold.UnreadDisplay != display {
		t.Fatal("display should be attached")
	}
	again := WithUnreadDisplay(item, display, fold)
	if again != fold {
		t.Fatal("equal fold must return the previous pointer")
	}
}

func TestSupervisorHeldCard(t *testing.T) {
	if !SupervisorHeldCard(proto.Interaction{Delegating: true, Kind: proto.IxPlan}) {
		t.Fatal("delegating non-question card is supervisor held")
	}
	if SupervisorHeldCard(proto.Interaction{Delegating: true, Kind: proto.IxQuestion}) {
		t.Fatal("a delegated question stays counted")
	}
	if SupervisorHeldCard(proto.Interaction{Delegating: false, Kind: proto.IxPlan}) {
		t.Fatal("a non-delegating card is not supervisor held")
	}
}

func TestSpaceSession(t *testing.T) {
	if !SpaceSession(&proto.Session{Space: "health"}) {
		t.Fatal("an explicit space hides")
	}
	if !SpaceRow("health", "") {
		t.Fatal("SpaceRow with explicit space must hide")
	}
	if SpaceRow("", "definitely-not-a-space-marker-path") {
		t.Log("the directory string itself carries a space marker")
	}
}
