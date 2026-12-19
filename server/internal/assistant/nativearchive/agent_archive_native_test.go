package nativearchive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// nodeCall is one call the component made of a node, its params as the node reads them.
type nodeCall struct {
	Machine, Method string
	Params          map[string]any
}

// seenMark is one read receipt the component moved.
type seenMark struct {
	Machine, Session string
	At               time.Time
}

// personaRecord is one of Persona's own archive records as Lookup tells it.
type personaRecord struct {
	session               proto.Session
	archived, personaOnly bool
}

type personaRecords map[string]personaRecord

func (p personaRecords) Lookup(key string) (proto.Session, bool, bool, bool) {
	r, ok := p[key]
	return r.session, r.archived, r.personaOnly, ok
}

// fakeHost plays the rest of the assistant: a store (nil: no database), the nodes, each node's listing, the read
// receipts and Persona's own archive. It keeps every call, log line and receipt whole.
type fakeHost struct {
	store *platformtest.MemStore

	mu           sync.Mutex
	answer       func(nodeCall) (any, error) // nil: the tool archives it ("done")
	calls        []nodeCall
	logs         []string
	seen         []seenMark
	listed       map[[2]string]proto.Session
	persona      personaRecords
	personaReads int
}

var _ Host = (*fakeHost)(nil)

func newTest() (*Component, *fakeHost) {
	h := &fakeHost{store: &platformtest.MemStore{}, listed: map[[2]string]proto.Session{}}
	return New(h, &Book{}), h
}

func (h *fakeHost) Store() platform.Store {
	if h.store == nil {
		return nil
	}
	return h.store
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func (h *fakeHost) NodeCall(_ context.Context, machine, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	call := nodeCall{Machine: machine, Method: method}
	if err := json.Unmarshal(raw, &call.Params); err != nil {
		return err
	}
	h.mu.Lock()
	h.calls = append(h.calls, call)
	answer := h.answer
	h.mu.Unlock()
	var res any = map[string]any{"native": "done"}
	if answer != nil {
		if res, err = answer(call); err != nil {
			return err
		}
	}
	if raw, err = json.Marshal(res); err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (h *fakeHost) PhysicalSession(machine, session string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	row, ok := h.listed[[2]string{machine, session}]
	return row, ok
}

func (h *fakeHost) RecordSessionSeenAt(_ context.Context, machine, session string, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, seenMark{machine, session, at})
}

func (h *fakeHost) PersonaArchives() PersonaArchives {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.personaReads++
	return h.persona
}

// list makes the node list row under machine and the id it was asked by.
func (h *fakeHost) list(machine, id string, row proto.Session) {
	h.mu.Lock()
	h.listed[[2]string{machine, id}] = row
	h.mu.Unlock()
}

func (h *fakeHost) got() (calls []nodeCall, logs []string, seen []seenMark) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls), slices.Clone(h.logs), slices.Clone(h.seen)
}

// recordsKey is the setting the records have always been kept in: under another key a manager would lose them.
const recordsKey = "sessions.archived.native"

