//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	guardMachine = "server"
	guardSession = "session-guarded"
	otherSession = "session-other"
	guardSecret  = "AKIA-SECRET-VALUE token=do-not-print"
)

func newGuardFakeHub() *fakeHub {
	f := newFakeHub().withMachine()
	f.hello.Locale = string(i18n.En)
	f.known[guardSession] = true
	f.known[otherSession] = true
	return f
}

func guardPolicy(t *testing.T, deny ...string) DispatchGuard {
	t.Helper()
	return DispatchGuard{
		Enabled: true,
		Targets: []DispatchGuardTarget{{
			MachineID: guardMachine,
			SessionID: guardSession,
			Deny:      deny,
		}},
	}
}

func putGuard(t *testing.T, s *Service, g DispatchGuard) {
	t.Helper()
	if err := s.store().PutSetting(context.Background(), dispatchGuardSetting, g); err != nil {
		t.Fatal(err)
	}
}

// conversationNames are the names of a conversation's list when no guard narrows it: the global list without page,
// which only a conversation that writes dashboards gets (off in these tests, views/pages_tool.go).
func conversationNames(all []string) []string { // an owner's conversation also lists its own inbox_reconcile (#24371)
	return append(slices.DeleteFunc(slices.Clone(all), func(name string) bool { return name == views.PageToolName }), "inbox_reconcile")
}

