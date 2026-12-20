package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestHelloAndHealthCarryTheHubsFeatures holds the real feature list, which the shared wire samples no longer carry
// (#11022): the hello and a trusted /health list exactly features(), proto.Features first and in their order, each
// flag once. Every flag the samples carry, but their unknown one, is one the hub lists.
func TestHelloAndHealthCarryTheHubsFeatures(t *testing.T) {
	h := &Hub{version: "test-version", cfg: &Config{Name: "home"}}
	want := h.features()
	if len(want) < len(proto.Features) || !slices.Equal(want[:len(proto.Features)], proto.Features) {
		t.Fatalf("features() does not start with proto.Features in order:\n%v\n%v", want, proto.Features)
	}
	seen := map[string]bool{}
	for _, f := range want {
		if seen[f] {
			t.Errorf("features() lists %q twice", f)
		}
		seen[f] = true
	}
	if got := h.hello().Features; !slices.Equal(got, want) {
		t.Fatalf("hello features:\n%v\nwant\n%v", got, want)
	}
	for _, from := range []source{sourceLoopback, sourceLAN} {
		w := httptest.NewRecorder()
		h.healthWithSource(w, httptest.NewRequest("GET", "/api/v1/health", nil), func(*http.Request) source { return from })
		var health struct {
			Features []string `json:"features"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || !slices.Equal(health.Features, want) {
			t.Fatalf("health features from source %v (%v):\n%v\nwant\n%v", from, err, health.Features, want)
		}
	}
	for _, f := range wireFeatures {
		if listed := slices.Contains(want, f); listed != (f != wireUnknownFeature) {
			t.Errorf("wire samples' flag %q listed by the hub: %v", f, listed)
		}
	}
}

func TestSidebarVisibilityFollowsDefaultManagerCapability(t *testing.T) {
	for _, feature := range []string{assistantwire.CapabilityNavigationSidebarVisibilityV1, assistantwire.CapabilityMachineCapabilityManifest} {
		t.Run(feature, func(t *testing.T) {
			hub := newTestHub(t)
			if slices.Contains(proto.Features, feature) || slices.Contains(hub.hello().Features, feature) {
				t.Fatalf("%q advertised without a capable default Manager", feature)
			}
			hub.keepExtReport("extension", &extwire.Report{Features: []string{feature}})
			primary := &busConn{presence: busPresence{ID: assistantwire.AssistantID, Features: []string{feature}}}
			hub.bus.current = map[string]*busConn{assistantwire.AssistantID: primary, "other": {presence: busPresence{ID: "other", Capabilities: []string{feature}}}}
			for _, caps := range [][]string{nil, {feature}, nil} {
				primary.presence.Capabilities = caps
				if got := slices.Contains(hub.hello().Features, feature); got != (len(caps) > 0) {
					t.Fatalf("default Manager capabilities %v: hello listed %q = %v", caps, feature, got)
				}
			}
		})
	}
}

func TestSidebarVisibilityManagerRelay(t *testing.T) {
	hub := newTestHub(t)
	connectAssistant(t, hub, &platformtest.MemStore{})
	if !slices.Contains(hub.hello().Features, "navigation_sidebar_visibility_v1") || !slices.Contains(hub.hello().Features, assistantwire.CapabilityMachineCapabilityManifest) {
		t.Fatal("the connected Manager did not offer sidebar edits or machine capability manifest")
	}
	mux := hub.routes()
	const path = "/api/v1/navigation"
	for _, step := range []struct{ method, body string }{
		{"PATCH", `{"op":"omit_page","page":"inbox"}`},
		{"PUT", `{"pages":{"shown":["inbox"],"hidden":["tasks"],"order":["inbox","tasks"]}}`},
		{"GET", ""},
	} {
		code, out := call(t, mux, step.method, path, hub.cfg.Token, step.body)
		if keys, _ := out["sidebar_omitted"].([]any); code != http.StatusOK || len(keys) != 1 || keys[0] != "inbox" {
			t.Fatalf("relayed %s: %d %v", step.method, code, out)
		}
	}
}

func TestEntryPresentationFollowsPublicPlacementOwner(t *testing.T) {
	const feature = "ui_placements_entry_presentation_v1"
	hub := newTestHub(t)
	hub.cfg.UIPlacementsOwner = "layouts"
	hub.keepExtReport("extension", &extwire.Report{Features: []string{feature}})
	owner := &busConn{presence: busPresence{ID: "layouts"}}
	owner.ident.Role = bus.RoleManager
	both := []string{assistantwire.CapabilityUIPlacementsV1, feature}
	hub.bus.current = map[string]*busConn{
		"layouts":                 owner,
		assistantwire.AssistantID: {presence: busPresence{ID: assistantwire.AssistantID, Capabilities: both, Features: []string{feature}}},
	}
	for _, capabilities := range [][]string{nil, {feature}, both, {assistantwire.CapabilityUIPlacementsV1}} {
		owner.presence.Capabilities = capabilities
		if got := slices.Contains(hub.hello().Features, feature); got != (len(capabilities) == 2) {
			t.Fatalf("public owner capabilities %v: entry presentation %v", capabilities, got)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		code, body := call(t, hub.routes(), method, assistantwire.UIPlacementsPath+"?view="+feature, hub.cfg.Token, "{}")
		if code != http.StatusServiceUnavailable || body["code"] != assistantwire.CodeUIPlacementsUnavailable {
			t.Fatalf("%s silently fell back to a downgraded Manager: %d %v", method, code, body)
		}
	}
}

func TestEntryPresentationManagerRelay(t *testing.T) {
	hub := newTestHub(t)
	connectAssistant(t, hub, &platformtest.MemStore{})
	const feature = "ui_placements_entry_presentation_v1"
	if !slices.Contains(hub.hello().Features, feature) {
		t.Fatal("the connected placement owner did not offer entry presentation")
	}
	mux := hub.routes()
	for _, query := range []string{"", "?view=" + feature} {
		code, out := call(t, mux, http.MethodGet, assistantwire.UIPlacementsPath+query, hub.cfg.Token, "")
		rec, _ := out["recommendation"].(map[string]any)
		_, choices := rec["entry_choices"]
		if code != http.StatusOK || choices != (query != "") {
			t.Fatalf("GET %q: status %d, choices %t", query, code, choices)
		}
	}
}

func TestExtensionReportsCannotPublishModuleFeatures(t *testing.T) {
	h := newTestHub(t)
	h.keepExtReport("extension", &extwire.Report{Features: []string{"modules", "module.briefing", "extension.feature"}})
	got := h.features()
	if slices.Contains(got, "modules") || slices.Contains(got, "module.briefing") {
		t.Fatalf("extension report published reserved module features: %v", got)
	}
	if !slices.Contains(got, "extension.feature") {
		t.Fatalf("ordinary extension feature was filtered: %v", got)
	}
}

func TestModuleFeaturesFollowDefaultManagerHello(t *testing.T) {
	h := newTestHub(t)
	var p busPresence
	if err := json.Unmarshal([]byte(`{"id":"assistant","features":["modules","module.briefing"]}`), &p); err != nil {
		t.Fatal(err)
	}
	h.bus.current = map[string]*busConn{"assistant": {presence: p}}
	if got := h.features(); !slices.Contains(got, "modules") || !slices.Contains(got, "module.briefing") {
		t.Fatalf("module features missing after manager hello: %v", got)
	}
	h.bus.mu.Lock()
	delete(h.bus.current, "assistant")
	h.bus.mu.Unlock()
	if got := h.features(); slices.Contains(got, "modules") || slices.Contains(got, "module.briefing") {
		t.Fatalf("module features remain after their manager disconnected: %v", got)
	}
}