// stored is the records as the store holds them (wish is the process's own and is not stored).
func stored(t *testing.T, h *fakeHost) map[string]agentNativeArchive {
	t.Helper()
	raw, ok := h.store.Raw(recordsKey)
	if !ok {
		return nil
	}
	var out map[string]agentNativeArchive
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// loaded makes the book read with recs in it.
func loaded(c *Component, recs map[string]agentNativeArchive) {
	c.book.mu.Lock()
	c.book.loaded, c.book.records = true, recs
	c.book.mu.Unlock()
}

func record(c *Component, key string) (agentNativeArchive, bool) {
	c.book.mu.Lock()
	defer c.book.mu.Unlock()
	rec, ok := c.book.records[key]
	return rec, ok
}

func archiveCall(machine, method, session string) nodeCall {
	return nodeCall{Machine: machine, Method: method, Params: map[string]any{"session_id": session}}
}

func TestBackoffDoublesUpToItsMost(t *testing.T) {
	for tries, want := range map[int]time.Duration{0: time.Minute, 1: time.Minute, 2: 2 * time.Minute,
		3: 4 * time.Minute, 5: 16 * time.Minute, 6: 30 * time.Minute, 40: 30 * time.Minute} {
		if got := nativeArchiveBackoff(tries); got != want {
			t.Errorf("backoff after %d tries = %v, want %v", tries, got, want)
		}
	}
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		rec  agentNativeArchive
		want bool
	}{
		{"never tried", agentNativeArchive{State: Pending}, true},
		{"tried twice, a minute ago", agentNativeArchive{State: Pending, At: now.Add(-time.Minute), Tries: 2}, false},
		{"tried twice, two minutes ago", agentNativeArchive{State: Pending, At: now.Add(-2 * time.Minute), Tries: 2}, true},
		{"done", agentNativeArchive{State: Done}, false},
		{"unsupported", agentNativeArchive{State: Unsupported}, false},
	} {
		if got := tc.rec.retryDue(now); got != tc.want {
			t.Errorf("%s: retryDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRefusalIsClearedByNewEvidence(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	listedThen := nativeArchiveRefusal{Listed: true, SourceKind: "codex_history", UpdatedAt: at}
	conflict := nativeArchiveRefusal{IdentityConflict: true, Listed: true, SourceKind: "codex_history", UpdatedAt: at}
	newer := proto.Session{SourceKind: "codex_history", UpdatedAt: at.Add(time.Hour)}
	deleted := newer
	deleted.SetDeleted(true)
	for _, tc := range []struct {
		name   string
		r      nativeArchiveRefusal
		row    proto.Session
		listed bool
		want   bool
	}{
		{"not listed", listedThen, newer, false, false},
		{"listed as the assistant", listedThen, proto.Session{Assistant: true, SourceKind: "codex_history", UpdatedAt: at.Add(time.Hour)}, true, false},
		{"listed deleted", listedThen, deleted, true, false},
		{"listed as a conflict", listedThen, proto.Session{SourceKind: nativeArchiveIdentityConflict, UpdatedAt: at.Add(time.Hour)}, true, false},
		{"listed unchanged", listedThen, proto.Session{SourceKind: "codex_history", UpdatedAt: at}, true, false},
		{"listed newer", listedThen, newer, true, true},
		{"listed from another source", listedThen, proto.Session{SourceKind: "runtime", UpdatedAt: at}, true, true},
		{"listed now, not then", nativeArchiveRefusal{SourceKind: "codex_history", UpdatedAt: at}, proto.Session{SourceKind: "codex_history", UpdatedAt: at}, true, true},
		{"conflict, the same source", conflict, newer, true, false},
		{"conflict, no source", conflict, proto.Session{UpdatedAt: at.Add(time.Hour)}, true, false},
		{"conflict, another source", conflict, proto.Session{SourceKind: "runtime", UpdatedAt: at}, true, true},
	} {
		if got := tc.r.clearedBy(tc.row, tc.listed); got != tc.want {
			t.Errorf("%s: clearedBy = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// One call of the worker keeps what the tool answered, whole, in the book and the store, logs a refusal or a retry,
// and moves the read receipt of an archive the tool has.
func TestOnceKeepsWhatTheToolAnswered(t *testing.T) {
	updated := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	row := proto.Session{MachineID: "mac", SessionID: "s1", SourceKind: "codex_history", UpdatedAt: updated}
	evidence := &nativeArchiveRefusal{Listed: true, SourceKind: "codex_history", UpdatedAt: updated}
	for _, tc := range []struct {
		name     string
		restore  bool
		listedAs string // the id the node lists s1 under ("": s1)
		answer   any
		err      error
		want     agentNativeArchive // At, the ids and Archived are filled in
		logs     []string
		seen     []string
	}{
		{name: "done", answer: map[string]any{"native": "done", "via": "app_server"},
			want: agentNativeArchive{State: Done, Via: "app_server"}, seen: []string{"s1"}},
		{name: "done under another id", listedAs: "s1-next", answer: map[string]any{"native": "done", "already": true},
			want: agentNativeArchive{State: Done}, seen: []string{"s1", "s1-next"}},
		{name: "restored", restore: true, answer: map[string]any{"native": "done", "via": "cli"},
			want: agentNativeArchive{State: Done, Via: "cli"}},
		{name: "no archive of its own", answer: map[string]any{"native": "unsupported", "reason": "claude has no archive of its own"},
			want: agentNativeArchive{State: Unsupported, Error: "claude has no archive of its own"}},
		{name: "a node older than native archive", err: &rpc.Error{Message: "unknown method session.archive"},
			want: agentNativeArchive{State: Unsupported}},
		{name: "identity conflict", err: &rpc.Error{Code: "identity_conflict", Message: "ambiguous session"},
			want: agentNativeArchive{State: Unsupported, Error: "ambiguous session", Refusal: &nativeArchiveRefusal{
				IdentityConflict: true, Listed: true, SourceKind: "codex_history", UpdatedAt: updated}},
			logs: []string{"native archive mac/s1 (session.archive): refused: ambiguous session"}},
		{name: "not found", err: &rpc.Error{Code: "not_found", Message: "no such session"},
			want: agentNativeArchive{State: Unsupported, Error: "no such session", Refusal: evidence},
			logs: []string{"native archive mac/s1 (session.archive): refused: no such session"}},
		{name: "nothing to resume", restore: true, err: &rpc.Error{Code: proto.CodeResumeUnknown, Message: "nothing to resume"},
			want: agentNativeArchive{State: Unsupported, Error: "nothing to resume", Refusal: evidence},
			logs: []string{"native archive mac/s1 (session.unarchive): refused: nothing to resume"}},
		{name: "unsupported", err: &rpc.Error{Code: "unsupported", Message: "this runtime has no archive"},
			want: agentNativeArchive{State: Unsupported, Error: "this runtime has no archive"},
			logs: []string{"native archive mac/s1 (session.archive): refused: this runtime has no archive"}},
		{name: "bad request", err: &rpc.Error{Code: "bad_request", Message: "session_id is required"},
			want: agentNativeArchive{State: Unsupported, Error: "session_id is required"},
			logs: []string{"native archive mac/s1 (session.archive): refused: session_id is required"}},
		{name: "invalid id", err: &rpc.Error{Message: `invalid session id "s1"`},
			want: agentNativeArchive{State: Unsupported, Error: `invalid session id "s1"`},
			logs: []string{`native archive mac/s1 (session.archive): refused: invalid session id "s1"`}},
		{name: "offline", err: errors.New("machine offline"),
			want: agentNativeArchive{State: Pending, Error: "machine offline", Tries: 1},
			logs: []string{"native archive mac/s1 (session.archive): machine offline; tried again later"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, h := newTest()
				listed := row
				if tc.listedAs != "" {
					listed.SessionID = tc.listedAs
				}
				h.list("mac", "s1", listed)
				h.answer = func(nodeCall) (any, error) { return tc.answer, tc.err }
				key := archiveread.RuntimeListID("mac", "s1")
				loaded(c, map[string]agentNativeArchive{key: {MachineID: "mac", SessionID: "s1", Archived: !tc.restore, State: Pending, wish: 1}})
				if c.nativeArchiveOnce(t.Context(), key) {
					t.Fatal("another wish reported, none was made")
				}
				want := tc.want
				want.MachineID, want.SessionID, want.Archived, want.At = "mac", "s1", !tc.restore, time.Now().UTC()
				if got := stored(t, h); !reflect.DeepEqual(got, map[string]agentNativeArchive{key: want}) {
					t.Errorf("stored %+v\nwant %+v", got, want)
				}
				want.wish = 1
				if got, _ := record(c, key); !reflect.DeepEqual(got, want) {
					t.Errorf("book %+v\nwant %+v", got, want)
				}
				method := SessionArchive
				if tc.restore {
					method = SessionUnarchive
				}
				var seen []seenMark
				for _, id := range tc.seen {
					seen = append(seen, seenMark{"mac", id, updated})
				}
				calls, logs, gotSeen := h.got()
				if !reflect.DeepEqual(calls, []nodeCall{archiveCall("mac", method, "s1")}) {
					t.Errorf("calls %+v", calls)
				}
				if !reflect.DeepEqual(logs, tc.logs) {
					t.Errorf("logs %q, want %q", logs, tc.logs)
				}
				if !reflect.DeepEqual(gotSeen, seen) {
					t.Errorf("read receipts %+v, want %+v", gotSeen, seen)
				}
				if got := c.View("mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{Archived: !tc.restore, State: want.State, Error: want.Error}) {
					t.Errorf("view %+v", got)
				}
			})
		})
	}
}

// A record is asked of its tool only when a pending try is due or the node lists new evidence about a refusal.
func TestOnceAsksOnlyWhenDue(t *testing.T) {
	at := time.Now().UTC()
	refused := &nativeArchiveRefusal{Listed: true, SourceKind: "codex_history", UpdatedAt: at}
	for _, tc := range []struct {
		name   string
		rec    *agentNativeArchive // nil: no record of the key
		listed proto.Session
		asked  bool
	}{
		{"no record", nil, proto.Session{}, false},
		{"done", &agentNativeArchive{State: Done, At: at.Add(-time.Hour)}, proto.Session{}, false},
		{"pending, not due", &agentNativeArchive{State: Pending, At: at, Tries: 1}, proto.Session{}, false},
		{"pending, due", &agentNativeArchive{State: Pending, At: at.Add(-2 * time.Minute), Tries: 1}, proto.Session{}, true},
		{"refused, listed the same", &agentNativeArchive{State: Unsupported, At: at, Refusal: refused},
			proto.Session{SourceKind: "codex_history", UpdatedAt: at}, false},
		{"refused, listed newer", &agentNativeArchive{State: Unsupported, At: at, Refusal: refused},
			proto.Session{SourceKind: "codex_history", UpdatedAt: at.Add(time.Second)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newTest()
			key := archiveread.RuntimeListID("mac", "s1")
			recs := map[string]agentNativeArchive{}
			if tc.rec != nil {
				rec := *tc.rec
				rec.MachineID, rec.SessionID, rec.Archived, rec.wish = "mac", "s1", true, 1
				recs[key] = rec
			}
			if tc.listed.SourceKind != "" {
				tc.listed.MachineID, tc.listed.SessionID = "mac", "s1"
				h.list("mac", "s1", tc.listed)
			}
			loaded(c, recs)
			c.nativeArchiveOnce(t.Context(), key)
			var wantCalls []nodeCall
			var wantSeen []seenMark
			if tc.asked {
				wantCalls = []nodeCall{archiveCall("mac", SessionArchive, "s1")}
				wantSeen = []seenMark{{"mac", "s1", tc.listed.UpdatedAt}}
			}
			calls, logs, seen := h.got()
			if !reflect.DeepEqual(calls, wantCalls) || len(logs) != 0 || !reflect.DeepEqual(seen, wantSeen) {
				t.Fatalf("calls %+v, logs %q, read receipts %+v; want calls %+v, read receipts %+v", calls, logs, seen, wantCalls, wantSeen)
			}
			if _, ok := h.store.Raw(recordsKey); ok != tc.asked {
				t.Errorf("records written %v, want %v", ok, tc.asked)
			}
		})
	}
}

// The user restores the session while the tool is being asked to archive it: the archive's answer is not kept, and
// the restore is asked next, by the same worker.
func TestAWishMadeDuringTheCallIsMadeNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		row := proto.Session{MachineID: "mac", SessionID: "s1"}
		h.answer = func(call nodeCall) (any, error) {
			if call.Method == SessionArchive {
				c.Wanted(row, false)
			}
			return map[string]any{"native": "done"}, nil
		}
		c.Wanted(row, true)
		synctest.Wait()
		calls, logs, seen := h.got()
		if want := []nodeCall{archiveCall("mac", SessionArchive, "s1"), archiveCall("mac", SessionUnarchive, "s1")}; !reflect.DeepEqual(calls, want) {
			t.Errorf("calls %+v", calls)
		}
		if len(logs) != 0 || len(seen) != 0 {
			t.Errorf("logs %q, read receipts %+v", logs, seen)
		}
		key := archiveread.RuntimeListID("mac", "s1")
		want := agentNativeArchive{MachineID: "mac", SessionID: "s1", State: Done, At: time.Now().UTC()}
		if got := stored(t, h); !reflect.DeepEqual(got, map[string]agentNativeArchive{key: want}) {
			t.Errorf("stored %+v", got)
		}
		if got := c.View("mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{State: Done}) {
			t.Errorf("view %+v", got)
		}
		c.book.mu.Lock()
		running := len(c.book.running)
		c.book.mu.Unlock()
		if running != 0 {
			t.Errorf("%d workers still running", running)
		}
	})
}

// The same archive asked again while the tool is being asked is asked again once the call ends: a wish made during
// a call is made after it, even the same way.
func TestTheSameWishMadeDuringTheCallIsMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		row := proto.Session{MachineID: "mac", SessionID: "s1"}
		var again sync.Once
		h.answer = func(nodeCall) (any, error) {
			again.Do(func() { c.Wanted(row, true) })
			return map[string]any{"native": "done", "via": "cli"}, nil
		}
		c.Wanted(row, true)
		synctest.Wait()
		calls, logs, seen := h.got()
		if want := []nodeCall{archiveCall("mac", SessionArchive, "s1"), archiveCall("mac", SessionArchive, "s1")}; !reflect.DeepEqual(calls, want) {
			t.Errorf("calls %+v", calls)
		}
		// Only the answer that is kept moves the read receipt; the node lists no row of s1, so it moves to no time.
		if want := []seenMark{{"mac", "s1", time.Time{}}}; len(logs) != 0 || !reflect.DeepEqual(seen, want) {
			t.Errorf("logs %q, read receipts %+v", logs, seen)
		}
		key := archiveread.RuntimeListID("mac", "s1")
		want := agentNativeArchive{MachineID: "mac", SessionID: "s1", Archived: true, State: Done, Via: "cli", At: time.Now().UTC()}
		if got := stored(t, h); !reflect.DeepEqual(got, map[string]agentNativeArchive{key: want}) {
			t.Errorf("stored %+v", got)
		}
		want.wish = 2
		if got, _ := record(c, key); !reflect.DeepEqual(got, want) {
			t.Errorf("book %+v", got)
		}
	})
}

