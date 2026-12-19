package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestUIPlacementsFixedOwner(t *testing.T) {
	h := newTestHub(t)
	h.cfg.UIPlacementsOwner = "layouts"
	h.bus.idents = newMemManagerStore()
	mux := h.routes()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, c := range h.stopBus() {
			_ = c.ws.CloseNow()
		}
	})
	answer := func(id string) func(string, json.RawMessage) (any, error) {
		return func(method string, raw json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return nil, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			if scope := http.Header(req.Header).Get(assistantwire.UIPlacementHubHeader); scope != h.hubID() {
				t.Errorf("Manager received Hub scope %q, want %q", scope, h.hubID())
			}
			data, err := json.Marshal(struct {
				Manager string `json:"manager"`
			}{Manager: id})
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: data}, err
		}
	}
	a := connectGuardManager(t, h, srv.URL, "layouts", answer("layouts"))
	b := connectGuardManager(t, h, srv.URL, "work", answer("work"))
	offer := func(m *guardManager, support bool) {
		t.Helper()
		caps := []string{assistantwire.CapabilityConfigOwn}
		if support {
			caps = append(caps, assistantwire.CapabilityUIPlacementsV1)
		}
		requireNoError(t, m.call(t, busHello, map[string]any{"id": m.id, "capabilities": caps}, nil))
	}
	path := assistantwire.UIPlacementsPath
	private := "/api/v1/managers/work/navigation/placements"
	supported := func() bool { return slices.Contains(h.features(), assistantwire.CapabilityUIPlacementsV1) }
	offer(b, true)
	code, _ := call(t, mux, http.MethodPatch, "/api/v1/managers/work", h.cfg.Token, `{"default":true}`)
	requireEqual(t, code, http.StatusOK, "change the default Manager")
	requireEqual(t, h.defaultOwner(t.Context()), b.id, "new default Manager")
	requireNoError(t, b.peer.Notify(extwire.EventReport, extwire.Report{
		Features: []string{assistantwire.CapabilityUIPlacementsV1, "test-layout-report"},
	}))
	eventually(t, 5*time.Second, "extension report received", func() bool { return slices.Contains(h.features(), "test-layout-report") })
	if supported() {
		t.Fatal("a capable default or extension advertised the public layout")
	}
	code, body := call(t, mux, http.MethodPatch, path, h.cfg.Token, "{}")
	requireEqual(t, code, http.StatusServiceUnavailable, "old public carrier")
	requireEqual(t, body["code"], assistantwire.CodeUIPlacementsUnavailable, "old carrier refusal")

	offer(a, true)
	if !supported() {
		t.Fatal("capable public owner did not enable placements")
	}
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		code, body := call(t, mux, method, path+"?manager=work", h.cfg.Token, "{}")
		requireEqual(t, code, http.StatusOK, method)
		requireEqual[any](t, body["manager"], a.id, "public route owner")
		code, body = call(t, mux, method, private+"?manager=layouts", h.cfg.Token, "{}")
		requireEqual(t, code, http.StatusOK, method)
		requireEqual[any](t, body["manager"], b.id, "explicit private route owner")
	}
	code, _ = call(t, mux, http.MethodPatch, path, h.cfg.Token, strings.Repeat(" ", assistantwire.UIPlacementBodyMax+1))
	requireEqual(t, code, http.StatusRequestEntityTooLarge, "oversized request at the Hub")
	code, _ = call(t, mux, http.MethodGet, private, "", "")
	requireEqual(t, code, http.StatusUnauthorized, "private route authentication")

	requireNoError(t, h.busConnOf(a.id).ws.CloseNow())
	eventually(t, 5*time.Second, "public owner offline", func() bool { return !supported() })
	hello := h.helloFor(principal{Role: roleFull})
	requireEqual(t, hello.UIPlacementsOwner, h.publicUIPlacementOwner(), "cache identity while offline")
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		code, body := call(t, mux, method, path, h.cfg.Token, "{}")
		requireEqual(t, code, http.StatusServiceUnavailable, "offline public owner")
		requireEqual(t, body["code"], assistantwire.CodeAssistantOffline, "offline refusal")
	}
	code, body = call(t, mux, http.MethodDelete, "/api/v1/managers/layouts?drop_machines=1", h.cfg.Token, "")
	requireEqual(t, code, http.StatusConflict, "cannot unbind the offline public owner")
	requireEqual(t, body["code"], "ui_placements_owner", "unbind refusal")
}

func TestUIPlacementsInvalidationFollowsTheOwner(t *testing.T) {
	h := newTestHub(t)
	h.cfg.UIPlacementsOwner = "layouts"
	capability := map[string]bool{assistantwire.CapabilityUIPlacementsV1: true}
	full := &client{role: roleFull, out: make(chan []byte, 1), urlFeatures: capability}
	restricted := &client{role: roleReadOnly, out: make(chan []byte, 1), urlFeatures: capability}
	addTestClient(h, full, restricted)
	event := assistantwire.UIPlacementChangedEvent{
		Type: assistantwire.UIPlacementChangedType,
		UIPlacementInvalidation: assistantwire.UIPlacementInvalidation{
			Owner: h.publicUIPlacementOwner(), Revision: "accepted",
			Scopes: []assistantwire.UIPlacementScope{"web:regular", "future:wide", "compact"},
		},
	}
	raw, err := json.Marshal(event)
	requireNoError(t, err)
	if err := h.relayBroadcastFrom("work", raw); err == nil {
		t.Fatal("public event from another Manager was accepted")
	}
	event.Owner.HubScope = "other-hub"
	foreign, err := json.Marshal(event)
	requireNoError(t, err)
	if err := h.relayBroadcastFrom("layouts", foreign); err == nil {
		t.Fatal("public event for another Hub was accepted")
	}
	requireNoError(t, h.relayBroadcastFrom("layouts", raw))
	select {
	case frame := <-full.out:
		var got assistantwire.UIPlacementChangedEvent
		requireNoError(t, json.Unmarshal(frame, &got))
		requireEqual(t, got.Owner, h.publicUIPlacementOwner(), "public invalidation owner")
		requireEqual(t, got.Revision, event.Revision, "revision")
		if !slices.Equal(got.Scopes, event.Scopes) {
			t.Fatalf("invalidation scopes %q, want %q", got.Scopes, event.Scopes)
		}
	default:
		t.Fatal("the fixed owner's event did not reach the full-access client")
	}
	if len(restricted.out) != 0 {
		t.Fatal("restricted clients received a placement invalidation")
	}
}
