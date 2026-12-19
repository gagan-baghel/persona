package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestActivityReadScopeMatrix(t *testing.T) {
	hub := newTestManager(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var calls int
	var reader string
	hub.opts.Assistant = func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		calls++
		var envelope assistantwire.AssistantExtensionRead
		if method != assistantwire.MethodAssistantExtensionRead || json.Unmarshal(raw, &envelope) != nil || envelope.Extension != reader || envelope.Method != assistantwire.MethodActivityRead {
			t.Fatalf("wrong authenticated envelope %s %s", method, raw)
		}
		return nil, &rpc.Error{Code: extension.CodeUnknownMethod, Message: "old assistant"}
	}
	for index, granted := range wire.ActivityReadParamsSelectors {
		reader = fmt.Sprintf("example-reader-%d", index)
		scope := extension.ScopeActivityReadPrefix + string(granted)
		spec := kbExtensionSpec(t, hub, reader, extension.Permissions{Hub: []string{scope}})
		for _, requested := range wire.ActivityReadParamsSelectors {
			params, err := json.Marshal(wire.ActivityReadParams{Selector: requested, From: day, To: day.AddDate(0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			before, want := calls, extension.CodePermissionDenied
			if requested == granted {
				want = extension.CodeUnknownMethod
				before++
			}
			_, err = spec.Handle(ctx, assistantwire.MethodActivityRead, params)
			var coded *rpc.Error
			if !errors.As(err, &coded) || coded.Code != want || calls != before {
				t.Fatalf("%s requested %s: %v, calls %d want %d", scope, requested, err, calls, before)
			}
		}
	}
	for index, grant := range []extension.Permissions{{HubAPI: true}, {Hub: []string{extension.ScopeKBRead, extension.ScopeAssistantRead, extension.ScopeAgentsRead}}} {
		spec := kbExtensionSpec(t, hub, fmt.Sprintf("example-broad-%d", index), grant)
		_, err := spec.Handle(ctx, assistantwire.MethodActivityRead, json.RawMessage(`{"selector":"owner_words","from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"}`))
		var coded *rpc.Error
		if !errors.As(err, &coded) || coded.Code != extension.CodePermissionDenied {
			t.Fatalf("broad grant: %v", err)
		}
	}
}

func TestActivityReadPreservesEmptyAndCodedErrors(t *testing.T) {
	hub := newTestManager(t)
	spec := kbExtensionSpec(t, hub, "example-activity", extension.Permissions{Hub: []string{extension.ScopeActivityChatDays}})
	params := json.RawMessage(`{"selector":"chat_days","from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"}`)
	empty := json.RawMessage(`{"selector":"chat_days","days":[],"truncated":false}`)
	for _, code := range []string{"", assistantwire.CodeKBDisabled, assistantwire.CodeKBUnavailable} {
		hub.opts.Assistant = func(_ context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
			var envelope assistantwire.AssistantExtensionRead
			if json.Unmarshal(raw, &envelope) != nil || string(envelope.Params) != string(params) {
				t.Fatalf("activity selector or window changed: %s", raw)
			}
			if code != "" {
				return nil, &rpc.Error{Code: code, Message: "no archive"}
			}
			return empty, nil
		}
		out, err := spec.Handle(t.Context(), assistantwire.MethodActivityRead, params)
		if code == "" {
			raw, ok := out.(json.RawMessage)
			if err != nil || !ok || string(raw) != string(empty) {
				t.Fatalf("empty archive: %s, %v", raw, err)
			}
			continue
		}
		var coded *rpc.Error
		if !errors.As(err, &coded) || coded.Code != code {
			t.Fatalf("want %s, got %v", code, err)
		}
	}
}

func TestActivityReadRetiredRuntime(t *testing.T) {
	hub := newTestManager(t)
	const id = "example-activity"
	spec := kbExtensionSpec(t, hub, id, extension.Permissions{Hub: []string{extension.ScopeActivityOwnerWords}})
	var calls int
	hub.opts.Assistant = func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		calls++
		hub.extensions.reg.Get(id).Record.UpdatedAt = time.Now()
		return json.RawMessage(`{"selector":"owner_words","words":[],"truncated":false}`), nil
	}
	const bounds = `,"from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"}`
	for _, body := range []string{`{"selector":"raw"`, `{"selector":"owner_words","query":"*"`, `{"selector":"owner_words","extension":"other"`} {
		_, err := spec.Handle(context.Background(), assistantwire.MethodActivityRead, json.RawMessage(body+bounds))
		var coded *rpc.Error
		if !errors.As(err, &coded) || coded.Code != bus.CodeInvalidParams {
			t.Fatalf("%s: %v", body, err)
		}
	}
	for range 2 {
		out, err := spec.Handle(context.Background(), assistantwire.MethodActivityRead, json.RawMessage(`{"selector":"owner_words"`+bounds))
		var coded *rpc.Error
		if out != nil || !errors.As(err, &coded) || coded.Code != extension.CodePermissionDenied || calls != 1 {
			t.Fatalf("retired during or before read: %v %v, calls %d", out, err, calls)
		}
	}
}

// assistant.conversations / assistant.messages (extension_assistant_read.go, #1288): only with assistant.read as
// granted (or the legacy full grant, as for kb.read), forwarded to the manager in assistant.extension_read, which names
// the extension.
func TestExtensionAssistantReadNeedsItsGrant(t *testing.T) {
	h := newTestManager(t)
	granted := kbExtensionSpec(t, h, "example-reader", extension.Permissions{Hub: []string{extension.ScopeAssistantRead}})
	kbOnly := kbExtensionSpec(t, h, "example-kb", extension.Permissions{Hub: []string{extension.ScopeKBRead}})
	askOnly := kbExtensionSpec(t, h, "example-ask", extension.Permissions{Hub: []string{extension.ScopeAssistantAsk}})
	entriesOnly := kbExtensionSpec(t, h, "example-entries-only", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesRead}})
	memoryOnly := kbExtensionSpec(t, h, "example-memory-only", extension.Permissions{Hub: []string{extension.ScopeAssistantMemoryRead}})
	full := kbExtensionSpec(t, h, "example-full", extension.Permissions{HubAPI: true})
	var mu sync.Mutex
	var asked []string
	var got []string
	const reply = `{"messages":[],"future_field": {"count":9007199254740993}}`
	h.opts.Assistant = func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, method)
		got = append(got, string(params))
		return json.RawMessage(reply), nil
	}
	params := json.RawMessage(`{"id":"c1","limit":5}`)
	for name, spec := range map[string]func(context.Context, string, json.RawMessage) (any, error){
		"kb.read": kbOnly.Handle, "assistant.ask": askOnly.Handle,
		"assistant.entries.read": entriesOnly.Handle, "assistant.memory.read": memoryOnly.Handle,
	} {
		for _, method := range []string{assistantwire.MethodAssistantConversations, assistantwire.MethodAssistantMessages, assistantwire.MethodAssistantSessionPlaces} {
			_, err := spec(context.Background(), method, params)
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied || !strings.Contains(string(re.Data), `"assistant.read"`) {
				t.Fatalf("%s %s: %v", name, method, err)
			}
		}
	}
	if len(asked) != 0 {
		t.Fatalf("a denied call reached the manager: %v", asked)
	}
	for _, spec := range []func(context.Context, string, json.RawMessage) (any, error){granted.Handle, full.Handle} {
		out, err := spec(context.Background(), assistantwire.MethodAssistantMessages, params)
		if raw, ok := out.(json.RawMessage); err != nil || !ok || string(raw) != reply {
			t.Fatalf("extension received %T %s (%v), want %s", out, raw, err, reply)
		}
	}
	// The manager is told which extension reads (#13246): what it is shown follows that extension's trust and grants.
	placesParams := json.RawMessage(`{"ids":["c1"]}`)
	if _, err := granted.Handle(context.Background(), assistantwire.MethodAssistantSessionPlaces, placesParams); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 3 || asked[0] != assistantwire.MethodAssistantExtensionRead ||
		got[0] != `{"extension":"example-reader","method":"assistant.messages","params":{"id":"c1","limit":5}}` ||
		got[2] != `{"extension":"example-reader","method":"assistant.session_places","params":{"ids":["c1"]}}` {
		t.Fatalf("the manager got %v %v", asked, got)
	}
	h.extensions.reg.Get("example-reader").Record.Enabled = false
	if _, err := granted.Handle(context.Background(), assistantwire.MethodAssistantConversations, params); err == nil {
		t.Fatal("a switched-off extension still reads")
	}
}

