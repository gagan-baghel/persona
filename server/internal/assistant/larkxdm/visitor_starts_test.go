package larkxdm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var errLost = errors.New("the answer was lost")

// A start a visitor's tree makes is kept as theirs under the id the hub gives it before it is made; what is kept holds
// across a restart. A start that cannot be told whose it is, that would not run under that id (a runtime other than
// Claude, Claude's desktop app, a runtime engine's host, a node that does not take it), or whose book cannot be saved
// is not made; the owner's starts, a resume and a guest's are not looked at. While its tree cannot be told, only a
// Claude start that comes from somewhere is made, kept as come from there. An answer under another id is kept too,
// or the session stopped. An unreadable book is no answer, and it is read again once it reads.
func TestVisitorStartsAreKept(t *testing.T) {
	ctx := context.Background()
	h := &stopHost{testHost: &testHost{store: &testStore{}}, stopped: &[]string{}}
	ids := 0
	h.nextSessionID = func() string { ids++; return fmt.Sprint("given-", ids) }
	s := &Service{newID: h.allocSessionID}
	s.Bind(h)
	runs := func(_ context.Context, machine, launcher string) (string, string, bool) {
		agent := map[string]string{"claude": "claude", "cc-relay": "claude", "claude-desktop": "claude", "codex": "codex"}[launcher]
		return agent, map[string]string{"paseo-mac": "paseo"}[machine], launcher == "claude-desktop" || machine == "old-node"
	}
	check := func(s *Service, id, root string) {
		t.Helper()
		if r, err := s.VisitorKept(ctx, id); r != root || err != nil {
			t.Errorf("VisitorKept(%s) = %q, %v; want %q", id, r, err, root)
		}
	}
	from, machine := "", "mac"
	start := func(s *Service, root, method string, p map[string]any) error {
		t.Helper()
		kept, err := s.KeepStart(ctx, root, from, machine, method, p, runs)
		if want := map[bool]string{true: root, false: ""}[err == nil && root != Unsure]; root != Unsure && kept != want && p["launcher"] != nil {
			t.Errorf("KeepStart(%s, %v) kept under %q", root, p, kept)
		}
		return err
	}
	if err := start(s, "full", "session.start", map[string]any{"launcher": "claude", "session_id": "asked"}); err != nil {
		t.Fatal(err)
	}
	conversation := map[string]any{"text": "hi"}
	if err := start(s, "full", "assistant.send", conversation); err != nil || conversation["new_session_id"] != "given-1" {
		t.Fatalf("a visitor's conversation was not given its id: %v %v", conversation, err)
	}
	relay := map[string]any{"launcher": "cc-relay"}
	if err := start(s, "full", "session.start", relay); err != nil || relay["session_id"] != "given-2" {
		t.Fatalf("a visitor's Agent was not given its id: %v %v", relay, err)
	}
	check(s, "asked", "full")
	check(s, "given-1", "full")
	check(s, "given-2", "full")
	check(s, "owner-agent", "")

	for _, p := range []map[string]any{{"launcher": "claude"}, {"resume_session_id": "asked"}, {"guest": map[string]any{}}} {
		root := map[bool]string{true: "", false: "full"}[p["launcher"] != nil]
		if err := start(s, root, "session.start", p); err != nil || p["session_id"] != nil {
			t.Errorf("a start not looked at (%v) was changed or refused: %v", p, err)
		}
	}
	refused := map[string]map[string]any{"codex": {"launcher": "codex"}, "an agent_type": {"agent_type": "codex"}, "unknown launcher": {"launcher": "mystery"},
		"Claude's desktop app": {"launcher": "claude-desktop"}, "a runtime engine's host": {"launcher": "claude", "host": "paseo"}}
	for name, p := range refused {
		if err := start(s, "full", "session.start", p); err == nil || !strings.Contains(err.Error(), "picks its own") || p["session_id"] != nil {
			t.Errorf("a visitor's start on %s was not refused: %v", name, err)
		}
	}
	for _, m := range []string{"paseo-mac", "old-node"} {
		machine = m
		agent := map[string]any{"launcher": "claude"}
		if err := start(s, "full", "session.start", agent); err == nil || agent["session_id"] != nil {
			t.Errorf("a visitor's Agent on %s was not refused: %v", m, err)
		}
	}
	machine = "paseo-mac" // a conversation runs headless, whatever engine starts the machine's Agents
	if err := start(s, "full", "assistant.send", map[string]any{"text": "hi"}); err != nil {
		t.Errorf("a visitor's conversation on a machine whose engine is a runtime: %v", err)
	}
	machine = "mac"
	if err := start(s, Unsure, "session.start", map[string]any{"launcher": "claude"}); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Errorf("a start whose tree cannot be told, from nowhere, was made: %v", err)
	}
	// One that comes from somewhere while its tree cannot be told: a Claude one is kept as come from there (a to-do's
	// origin, or a task leader's Agent as machine/session); one that would pick its own id is refused, an owner's too.
	for _, from = range []string{"conv-of-the-todo", "mac/leader"} {
		unsure := map[string]any{"launcher": "claude"}
		if err := start(s, Unsure, "session.start", unsure); err != nil || unsure["session_id"] == nil {
			t.Errorf("a Claude start from %s while its tree cannot be told: %v %v", from, unsure, err)
		}
		check(s, unsure["session_id"].(string), startedFrom+from)
		for _, p := range []map[string]any{{"launcher": "codex"}, {"launcher": "claude-desktop"}} {
			if err := start(s, Unsure, "session.start", p); err == nil || !strings.Contains(err.Error(), "try again") || p["session_id"] != nil {
				t.Errorf("a start from %s on %v while its tree cannot be told was made: %v", from, p, err)
			}
		}
	}
	from = ""

	// A node that answered under another id than the one it was given: that one is the visitor's too, or stopped.
	answer := func(s *Service, root, method, given, answered string) error {
		key := map[bool]string{true: "new_session_id", false: "session_id"}[method == "assistant.send"]
		res := map[bool]string{true: `{"session_id":%q}`, false: `{"session":{"session_id":%q}}`}[method == "assistant.send"]
		return s.KeepAnswer(ctx, root, "mac", method, map[string]any{key: given}, json.RawMessage(fmt.Sprintf(res, answered)))
	}
	if err := answer(s, "full", "session.start", "given-2", "node-picked"); err != nil {
		t.Errorf("an answer under another id: %v", err)
	}
	if err := answer(s, "full", "assistant.send", "given-1", "runtime-picked"); err != nil {
		t.Errorf("a conversation's answer under another id: %v", err)
	}
	check(s, "node-picked", "full")
	check(s, "runtime-picked", "full")
	for _, root := range []string{"", "full"} {
		if err := answer(s, root, "session.start", "asked", map[bool]string{true: "not-a-visitors", false: "asked"}[root == ""]); err != nil {
			t.Errorf("an answer not looked at (root %q): %v", root, err)
		}
	}
	check(s, "not-a-visitors", "")

	restarted := &Service{}
	restarted.Bind(h)
	check(restarted, "asked", "full")
	check(restarted, "node-picked", "full")
	check(restarted, "owner-agent", "")

	flaky := &flakyStore{testStore: h.store}
	down := &Service{newID: h.allocSessionID}
	down.Bind(storeHost{*h, flaky})
	flaky.down = true
	if err := start(down, "full", "session.start", map[string]any{"launcher": "claude"}); err == nil {
		t.Error("a start whose session could not be kept was made")
	}
	if err := answer(down, "full", "session.start", "asked", "lost-one"); err == nil || len(*h.stopped) != 1 || (*h.stopped)[0] != "mac/lost-one" {
		t.Errorf("an answer under another id that could not be kept: %v, stopped %v", err, *h.stopped)
	}
	if _, err := down.VisitorKept(ctx, "owner-agent"); err == nil {
		t.Error("an unreadable book is read as saying nothing")
	}
	flaky.down = false
	if r, err := down.VisitorKept(ctx, "asked"); r != "full" || err != nil {
		t.Errorf("the book once it reads again: %q, %v", r, err)
	}
	if err := start(down, "full", "session.start", map[string]any{"launcher": "claude", "session_id": "later"}); err != nil {
		t.Errorf("a start once the book saves again: %v", err)
	}
	check(&Service{host: h}, "later", "full")
	if r, err := (&Service{}).VisitorKept(ctx, "x"); r != "" || err != nil {
		t.Errorf("no store: %q, %v", r, err)
	}
	s.Bind(h)
	full := &record{Key: "ou_v/oc_v", SessionID: "full", FullSession: true, At: time.Now()}
	s.larkxDMBook().records, s.larkxDMBook().loaded = map[string]*record{full.Key: full}, true
	check(s, "full", "full")
}

// storeHost is stopHost over another store.
type storeHost struct {
	stopHost
	st Store
}

func (h storeHost) Store() Store { return h.st }

// stopHost is testHost that stops sessions (WorkspaceHost), noting which.
type stopHost struct {
	*testHost
	stopped *[]string
}

func (h stopHost) AppCall(context.Context, string, string, any, any) error { return nil }
func (h stopHost) StopGuestSession(_ context.Context, machine, session string) bool {
	*h.stopped = append(*h.stopped, machine+"/"+session)
	return true
}

// flakyStore is a store whose reads and writes fail while down.
type flakyStore struct {
	*testStore
	down bool
}

func (f *flakyStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if f.down {
		return false, errLost
	}
	return f.testStore.Setting(ctx, key, out)
}

func (f *flakyStore) PutSetting(ctx context.Context, key string, v any) error {
	if f.down {
		return errLost
	}
	return f.testStore.PutSetting(ctx, key, v)
}