// Before the records are read, every session counts as asked (a restore asked of a tool with none is harmless) and a
// wish made then wins over what is read.
func TestWishesBeforeTheReadWinOverIt(t *testing.T) {
	c, h := newTest()
	k1, k2 := archiveread.RuntimeListID("mac", "s1"), archiveread.RuntimeListID("mac", "s2")
	saved := map[string]agentNativeArchive{
		k1: {MachineID: "mac", SessionID: "s1", Archived: true, State: Done},
		k2: {MachineID: "mac", SessionID: "s2", Archived: false, State: Done},
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	h.store.SetRaw(recordsKey, raw)
	if !c.Asked(k2) || !c.Asked("unknown") {
		t.Fatal("a session counts as asked before the records are read")
	}
	wish := agentNativeArchive{MachineID: "mac", SessionID: "s1", Archived: false, State: Pending, wish: 1}
	c.book.mu.Lock()
	c.book.intents = map[string]agentNativeArchive{k1: wish}
	c.book.mu.Unlock()
	if c.Asked(k1) {
		t.Fatal("the wish to restore s1 is what was asked")
	}
	if got := c.View("mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{State: Pending}) {
		t.Fatalf("view before the read %+v", got)
	}
	if err := c.load(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.book.mu.Lock()
	records, intents, isLoaded := c.book.records, c.book.intents, c.book.loaded
	c.book.mu.Unlock()
	if want := map[string]agentNativeArchive{k1: wish, k2: saved[k2]}; !isLoaded || intents != nil || !reflect.DeepEqual(records, want) {
		t.Fatalf("after the read: loaded %v, intents %+v, records %+v", isLoaded, intents, records)
	}
	if c.Asked(k1) || c.Asked(k2) || c.Asked("unknown") {
		t.Fatal("after the read only an archive wish counts as asked")
	}
	if got := c.View("mac", "s2"); !reflect.DeepEqual(got, &proto.NativeArchive{State: Done}) {
		t.Fatalf("view of s2 %+v", got)
	}
	if got := c.View("mac", "s3"); got != nil {
		t.Fatalf("view of a session never asked %+v", got)
	}
	if calls, logs, seen := h.got(); len(calls) != 0 || len(logs) != 0 || len(seen) != 0 {
		t.Fatalf("calls %+v, logs %q, read receipts %+v", calls, logs, seen)
	}
}

// An archive request waits for the tool's answer at most nativeArchiveAwait, and not at all when nothing is asked.
func TestAwaitedWaitsALittleForTheTool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		if got := c.Awaited(t.Context(), "mac", "s1"); got != nil {
			t.Fatalf("nothing asked: %+v", got)
		}
		release := make(chan struct{})
		h.answer = func(nodeCall) (any, error) {
			<-release
			return map[string]any{"native": "done"}, nil
		}
		c.Wanted(proto.Session{MachineID: "mac", SessionID: "s1"}, true)
		start := time.Now()
		if got := c.Awaited(t.Context(), "mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{Archived: true, State: Pending}) {
			t.Fatalf("while the tool is slow: %+v", got)
		}
		if waited := time.Since(start); waited != nativeArchiveAwait {
			t.Fatalf("waited %v, want %v", waited, nativeArchiveAwait)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start = time.Now()
		c.Awaited(ctx, "mac", "s1")
		if waited := time.Since(start); waited != time.Second {
			t.Fatalf("waited %v past the request's end", waited)
		}
		close(release)
		synctest.Wait()
		start = time.Now()
		if got := c.Awaited(t.Context(), "mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{Archived: true, State: Done}) || time.Since(start) != 0 {
			t.Fatalf("once the tool answered: %+v after %v", got, time.Since(start))
		}
		calls, logs, seen := h.got()
		if !reflect.DeepEqual(calls, []nodeCall{archiveCall("mac", SessionArchive, "s1")}) || len(logs) != 0 ||
			!reflect.DeepEqual(seen, []seenMark{{"mac", "s1", time.Time{}}}) {
			t.Fatalf("calls %+v, logs %q, read receipts %+v", calls, logs, seen)
		}
	})
}

