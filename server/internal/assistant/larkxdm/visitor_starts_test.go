package larkxdm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var errLost = errors.New("the answer was lost")

// storeHost is testHost over another store.
type storeHost struct {
	*testHost
	st Store
}

func (h storeHost) Store() Store { return h.st }

// A start a visitor's tree makes is kept as theirs under the id the hub gives it before it is made; what is kept holds
// across a restart. A start that cannot be told whose
// it is, whose runtime picks its own id, or whose book cannot be saved is not made; the owner's starts, a resume and a
// guest's are not looked at. An unreadable book is no answer, and it is read again once it reads.
func TestVisitorStartsAreKept(t *testing.T) {
	ctx := context.Background()
	h := &testHost{store: &testStore{}}
	ids := 0
	h.nextSessionID = func() string { ids++; return fmt.Sprint("given-", ids) }
	s := &Service{}
	s.Bind(h)
	agents := func(_ context.Context, machine, launcher string) string {
		return map[string]string{"claude": "claude", "cc-relay": "claude", "codex": "codex"}[launcher]
	}
	check := func(s *Service, id, root string) {
		t.Helper()
		if r, err := s.VisitorKept(ctx, id); r != root || err != nil {
			t.Errorf("VisitorKept(%s) = %q, %v; want %q", id, r, err, root)
		}
	}
	from := ""
	start := func(s *Service, root, method string, p map[string]any) error {
		t.Helper()
		return s.KeepStart(ctx, root, from, "mac", method, p, agents)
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
	for name, p := range map[string]map[string]any{"codex": {"launcher": "codex"}, "an agent_type": {"agent_type": "codex"}, "unknown launcher": {"launcher": "mystery"}} {
		if err := start(s, "full", "session.start", p); err == nil || !strings.Contains(err.Error(), "picks its own") || p["session_id"] != nil {
			t.Errorf("a visitor's start on %s was not refused: %v", name, err)
		}
	}
	if err := start(s, Unsure, "session.start", map[string]any{"launcher": "claude"}); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Errorf("a start whose tree cannot be told, for no to-do, was made: %v", err)
	}
	// One for a to-do while its tree cannot be told goes on as the owner's would: a Claude one kept as come from the
	// to-do's origin, another as before.
	from = "conv-of-the-todo"
	unsure, codex := map[string]any{"launcher": "claude"}, map[string]any{"launcher": "codex"}
	if err := start(s, Unsure, "session.start", unsure); err != nil || unsure["session_id"] != "given-3" {
		t.Errorf("a to-do's Claude start while its tree cannot be told: %v %v", unsure, err)
	}
	if err := start(s, Unsure, "session.start", codex); err != nil || codex["session_id"] != nil {
		t.Errorf("a to-do's Codex start while its tree cannot be told: %v %v", codex, err)
	}
	check(s, "given-3", startedFrom+"conv-of-the-todo")
	from = ""

	restarted := &Service{}
	restarted.Bind(h)
	check(restarted, "asked", "full")
	check(restarted, "owner-agent", "")

	flaky := &flakyStore{testStore: h.store}
	down := &Service{}
	down.Bind(storeHost{h, flaky})
	flaky.down = true
	if err := start(down, "full", "session.start", map[string]any{"launcher": "claude"}); err == nil {
		t.Error("a start whose session could not be kept was made")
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