func TestDispatchGuardRefusalAndToolNarrowing(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	all := guardNamesOf(s.Tools(context.Background()))
	for _, name := range dispatchGuardToolNames {
		if !slices.Contains(all, name) {
			t.Fatalf("global tool list is missing %q", name)
		}
	}
	putGuard(t, s, guardPolicy(t, dispatchGuardToolNames...))

	if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err == nil || err.Error() != dispatchGuardRefusalText {
		t.Fatalf("guarded task_plan: %v", err)
	}
	res := s.Tool(context.Background(), ToolCall{
		MachineID: guardMachine, SessionID: guardSession, Name: "agent_start",
		Arguments: []byte(`{"prompt":"` + guardSecret + `"}`),
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, dispatchGuardRefusalText) {
		t.Fatalf("guarded tool call: %+v", res)
	}
	text := res.Content[0].Text
	for _, hidden := range []string{guardSecret, guardMachine, guardSession, "agent_start", "task_plan"} {
		if strings.Contains(text, hidden) {
			t.Fatalf("refusal leaked %q: %q", hidden, text)
		}
	}

	visible := guardNamesOf(s.ToolsFor(context.Background(), guardMachine, guardSession))
	if len(visible) != len(conversationNames(all))-len(dispatchGuardToolNames) {
		t.Fatalf("narrowed tools %d, want %d", len(visible), len(conversationNames(all))-len(dispatchGuardToolNames))
	}
	for _, name := range dispatchGuardToolNames {
		if slices.Contains(visible, name) {
			t.Fatalf("target still lists guarded tool %q", name)
		}
	}
	if got := guardNamesOf(s.ToolsFor(context.Background(), guardMachine, otherSession)); !slices.Equal(got, conversationNames(all)) {
		t.Fatalf("another session's tool list changed")
	}
	if got := guardNamesOf(s.Tools(context.Background())); !slices.Equal(got, all) {
		t.Fatalf("the global tool list changed")
	}
}

func TestDispatchGuardDefaultsAndFallback(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	all := guardNamesOf(s.Tools(context.Background()))
	ctx := context.Background()

	checkOff := func(name string) {
		t.Helper()
		if err := s.guardRefusal(ctx, guardMachine, guardSession, "task_plan"); err != nil {
			t.Fatalf("%s: guard refused: %v", name, err)
		}
		if got := guardNamesOf(s.ToolsFor(ctx, guardMachine, guardSession)); !slices.Equal(got, conversationNames(all)) {
			t.Fatalf("%s: tool list narrowed", name)
		}
	}
	checkOff("no policy")

	g := guardPolicy(t, "task_plan")
	g.Enabled = false
	putGuard(t, s, g)
	checkOff("explicitly disabled")

	past := time.Now().Add(-time.Minute).UTC()
	expired := guardPolicy(t, "task_plan")
	expired.ExpiresAt = &past
	putGuard(t, s, expired)
	checkOff("expired policy")

	enabled := guardPolicy(t, "task_plan")
	putGuard(t, s, enabled)
	if err := s.guardRefusal(ctx, guardMachine, otherSession, "task_plan"); err != nil {
		t.Fatalf("another target was guarded: %v", err)
	}
	if err := s.guardRefusal(ctx, guardMachine, guardSession, "notify_user"); err != nil {
		t.Fatalf("a non-dispatch tool was guarded: %v", err)
	}
	if err := s.guardRefusal(ctx, guardMachine, guardSession, "task_plan"); err == nil {
		t.Fatal("an enabled target was not refused")
	}
}

func TestDispatchGuardFailsClosedOnReadError(t *testing.T) {
	f := newGuardFakeHub()
	down := false
	st := &memOver{memStore: &memStore{}}
	st.setting = func(ctx context.Context, key string, out any) (bool, error) {
		if down && key == dispatchGuardSetting {
			return false, errors.New("database credential failure must stay out of refusals")
		}
		return st.memStore.Setting(ctx, key, out)
	}
	s := newServiceOn(t, f, st)
	down = true

	err := s.guardRefusal(context.Background(), guardMachine, guardSession, "conversation_send")
	if err == nil || err.Error() != dispatchGuardRefusalText {
		t.Fatalf("read error: %v", err)
	}
	visible := guardNamesOf(s.ToolsFor(context.Background(), guardMachine, guardSession))
	for _, name := range dispatchGuardToolNames {
		if slices.Contains(visible, name) {
			t.Fatalf("dispatch tool %q stayed visible while the guard could not be read", name)
		}
	}
}

func TestDispatchGuardInvalidEnabledPolicyFailsClosed(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	putGuard(t, s, DispatchGuard{
		Enabled: true,
		Targets: []DispatchGuardTarget{{MachineID: guardMachine, SessionID: guardSession, Deny: []string{"not-a-tool"}}},
	})
	if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err == nil || err.Error() != dispatchGuardRefusalText {
		t.Fatalf("invalid enabled policy: %v", err)
	}
	visible := guardNamesOf(s.ToolsFor(context.Background(), guardMachine, guardSession))
	for _, name := range dispatchGuardToolNames {
		if slices.Contains(visible, name) {
			t.Fatalf("invalid enabled policy left %q visible", name)
		}
	}
}

func TestDispatchGuardRouteValidationAndFallback(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	expiry := time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339Nano)
	body := `{"dispatch_guard":{"enabled":true,"expires_at":"` + expiry + `","targets":[{"machine_id":"server","session_id":"session-1","deny":["task_plan"]}]}}`

	_, listChanged := s.mcpChanges.Snapshot()
	if w := serveAs(s, roleExtension, http.MethodPut, "/api/v1/assistant/dispatch-guard", body); w.Code != http.StatusOK {
		t.Fatalf("extension write: %d %s", w.Code, w.Body.String())
	}
	select {
	case <-listChanged:
	default:
		t.Fatal("the policy write did not invalidate existing MCP tool lists")
	}
	if s.guardRefusal(context.Background(), "server", "session-1", "task_plan") == nil {
		t.Fatal("the route did not activate the guard")
	}

	noExpiry := `{"dispatch_guard":{"enabled":true,"targets":[{"machine_id":"server","session_id":"session-1","deny":["task_plan"]}]}}`
	if w := serveAs(s, roleExtension, http.MethodPut, "/api/v1/assistant/dispatch-guard", noExpiry); w.Code != http.StatusBadRequest {
		t.Fatalf("extension policy without expiry: %d %s", w.Code, w.Body.String())
	}
	far := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339Nano)
	overHour := `{"dispatch_guard":{"enabled":true,"expires_at":"` + far + `","targets":[{"machine_id":"server","session_id":"session-1","deny":["task_plan"]}]}}`
	if w := serveAs(s, roleExtension, http.MethodPut, "/api/v1/assistant/dispatch-guard", overHour); w.Code != http.StatusBadRequest {
		t.Fatalf("extension expiry over the hour: %d %s", w.Code, w.Body.String())
	}
	if w := serveAs(s, "answer", http.MethodPut, "/api/v1/assistant/dispatch-guard", body); w.Code != http.StatusForbidden {
		t.Fatalf("answer role: %d %s", w.Code, w.Body.String())
	}
	if w := serveAs(s, roleFull, http.MethodPut, "/api/v1/assistant/dispatch-guard", noExpiry); w.Code != http.StatusOK {
		t.Fatalf("full credential without expiry: %d %s", w.Code, w.Body.String())
	}
	bad := `{"dispatch_guard":{"enabled":true,"targets":[{"machine_id":"server","session_id":"session-1","deny":["unknown_tool"]}]}}`
	if w := serveAs(s, roleFull, http.MethodPut, "/api/v1/assistant/dispatch-guard", bad); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown denied tool: %d %s", w.Code, w.Body.String())
	}
	clear := `{"dispatch_guard":{"enabled":false,"targets":[]}}`
	if w := serveAs(s, roleExtension, http.MethodPut, "/api/v1/assistant/dispatch-guard", clear); w.Code != http.StatusOK {
		t.Fatalf("extension clear: %d %s", w.Code, w.Body.String())
	}
	if w := serveAs(s, roleFull, http.MethodGet, "/api/v1/assistant/dispatch-guard", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"targets":[]`) {
		t.Fatalf("GET after clear: %d %s", w.Code, w.Body.String())
	}
}

func TestDispatchGuardNarrowsSessionMCPListOnlyForTarget(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	putGuard(t, s, guardPolicy(t, dispatchGuardToolNames...))
	ctx := context.Background()

	visible := guardNamesOf(s.sessionMCPTools(ctx, guardMachine, guardSession, true, false))
	for _, name := range dispatchGuardToolNames {
		if slices.Contains(visible, name) {
			t.Fatalf("actual MCP list still includes guarded tool %q", name)
		}
	}
	other := guardNamesOf(s.sessionMCPTools(ctx, guardMachine, otherSession, true, false))
	global := guardNamesOf(s.mcpTools(ctx, true))
	for _, name := range dispatchGuardToolNames {
		if !slices.Contains(other, name) || !slices.Contains(global, name) {
			t.Fatalf("untargeted MCP list lost %q", name)
		}
	}
	res := s.mcpCall(ctx, guardMachine, guardSession, "task_plan", json.RawMessage(`{}`), true)
	if !res.IsError || !strings.Contains(res.Content[0].Text, dispatchGuardRefusalText) {
		t.Fatalf("hidden tool was callable through mcpCall: %+v", res)
	}
}

func TestDispatchGuardUnauthorizedWriteLeavesStartUnchanged(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	start := func() string {
		t.Helper()
		if _, err := s.Start(context.Background(), StartParams{Text: "hello"}); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(f.lastSend(t))
		return string(raw)
	}
	before := start()
	body := `{"dispatch_guard":{"enabled":true,"targets":[{"machine_id":"server","session_id":"guarded","deny":["task_plan"]}]}}`
	if w := serveAs(s, "answer", http.MethodPut, "/api/v1/assistant/dispatch-guard", body); w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized write: %d %s", w.Code, w.Body.String())
	}
	after := start()
	if before != after {
		t.Fatalf("start params changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestDispatchGuardMalformedWritesKeepExistingPolicy(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	putGuard(t, s, guardPolicy(t, "task_plan"))
	st := s.store().(*memStore)
	beforePuts := st.Puts()
	_, changed := s.mcpChanges.Snapshot()
	bodies := []string{
		`{}`,
		`null`,
		`{"dispatch_guard":null}`,
		`{"dispatch_gurad":{"enabled":true}}`,
		`{"dispatch_guard":{"enabeld":true}}`,
		`{"dispatch_guard":{"enabled":true}}`,
		`{"dispatch_guard":{"enabled":true,"targets":null}}`,
		`{"dispatch_guard":{"enabled":true,"targets":[{"machine_id":"server","session_id":"session-guarded","deny":["task_plan"],"unknown":true}]}}`,
		`{"dispatch_guard":{"enabled":true,"targets":[]},"extra":true}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			w := serveAs(s, roleFull, http.MethodPut, "/api/v1/assistant/dispatch-guard", body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("malformed write returned %d %s", w.Code, w.Body.String())
			}
		})
	}
	if puts := st.Puts(); puts != beforePuts {
		t.Fatalf("malformed writes changed the store: puts %d -> %d", beforePuts, puts)
	}
	select {
	case <-changed:
		t.Fatal("a malformed write published a tool-list change")
	default:
	}
	if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err == nil {
		t.Fatal("a malformed write disabled the existing guard")
	}
}

