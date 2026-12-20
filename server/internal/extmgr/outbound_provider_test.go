package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

type outboundCallRecord struct {
	method string
	params json.RawMessage
}

type scriptedOutboundCaller struct {
	mu      sync.Mutex
	calls   []outboundCallRecord
	prepare json.RawMessage
	observe json.RawMessage
	callErr error
}

func (c *scriptedOutboundCaller) Call(_ context.Context, method string, params, out any) error {
	raw, _ := json.Marshal(params)
	c.mu.Lock()
	c.calls = append(c.calls, outboundCallRecord{method: method, params: raw})
	callErr := c.callErr
	prepare := c.prepare
	observe := c.observe
	c.mu.Unlock()
	if callErr != nil {
		return callErr
	}
	dst, ok := out.(*json.RawMessage)
	if !ok {
		return errors.New("test caller: out is not *json.RawMessage")
	}
	switch method {
	case "outbound.prepare":
		*dst = append(json.RawMessage(nil), prepare...)
	case "outbound.observe":
		*dst = append(json.RawMessage(nil), observe...)
	}
	return nil
}

func (c *scriptedOutboundCaller) snapshot() []outboundCallRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]outboundCallRecord(nil), c.calls...)
}

func sampleOutboundHookRequest() outboundhookwire.PrepareRequest {
	return outboundhookwire.PrepareRequest{
		Surface:        outboundhookwire.SurfaceMessage,
		Purpose:        outboundhookwire.PurposeInform,
		Channel:        outboundhookwire.ChannelIM,
		Origin:         outboundhookwire.OriginMain,
		Audience:       outboundhookwire.AudienceEngineer,
		PrivacyScope:   outboundhookwire.PrivacyInternalWorkspace,
		Text:           "Hello world",
		Ask:            "Soften it",
		Lang:           "en",
		RecipientCount: 3,
		IsGroup:        true,
		Slots: []outboundhookwire.SlotMeta{{
			ID: "slot-1", Kind: outboundhookwire.SlotKindMention, Label: "Alex",
		}},
		AnnotationsIn: []outboundhookwire.Annotation{{
			Code: "known", Severity: outboundhookwire.SeverityInfo, Message: "already noted",
		}},
	}
}

func TestOutboundProviderPrepareMapsRequestAndResult(t *testing.T) {
	caller := &scriptedOutboundCaller{prepare: json.RawMessage(`{
		"text":"Hi there",
		"annotations":[{"code":"tone","severity":"soft","message":"warmer"}],
		"guard_codes":["guard.one"],"model":"model-x"}`)}
	p := &outboundProvider{id: "outbound-style", caller: caller}
	if p.ID() != "outbound-style" {
		t.Fatalf("ID = %q", p.ID())
	}

	res, err := p.Prepare(context.Background(), sampleOutboundHookRequest())
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Hi there" || res.Model != "model-x" || len(res.GuardCodes) != 1 || res.GuardCodes[0] != "guard.one" {
		t.Fatalf("mapped result: %+v", res)
	}
	if len(res.Annotations) != 1 || res.Annotations[0].Code != "tone" ||
		res.Annotations[0].Severity != outboundhookwire.SeveritySoft || res.Annotations[0].Message != "warmer" {
		t.Fatalf("annotations not mapped: %+v", res.Annotations)
	}

	calls := caller.snapshot()
	if len(calls) != 1 || calls[0].method != "outbound.prepare" {
		t.Fatalf("calls = %+v", calls)
	}
	var params map[string]any
	if err := json.Unmarshal(calls[0].params, &params); err != nil {
		t.Fatal(err)
	}
	if params["surface"] != "message" || params["purpose"] != "inform" || params["is_group"] != true ||
		params["recipient_count"] != float64(3) || params["lang"] != "en" {
		t.Fatalf("request params not mapped: %v", params)
	}
	slots, _ := params["slots"].([]any)
	if len(slots) != 1 {
		t.Fatalf("slots = %v", params["slots"])
	}
	slot := slots[0].(map[string]any)
	if slot["id"] != "slot-1" || slot["kind"] != "mention" || slot["label"] != "Alex" {
		t.Fatalf("slot not mapped: %v", slot)
	}
}