// A machine's new session list follows a restore Persona made by itself, unless the archive was Persona's alone, and
// tries again what is due on that machine. Persona's records are read once for the whole list.
func TestListedFollowsPersonasOwnRestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		key := func(machine, session string) string { return archiveread.RuntimeListID(machine, session) }
		done := time.Now().UTC().Add(-time.Hour)
		loaded(c, map[string]agentNativeArchive{
			key("mac", "s1"): {MachineID: "mac", SessionID: "s1", Archived: true, State: Done, At: done},
			key("mac", "s2"): {MachineID: "mac", SessionID: "s2", Archived: false, State: Done, At: done},
			key("mac", "s3"): {MachineID: "mac", SessionID: "s3", Archived: true, State: Pending},
			key("box", "s4"): {MachineID: "box", SessionID: "s4", Archived: true, State: Pending},
			key("mac", "s5"): {MachineID: "mac", SessionID: "s5", Archived: true, State: Done, At: done},
		})
		h.persona = personaRecords{
			key("mac", "s1"): {session: proto.Session{MachineID: "mac", SessionID: "s1"}, archived: false},
			key("mac", "s2"): {session: proto.Session{MachineID: "mac", SessionID: "s2"}, archived: true, personaOnly: true},
			key("mac", "s5"): {session: proto.Session{MachineID: "mac", SessionID: "s5"}, archived: true},
		}
		c.Listed("mac")
		synctest.Wait()
		calls, logs, seen := h.got()
		slices.SortFunc(calls, func(a, b nodeCall) int {
			return strings.Compare(a.Params["session_id"].(string), b.Params["session_id"].(string))
		})
		want := []nodeCall{archiveCall("mac", SessionUnarchive, "s1"), archiveCall("mac", SessionArchive, "s3")}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls %+v\nwant %+v", calls, want)
		}
		if h.personaReads != 1 {
			t.Fatalf("Persona's records read %d times for one list", h.personaReads)
		}
		// The archive of s3 the tool now has moves its read receipt; the restore of s1 moves none.
		if want := []seenMark{{"mac", "s3", time.Time{}}}; len(logs) != 0 || !reflect.DeepEqual(seen, want) {
			t.Fatalf("logs %q, read receipts %+v", logs, seen)
		}
		if got := c.View("mac", "s1"); !reflect.DeepEqual(got, &proto.NativeArchive{State: Done}) {
			t.Fatalf("s1 %+v", got)
		}
	})
}