func TestDispatchGuardDuplicateRawValuesKeepExistingPolicy(t *testing.T) {
	bodies := []string{
		`{"dispatch_guard":{"enabled":true,"unknown":1},"dispatch_guard":{"targets":[]}}`,
		`{"dispatch_guard":{"enabled":true,"targets":[{"unknown":1}],"targets":[]}}`,
		`{"dispatch_guard":{"enabled":true,"targets":null,"targets":[]}}`,
	}
	for _, role := range []string{roleFull, roleExtension} {
		for _, body := range bodies {
			t.Run(role+":"+body, func(t *testing.T) {
				f := newGuardFakeHub()
				s := newTestService(t, f)
				initial, _ := json.Marshal(guardPolicy(t, "task_plan"))
				w := serveAs(s, roleFull, http.MethodPut, dispatchGuardRoute, `{"dispatch_guard":`+string(initial)+`}`)
				if w.Code != http.StatusOK {
					t.Fatalf("activate: %d %s", w.Code, w.Body.String())
				}
				st := s.store().(*memStore)
				beforePuts, beforeRaw := st.PutsAndRaw(dispatchGuardSetting)
				_, changed := s.mcpChanges.Snapshot()
				w = serveAs(s, role, http.MethodPut, dispatchGuardRoute, body)
				if w.Code != http.StatusBadRequest {
					t.Fatalf("duplicate raw value returned %d %s", w.Code, w.Body.String())
				}
				puts, raw := st.PutsAndRaw(dispatchGuardSetting)
				if puts != beforePuts || string(raw) != string(beforeRaw) {
					t.Fatal("duplicate raw value mutated storage")
				}
				select {
				case <-changed:
					t.Fatal("duplicate raw value notified discovery")
				default:
				}
				if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err == nil {
					t.Fatal("duplicate raw value disabled the existing guard")
				}
			})
		}
	}
}