// assistant.memory: only with assistant.memory.read (assistant.read does not include it), forwarded naming the
// extension.
func TestExtensionAssistantMemoryNeedsItsGrant(t *testing.T) {
	h := newTestManager(t)
	granted := kbExtensionSpec(t, h, "example-memory", extension.Permissions{Hub: []string{extension.ScopeAssistantMemoryRead}})
	reader := kbExtensionSpec(t, h, "example-reader", extension.Permissions{Hub: []string{extension.ScopeAssistantRead, extension.ScopeKBRead}})
	var asked []string
	h.opts.Assistant = func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		asked = append(asked, method+" "+string(params))
		return json.RawMessage(`{"entries":[]}`), nil
	}
	params := json.RawMessage(`{"include_content":true}`)
	_, err := reader.Handle(context.Background(), assistantwire.MethodAssistantMemory, params)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied || !strings.Contains(string(re.Data), `"assistant.memory.read"`) {
		t.Fatalf("assistant.read alone: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("a denied call reached the manager: %v", asked)
	}
	if _, err := granted.Handle(context.Background(), assistantwire.MethodAssistantMemory, params); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != `assistant.extension_read {"extension":"example-memory","method":"assistant.memory","params":{"include_content":true}}` {
		t.Fatalf("the manager got %v", asked)
	}
	// The memory grant opens no conversation.
	if _, err := granted.Handle(context.Background(), assistantwire.MethodAssistantMessages, json.RawMessage(`{"id":"c1"}`)); !errors.As(err, &re) || re.Code != extension.CodePermissionDenied {
		t.Fatalf("assistant.messages with the memory grant: %v", err)
	}
}