func TestOutboundProviderPrepareRejectsOutOfContractResult(t *testing.T) {
	cases := []struct {
		name   string
		result string
	}{
		{"bad severity", `{"annotations":[{"code":"x","severity":"blocking","message":"no"}]}`},
		{"too many annotations", `{"annotations":[` + repeatAnnotation(65) + `]}`},
		{"text too long", `{"text":"` + repeatChar(100001) + `"}`},
		{"unknown field", `{"text":"ok","extra":1}`},
		{"malformed json", `{not json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caller := &scriptedOutboundCaller{prepare: json.RawMessage(tc.result)}
			p := &outboundProvider{id: "bad", caller: caller}
			if _, err := p.Prepare(context.Background(), sampleOutboundHookRequest()); err == nil {
				t.Fatal("expected an out-of-contract result to be rejected so the dispatcher fails open")
			}
		})
	}
}

func TestOutboundProviderPreparePropagatesCallError(t *testing.T) {
	caller := &scriptedOutboundCaller{callErr: errors.New("process gone")}
	p := &outboundProvider{id: "dead", caller: caller}
	if _, err := p.Prepare(context.Background(), sampleOutboundHookRequest()); err == nil {
		t.Fatal("expected the call error to propagate")
	}
}

func TestOutboundProviderObserveMapsEvent(t *testing.T) {
	caller := &scriptedOutboundCaller{}
	p := &outboundProvider{id: "outbound-style", caller: caller}
	ts := time.Unix(1700000000, 0).UTC()
	err := p.Observe(context.Background(), outboundhookwire.ObserveEvent{
		Surface:     outboundhookwire.SurfaceDocument,
		Kind:        outboundhookwire.ObserveDocWrite,
		Channel:     outboundhookwire.ChannelDocument,
		AccountHash: "hash-1",
		DocRef:      "doc-2",
		Timestamp:   ts,
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := caller.snapshot()
	if len(calls) != 1 || calls[0].method != "outbound.observe" {
		t.Fatalf("calls = %+v", calls)
	}
	var params map[string]any
	if err := json.Unmarshal(calls[0].params, &params); err != nil {
		t.Fatal(err)
	}
	if params["surface"] != "document" || params["kind"] != "doc_write" || params["doc_ref"] != "doc-2" ||
		params["account_hash"] != "hash-1" || params["channel"] != "doc" {
		t.Fatalf("observe params not mapped: %v", params)
	}
	if params["timestamp"] != ts.Format(time.RFC3339Nano) {
		// The generated wire uses time.Time RFC3339; compare the parsed instant.
		got, _ := time.Parse(time.RFC3339, params["timestamp"].(string))
		if !got.Equal(ts) {
			t.Fatalf("timestamp = %v, want %v", params["timestamp"], ts)
		}
	}
}

func TestOutboundProvidersEmptyWithoutRunningProcess(t *testing.T) {
	// A registered extension that declares outbound but has no running process
	// must not produce a provider: the dispatcher must only call live programs.
	h := newTestManager(t)
	if h.extensions == nil {
		h.extensions = newExtensions(t.TempDir(), nil, t.Logf)
		h.extensions.h = h
	}
	raw := fmt.Sprintf(`{"manifest_version":1,"id":"outbound-idle","name":"Idle Outbound","version":"1.0.0",
		"engines":{"extension_protocol":1},
		"runtime":{"command":{%q:"bin/unused"},"http":true},
		"activation_events":["on_startup"],
		"contributes":{"outbound":[{"id":"outbound-idle","surfaces":["message"]}]}}`, runtime.GOOS+"-"+runtime.GOARCH)
	m, err := extension.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.AddBuiltin(m, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	if got := h.extensions.outboundProviders(); len(got) != 0 {
		t.Fatalf("expected no providers while the process is not running, got %d", len(got))
	}
}

func TestOutboundContributorsListsInstalledSurfacesWithoutLiveness(t *testing.T) {
	// OutboundContributors is the generic installed-extension discovery Core
	// uses for the mode bridge in trimmed builds. It must include an enabled
	// extension even with no live process, report its declared surfaces, and
	// exclude disabled extensions and extensions without an outbound point.
	h := newTestManager(t)
	if h.extensions == nil {
		h.extensions = newExtensions(t.TempDir(), nil, t.Logf)
		h.extensions.h = h
	}
	add := func(id, contributesJSON string, enabled bool) {
		configuration := ""
		if strings.Contains(contributesJSON, "agent_filters") {
			configuration = `,"configuration":{"type":"object","properties":{"hide_agents":{"type":"boolean","default":true}}}`
		}
		raw := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":%q,"version":"1.0.0",
			"engines":{"extension_protocol":1},
			"runtime":{"command":{%q:"bin/unused"},"http":true},
			"activation_events":["on_startup"]%s,"contributes":{%s}}`,
			id, id, runtime.GOOS+"-"+runtime.GOARCH, configuration, contributesJSON)
		m, err := extension.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.AddBuiltin(m, t.TempDir(), enabled); err != nil {
			t.Fatal(err)
		}
	}
	add("outbound-multi", `"outbound":[{"id":"outbound-multi","surfaces":["message","document"]}]`, true)
	add("outbound-disabled", `"outbound":[{"id":"outbound-disabled","surfaces":["message"]}]`, false)
	add("plain-extension", `"agent_filters":[{"id":"runs","title":"Runs","when":"hide_agents","agents":["codex"],"originators":["codex-bot"]}]`, true)

	got := h.OutboundContributors()
	if len(got) != 1 {
		t.Fatalf("contributors = %+v, want only the enabled outbound extension", got)
	}
	if got[0].ID != "outbound-multi" || len(got[0].Surfaces) != 2 ||
		got[0].Surfaces[0] != outboundhookwire.SurfaceMessage ||
		got[0].Surfaces[1] != outboundhookwire.SurfaceDocument {
		t.Fatalf("unexpected contributor: %+v", got[0])
	}

	var nilManager *Manager
	if nilManager.OutboundContributors() != nil {
		t.Fatal("nil manager must yield no contributors")
	}
}