// Before the records are read, a machine's list starts the wishes made for that machine, which read them.
func TestListedBeforeTheReadStartsThatMachinesWishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		k1, k2 := archiveread.RuntimeListID("mac", "s1"), archiveread.RuntimeListID("box", "s2")
		c.book.intents = map[string]agentNativeArchive{
			k1: {MachineID: "mac", SessionID: "s1", Archived: true, State: Pending, wish: 1},
			k2: {MachineID: "box", SessionID: "s2", Archived: true, State: Pending, wish: 2},
		}
		c.Listed("mac")
		synctest.Wait()
		calls, logs, seen := h.got()
		if want := []nodeCall{archiveCall("mac", SessionArchive, "s1")}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls %+v", calls)
		}
		if want := []seenMark{{"mac", "s1", time.Time{}}}; len(logs) != 0 || !reflect.DeepEqual(seen, want) {
			t.Fatalf("logs %q, read receipts %+v", logs, seen)
		}
		// The read took both wishes in; box's waits for box's list.
		want := map[string]agentNativeArchive{
			k1: {MachineID: "mac", SessionID: "s1", Archived: true, State: Done, At: time.Now().UTC()},
			k2: {MachineID: "box", SessionID: "s2", Archived: true, State: Pending},
		}
		if got := stored(t, h); !reflect.DeepEqual(got, want) {
			t.Fatalf("stored %+v\nwant %+v", got, want)
		}
		if h.personaReads != 0 {
			t.Fatalf("Persona's records read %d times before the native ones", h.personaReads)
		}
	})
}