// An assistant from before assistant.extension_read answers "unknown method": the plain method is asked, as a third
// party's read with no grant.
func TestExtensionAssistantReadFallsBackForAnOlderAssistant(t *testing.T) {
	h := newTestManager(t)
	granted := kbExtensionSpec(t, h, "example-reader", extension.Permissions{Hub: []string{extension.ScopeAssistantRead}})
	var asked []string
	const reply = `{"items":[],"total":0,"future":true}`
	h.opts.Assistant = func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		asked = append(asked, method+" "+string(params))
		if method == assistantwire.MethodAssistantExtensionRead {
			return nil, fmt.Errorf("assistant bridge: %w", &rpc.Error{Code: extension.CodeUnknownMethod, Message: "unknown method " + method})
		}
		return json.RawMessage(reply), nil
	}
	params := json.RawMessage(`{"since":"2026-01-02T00:00:00Z"}`)
	out, err := granted.Handle(context.Background(), assistantwire.MethodAssistantConversations, params)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := json.Marshal(out); err != nil || string(raw) != reply {
		t.Fatalf("legacy reply: %s, %v", raw, err)
	}
	wantFirst := `assistant.extension_read {"extension":"example-reader","method":"assistant.conversations","params":` + string(params) + `}`
	if len(asked) != 2 || asked[0] != wantFirst || asked[1] != "assistant.conversations "+string(params) {
		t.Fatalf("the manager got %v", asked)
	}
}

func TestExtensionAssistantReadReturnsAssistantDenial(t *testing.T) {
	h := newTestManager(t)
	granted := kbExtensionSpec(t, h, "example-reader", extension.Permissions{Hub: []string{extension.ScopeAssistantRead}})
	denied := &rpc.Error{Code: extension.CodePermissionDenied, Message: "read denied"}
	h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method != assistantwire.MethodAssistantExtensionRead {
			t.Fatalf("assistant denial led to a call to %q", method)
		}
		return nil, denied
	}
	if _, err := granted.Handle(context.Background(), assistantwire.MethodAssistantMessages, json.RawMessage(`{"id":"c1"}`)); err != denied {
		t.Fatalf("assistant denial = %v, want %v", err, denied)
	}
}

func TestExtensionEntriesNeedTheirOwnGrant(t *testing.T) {
	h := newTestManager(t)
	granted := kbExtensionSpec(t, h, "example-entries", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesRead}})
	memory := kbExtensionSpec(t, h, "example-memory", extension.Permissions{Hub: []string{extension.ScopeAssistantMemoryRead, extension.ScopeAssistantRead}})
	const params = `{"after":"example","by":"user","future_filter":true}`
	const reply = `{"entries":[],"after":"example","has_more":false,"future_field":{"count":9007199254740993}}`
	calls := 0
	h.opts.Assistant = func(ctx context.Context, method string, p json.RawMessage) (json.RawMessage, error) {
		calls++
		if reader := assistantwire.EntriesReader(ctx); reader != "example-entries" || method != assistantwire.MethodAssistantEntriesList || string(p) != params {
			t.Fatalf("forwarded %s %s for %q", method, p, reader)
		}
		return json.RawMessage(reply), nil
	}
	p := json.RawMessage(params)
	_, err := memory.Handle(context.Background(), assistantwire.MethodAssistantEntriesList, p)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied || !strings.Contains(string(re.Data), `"assistant.entries.read"`) || calls != 0 {
		t.Fatalf("denied: %v calls=%d", err, calls)
	}
	out, err := granted.Handle(context.Background(), assistantwire.MethodAssistantEntriesList, p)
	if err != nil || calls != 1 {
		t.Fatalf("granted: %v calls=%d", err, calls)
	}
	if raw, err := json.Marshal(out); err != nil || string(raw) != reply {
		t.Fatalf("forwarded reply = %s, %v, want %s", raw, err, reply)
	}
}

func TestEntriesHTTPTokenDoesNotCacheARevokedGrant(t *testing.T) {
	h := newTestManager(t)
	kbExtensionSpec(t, h, "example-entries", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesRead}})
	tok := h.extTokens.issue("example-entries", "Example", []string{extension.ScopeAssistantEntriesRead})
	request := extwire.Authorize{Hash: hashToken(tok), Pattern: "GET /api/v1/assistant/entries", Method: "GET", Path: "/api/v1/assistant/entries"}
	if out := h.authorize(request); !out.OK || out.Extension != "example-entries" {
		t.Fatalf("approved: %+v", out)
	}
	if err := h.extensions.reg.SetEnabled(context.Background(), "example-entries", false, "test"); err != nil {
		t.Fatal(err)
	}
	if out := h.authorize(request); out.OK {
		t.Fatalf("unchanged credential survived revoke: %+v", out)
	}
}