// P2 regression (ma-review comment 4980310326): a renamed extension's public ID
// differs from its stable storage key. OutboundContributors must expose the
// authoritative StorageKey (the same identity ModelExtension.StorageKey uses)
// so the Core mode bridge seeds the correct extension model slot.
func TestOutboundContributorsExposesStorageKeyAfterRename(t *testing.T) {
	h := newTestManager(t)
	if h.extensions == nil {
		h.extensions = newExtensions(t.TempDir(), nil, t.Logf)
		h.extensions.h = h
	}
	raw := fmt.Sprintf(`{"manifest_version":1,"id":"outbound-style-new","name":"Outbound Style","version":"1.0.0",
		"engines":{"extension_protocol":1},
		"runtime":{"command":{%q:"bin/unused"},"http":true},
		"activation_events":["on_startup"],
		"contributes":{"outbound":[{"id":"outbound-style-new","surfaces":["message"]}]}}`, runtime.GOOS+"-"+runtime.GOARCH)
	m, err := extension.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.AddBuiltin(m, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	// Simulate an identity-preserving rename: the public id is the new one while
	// the durable storage identity keeps the old key.
	installed := h.extensions.reg.List()
	if len(installed) != 1 {
		t.Fatalf("want one installed extension, got %d", len(installed))
	}
	installed[0].Record.StorageID = "outbound-style"

	got := h.OutboundContributors()
	if len(got) != 1 {
		t.Fatalf("contributors = %+v, want one", got)
	}
	if got[0].ID != "outbound-style-new" {
		t.Fatalf("ID = %q, want current public id", got[0].ID)
	}
	if got[0].StorageKey != "outbound-style" {
		t.Fatalf("StorageKey = %q, want stable storage key outbound-style", got[0].StorageKey)
	}
}

func repeatAnnotation(n int) string {
	out := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			out += ","
		}
		out += `{"code":"c","severity":"soft","message":"m"}`
	}
	return out
}

func repeatChar(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