// Without a database the records are never read, and nothing is asked; a write the store refuses is logged.
func TestStoreFailuresAreLogged(t *testing.T) {
	c, h := newTest()
	h.store = nil
	key := archiveread.RuntimeListID("mac", "s1")
	c.book.intents = map[string]agentNativeArchive{key: {MachineID: "mac", SessionID: "s1", Archived: true, State: Pending, wish: 1}}
	if c.nativeArchiveOnce(t.Context(), key) {
		t.Fatal("another wish reported")
	}
	calls, logs, seen := h.got()
	if len(calls) != 0 || len(seen) != 0 || !reflect.DeepEqual(logs, []string{"native archive: no database"}) {
		t.Fatalf("without a database: calls %+v, logs %q, read receipts %+v", calls, logs, seen)
	}

	c, h = newTest()
	h.store.FailPuts(errors.New("disk full"))
	loaded(c, map[string]agentNativeArchive{key: {MachineID: "mac", SessionID: "s1", Archived: true, State: Pending, wish: 1}})
	c.nativeArchiveOnce(t.Context(), key)
	calls, logs, seen = h.got()
	if !reflect.DeepEqual(calls, []nodeCall{archiveCall("mac", SessionArchive, "s1")}) ||
		!reflect.DeepEqual(logs, []string{"save native archive: disk full"}) || !reflect.DeepEqual(seen, []seenMark{{"mac", "s1", time.Time{}}}) {
		t.Fatalf("a refused write: calls %+v, logs %q, read receipts %+v", calls, logs, seen)
	}
	if got, _ := record(c, key); got.State != Done {
		t.Fatalf("the answer is kept in memory: %+v", got)
	}
}