func TestDispatchGuardEnabledEmptyTargetsClears(t *testing.T) {
	for _, role := range []string{roleFull, roleExtension} {
		t.Run(role, func(t *testing.T) {
			f := newGuardFakeHub()
			s := newTestService(t, f)
			putGuard(t, s, guardPolicy(t, "task_plan"))
			_, changed := s.mcpChanges.Snapshot()
			body := `{"dispatch_guard":{"enabled":true,"targets":[]}}`
			w := serveAs(s, role, http.MethodPut, "/api/v1/assistant/dispatch-guard", body)
			if w.Code != http.StatusOK {
				t.Fatalf("enabled empty targets: %d %s", w.Code, w.Body.String())
			}
			var out struct {
				Guard DispatchGuard `json:"dispatch_guard"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Guard.Enabled || out.Guard.ExpiresAt != nil || len(out.Guard.Targets) != 0 {
				t.Fatalf("clear was not normalized: %+v", out.Guard)
			}
			select {
			case <-changed:
			default:
				t.Fatal("clear did not publish a tool-list change")
			}
			if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err != nil {
				t.Fatalf("the cleared guard still refuses: %v", err)
			}
		})
	}
}

func TestDispatchGuardValidationResponseLanguage(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			s := newTestService(t, newGuardFakeHub())
			r := httptest.NewRequest(http.MethodPut, dispatchGuardRoute, strings.NewReader(`{"dispatch_guard":null}`))
			r.Header.Set(RoleHeader, roleFull)
			r.Header.Set("Accept-Language", string(lang))
			w := guardLangWriter{ResponseRecorder: httptest.NewRecorder(), lang: lang}
			s.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d", w.Code)
			}
			want := i18n.T(lang, "assistant-dispatch_guard.required")
			if !strings.Contains(w.Body.String(), want) {
				t.Fatalf("localized response %q does not contain %q", w.Body.String(), want)
			}
		})
	}
}

func guardHeartbeatEvents(t *testing.T) chan string {
	t.Helper()
	events := make(chan string, 4)
	previousEvent := mcpToolsWatchEvent
	mcpToolsWatchEvent = func(event string) { events <- event }
	heartbeat := mcpToolsHeartbeat
	mcpToolsHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() {
		mcpToolsWatchEvent = previousEvent
		mcpToolsHeartbeat = heartbeat
	})
	return events
}

func TestDispatchGuardNaturalExpiryUpdatesRevisionAwareList(t *testing.T) {
	f := newGuardFakeHub()
	s := newTestService(t, f)
	full := s.sessionMCPTools(context.Background(), guardMachine, guardSession, true, false)
	now := time.Now().UTC()
	advance := make(chan time.Time, 1)
	var current atomic.Value
	current.Store(now)
	originalNow := dispatchGuardNow
	dispatchGuardNow = func() time.Time {
		select {
		case next := <-advance:
			current.Store(next)
			return next
		default:
			return current.Load().(time.Time)
		}
	}
	t.Cleanup(func() { dispatchGuardNow = originalNow })
	expires := now.Add(time.Minute)
	g := guardPolicy(t, "task_plan")
	g.ExpiresAt = &expires
	putGuard(t, s, g)

	before, revision := discoveryTools(t, s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, ""))
	if slices.Contains(guardNamesOf(before), "task_plan") {
		t.Fatal("the enabled guard did not narrow the initial list")
	}
	events := guardHeartbeatEvents(t)
	watch := make(chan map[string]any, 1)
	go func() {
		watch <- s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, revision)
	}()
	requireWatchEvent(t, events, "wait")
	advance <- now.Add(2 * time.Minute)
	requireWatchEvent(t, events, "heartbeat")
	after, nextRevision := discoveryTools(t, <-watch)
	if nextRevision == revision {
		t.Fatal("natural expiry did not change the discovery revision")
	}
	if !reflect.DeepEqual(full, after) {
		t.Fatalf("expiry did not restore the complete original set: got %d tools, want %d", len(after), len(full))
	}
}

func TestDispatchGuardReadRecoveryUpdatesRevisionAwareList(t *testing.T) {
	f := newGuardFakeHub()
	var down atomic.Bool
	st := &memOver{memStore: &memStore{}}
	st.setting = func(ctx context.Context, key string, out any) (bool, error) {
		if key == dispatchGuardSetting && down.Load() {
			return false, errors.New("temporary guard read failure")
		}
		return st.memStore.Setting(ctx, key, out)
	}
	s := newServiceOn(t, f, st)
	full := s.sessionMCPTools(context.Background(), guardMachine, guardSession, true, false)
	down.Store(true)
	_, revision := discoveryTools(t, s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, ""))
	events := guardHeartbeatEvents(t)
	watch := make(chan map[string]any, 1)
	go func() {
		watch <- s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, revision)
	}()
	requireWatchEvent(t, events, "wait")
	down.Store(false)
	requireWatchEvent(t, events, "heartbeat")
	after, nextRevision := discoveryTools(t, <-watch)
	if nextRevision == revision {
		t.Fatal("read recovery did not change the discovery revision")
	}
	if !reflect.DeepEqual(full, after) {
		t.Fatalf("read recovery did not restore the complete original set: got %d tools, want %d", len(after), len(full))
	}
}

func TestDispatchGuardSecondReadFailureRecoversWholeSet(t *testing.T) {
	var reads atomic.Int32
	st := &memOver{memStore: &memStore{}}
	st.setting = func(ctx context.Context, key string, out any) (bool, error) {
		if key == dispatchGuardSetting && reads.Add(1) == 2 {
			return false, errors.New("one-read outage after a healthy admission read")
		}
		return st.memStore.Setting(ctx, key, out)
	}
	s := newServiceOn(t, newGuardFakeHub(), st)
	full := s.sessionMCPTools(context.Background(), guardMachine, guardSession, true, false)
	reads.Store(0)
	before, revision := discoveryTools(t, s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, ""))
	if slices.Contains(guardNamesOf(before), "task_plan") {
		t.Fatal("the one-read outage did not narrow the initial list")
	}
	if got := reads.Load(); got != 2 {
		t.Fatalf("initial response sampled guard %d times, want 2", got)
	}
	after, nextRevision := discoveryTools(t, s.sessionMCPToolsSince(context.Background(), guardMachine, guardSession, true, false, revision))
	if nextRevision == revision {
		t.Fatal("the failed decision remained bound to the recovered list")
	}
	if !reflect.DeepEqual(full, after) {
		t.Fatalf("recovery did not restore the complete original set: got %d tools, want %d", len(after), len(full))
	}
}

// putGuardRelayed sends a write through the relayed HTTP carrier the hub uses, not a header-only recorder.
func putGuardRelayed(t *testing.T, s *Service, role, body string) assistantwire.HTTPResponse {
	t.Helper()
	out, err := serveHTTP(context.Background(), s, assistantwire.HTTPRequest{
		Method: http.MethodPut,
		Path:   dispatchGuardRoute,
		Body:   []byte(body),
		Header: map[string][]string{RoleHeader: {role}, "Accept-Language": {"en"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// encoding/json matches struct fields case-insensitively, so a differently cased key is another occurrence of the
// same field. Every such alias must be refused before decoding can let it replace an earlier malformed occurrence.
func TestDispatchGuardCaseAliasesKeepExistingPolicy(t *testing.T) {
	valid := `{"machine_id":"server","session_id":"session-guarded","deny":["task_plan"]}`
	cases := []struct{ name, body string }{
		{"wrapper-valid-then-clear", `{"dispatch_guard":{"enabled":true,"targets":[` + valid + `]},"DISPATCH_GUARD":{"targets":[]}}`},
		{"wrapper-unknown-then-clear", `{"dispatch_guard":{"enabled":true,"unknown":1},"DISPATCH_GUARD":{"targets":[]}}`},
		{"targets-unknown-then-clear", `{"dispatch_guard":{"enabled":true,"targets":[{"unknown":1}],"TARGETS":[]}}`},
		{"targets-null-then-clear", `{"dispatch_guard":{"enabled":true,"targets":null,"TARGETS":[]}}`},
		{"enabled-true-then-false", `{"dispatch_guard":{"enabled":true,"ENABLED":false,"targets":[` + valid + `]}}`},
		{"noncanonical-wrapper", `{"DISPATCH_GUARD":{"targets":[]}}`},
		{"mixed-case-wrapper", `{"Dispatch_Guard":{"enabled":false}}`},
		{"noncanonical-enabled", `{"dispatch_guard":{"Enabled":false}}`},
		{"noncanonical-targets", `{"dispatch_guard":{"enabled":true,"Targets":[]}}`},
		{"noncanonical-expiry", `{"dispatch_guard":{"enabled":true,"EXPIRES_AT":"2999-01-01T00:00:00Z","targets":[` + valid + `]}}`},
		{"noncanonical-target-field", `{"dispatch_guard":{"enabled":true,"targets":[{"MACHINE_ID":"server","session_id":"session-guarded","deny":[]}]}}`},
		{"target-field-then-alias", `{"dispatch_guard":{"enabled":true,"targets":[{"machine_id":"server","session_id":"session-guarded","deny":["task_plan"],"DENY":[]}]}}`},
	}
	for _, role := range []string{roleFull, roleExtension} {
		for _, c := range cases {
			t.Run(role+"/"+c.name, func(t *testing.T) {
				s := newTestService(t, newGuardFakeHub())
				putGuard(t, s, guardPolicy(t, "task_plan"))
				st := s.store().(*memStore)
				beforePuts, beforeRaw := st.PutsAndRaw(dispatchGuardSetting)
				_, changed := s.mcpChanges.Snapshot()
				out := putGuardRelayed(t, s, role, c.body)
				if out.Status != http.StatusBadRequest {
					t.Fatalf("aliased write returned %d %s", out.Status, out.Body)
				}
				var response struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(out.Body, &response); err != nil {
					t.Fatal(err)
				}
				if want := i18n.T(i18n.En, "assistant-dispatch_guard.invalid_json"); response.Error != want {
					t.Fatalf("error %q, want %q", response.Error, want)
				}
				puts, raw := st.PutsAndRaw(dispatchGuardSetting)
				if puts != beforePuts || string(raw) != string(beforeRaw) {
					t.Fatalf("aliased write mutated storage: puts %d -> %d", beforePuts, puts)
				}
				select {
				case <-changed:
					t.Fatal("aliased write notified discovery")
				default:
				}
				if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err == nil {
					t.Fatal("aliased write disabled the existing guard")
				}
			})
		}
		// The canonical spelling of the same clear is still accepted over the same carrier.
		t.Run(role+"/canonical-clear", func(t *testing.T) {
			s := newTestService(t, newGuardFakeHub())
			putGuard(t, s, guardPolicy(t, "task_plan"))
			out := putGuardRelayed(t, s, role, `{"dispatch_guard":{"enabled":true,"targets":[]}}`)
			if out.Status != http.StatusOK {
				t.Fatalf("canonical clear returned %d %s", out.Status, out.Body)
			}
			if err := s.guardRefusal(context.Background(), guardMachine, guardSession, "task_plan"); err != nil {
				t.Fatalf("the canonical clear left the guard refusing: %v", err)
			}
		})
	}
}