// Repeated native_archive_failed answers settle to Unsupported once nativeArchiveMaxFailedTries is reached, instead of
// polling the node every 30 minutes forever, and retry again only if the node later lists changed session evidence.
func TestNativeArchiveFailedCapsRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newTest()
		key := archiveread.RuntimeListID("mac", "s1")
		at := time.Now().UTC()
		row := proto.Session{MachineID: "mac", SessionID: "s1", SourceKind: "codex_history", UpdatedAt: at}
		h.list("mac", "s1", row)
		h.answer = func(nodeCall) (any, error) {
			return nil, &rpc.Error{Code: nativeArchiveFailed, Message: "Codex did not unarchive it: Error: failed to unarchive session"}
		}

		loaded(c, map[string]agentNativeArchive{
			key: {
				MachineID: "mac",
				SessionID: "s1",
				Archived:  false,
				State:     Pending,
				At:        at.Add(-time.Hour),
				Tries:     nativeArchiveMaxFailedTries - 2,
				wish:      1,
			},
		})

		// The (cap - 1)-th attempt still remains Pending for one final retry window.
		c.Listed("mac")
		synctest.Wait()
		if got, _ := record(c, key); got.State != Pending || got.Tries != nativeArchiveMaxFailedTries-1 {
			t.Fatalf("before cap: %+v", got)
		}

		// Advancing past nativeArchiveRetryMost triggers the cap-th failure and settles to Unsupported with Refusal.
		<-time.After(nativeArchiveRetryMost)
		c.Listed("mac")
		synctest.Wait()
		got, _ := record(c, key)
		if got.State != Unsupported || got.Tries != 0 || got.Refusal == nil || !got.Refusal.Listed {
			t.Fatalf("at cap: %+v", got)
		}

		// Further Listed events with the same metadata do not keep calling the node.
		<-time.After(2 * nativeArchiveRetryMost)
		c.Listed("mac")
		synctest.Wait()
		calls, _, _ := h.got()
		if len(calls) != 2 {
			t.Fatalf("calls after cap = %d, want 2: %+v", len(calls), calls)
		}

		// Updated rollout evidence clears the refusal and retries once.
		row.UpdatedAt = time.Now().UTC()
		h.list("mac", "s1", row)
		h.answer = func(nodeCall) (any, error) { return map[string]any{"native": Done, "via": "cli"}, nil }
		c.Listed("mac")
		synctest.Wait()
		if after, _ := record(c, key); after.State != Done || after.Archived {
			t.Fatalf("after refreshed row: %+v", after)
		}
	})
}
