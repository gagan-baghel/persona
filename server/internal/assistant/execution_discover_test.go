//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestChannelDiscoveryUsesStoredKeyAndKeepsProcRev(t *testing.T) {
	s, mux := launcherTestService(t)
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+fakeKey {
			t.Error("not the stored key")
		}
		fmt.Fprint(w, `{"data":[{"id":"new-model"}]}`)
	}))
	defer gateway.Close()
	body := strings.Replace(testChannel, "https://gw.example.com", gateway.URL, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	before := storedChannelNamed(t, s, "gw")
	aliases := models.WithChannelAliases(nil, []models.StoredChannel{before}, s.models().RuntimeCaps(t.Context()))
	if len(aliases) == 0 {
		t.Fatal("no aliases")
	}
	proc := aliases[0].ProcRevFor(aliases[0].KeySealed)
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/refresh-models", `{}`); code != 200 {
		t.Fatal(code, raw)
	}
	after := storedChannelNamed(t, s, "gw")
	aliases = models.WithChannelAliases(nil, []models.StoredChannel{after}, s.models().RuntimeCaps(t.Context()))
	if calls != 1 || after.ModelPolicy == nil || after.ModelPolicy.DiscoveredAt.IsZero() || after.Rev() == before.Rev() || aliases[0].ProcRevFor(aliases[0].KeySealed) != proc {
		t.Fatalf("refresh changed process or missed catalog: %+v", after)
	}
	// Reading declarations, validating and projecting never refetches discovery.
	_ = s.models().ExecDecl(t.Context())
	pick, err := s.models().ProjectPick(t.Context(), "", "", proto.ModelPick{Runtime: "codex", Channel: "gw", Model: "default"})
	if err != nil || pick.Model != "" {
		t.Fatalf("projectPick forwarded placeholder: %+v %v", pick, err)
	}
	if calls != 1 {
		t.Fatal("discovery on execution")
	}
	b, _ := json.Marshal(after.View(s.models().RuntimeCaps(t.Context())))
	if strings.Contains(string(b), fakeKey) || strings.Contains(string(b), "discovered_models") {
		t.Fatal("private state in view")
	}
}

func TestDiscoverySelectedEndpointAndNoProviderCall(t *testing.T) {
	s, mux := launcherTestService(t)
	vault := &fakeLauncherSecrets{keeps: true, values: map[string]string{vaultChannelRef: vaultChannelValue}}
	s.refs = vault
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/gateway/v1/models" || r.Header.Get("x-api-key") != vaultChannelValue || r.Header.Get("X-Extra") != "configured" {
			t.Error("discovery missed endpoint credentials or headers")
		}
		fmt.Fprint(w, `{"data":[{"id":"plain"}]}`)
	}))
	defer gateway.Close()
	body := fmt.Sprintf(`{"base_url":"https://unused.example.com","auth":"api_key","api_key_reference":%q,"headers":"X-Extra: configured","endpoints":[{"protocol":"openai_responses","base_url":%q}],"model_policy":{"mode":"passthrough","discover":{"path":"/v1/models","protocol":"openai_responses","refresh":"manual"}}}`, vaultChannelRef, gateway.URL+"/gateway/v1")
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	if vault.channelAsks != 1 || calls != 0 {
		t.Fatal("manual discovery ran on save")
	}
	s.refs = nil
	if err := s.models().RefreshChannelModels(t.Context(), "gw", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || vault.channelAsks != 1 {
		t.Fatal("discovery resolved the secret provider")
	}
}

func TestAgentStartCarriesSpecWithoutClientAliases(t *testing.T) {
	s, mux := launcherTestService(t)
	body := strings.Replace(testChannel, `"models":`, `"model_policy":{"mode":"passthrough"},"models":`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	for _, model := range []string{"default", "custom-model"} {
		params, err := s.AgentStartParams(t.Context(), AgentStartParams{Params: map[string]any{"runtime": "codex", "channel": "gw", "model": model, "agent_type": "claude", "launcher": proto.ExternalLauncherName("example", "old")}})
		if err != nil {
			t.Fatal(err)
		}
		turn, ok := params["exec"].(proto.ExecTurn)
		expected := model
		if model == "default" {
			expected = ""
		}
		if !ok || turn.Spec.Runtime != "codex" || turn.Spec.Channel != "gw" || turn.Spec.Model != expected || params["launcher"] != "gw-codex" || params["agent_type"] != "codex" {
			t.Fatalf("spec lost before start: %+v", params)
		}
		if params["runtime"] != nil {
			t.Fatal("new execution runtime leaked into the legacy SDK runtime hint")
		}
	}
	pick, err := s.models().ProjectPick(t.Context(), "", "", proto.ModelPick{Launcher: proto.ExternalLauncherName("example", "old"), Runtime: "codex", Channel: "gw", Model: "default"})
	if err != nil || pick.Launcher != "gw-codex" || pick.Model != "" {
		t.Fatalf("legacy launcher overrode explicit dimensions: %+v %v", pick, err)
	}
	if _, err := s.AgentStartParams(t.Context(), AgentStartParams{Params: map[string]any{"runtime": "codex", "channel": "missing"}}); err == nil {
		t.Fatal("unknown channel silently fell back")
	}
}

// A start that names a runtime and channel keeps them as the conversation's pick, under a purpose too (#26324); one under
// a purpose that names none keeps nothing and runs what its purpose says; a guest conversation keeps nothing.
func TestStartOnKeepsANamedRouteUnlessGuest(t *testing.T) {
	cases := []struct {
		name, purpose, runtime, channel string
		guestTools                      []string
		wantPick                        bool
	}{
		{name: "main conversation writes pick", runtime: "claude", channel: proto.NativeChannel("claude"), wantPick: true},
		{name: "purpose conversation keeps the route it named", purpose: models.PurposeAgent, runtime: "claude", channel: proto.NativeChannel("claude"), wantPick: true},
		{name: "purpose conversation naming none keeps none", purpose: models.PurposeAgent},
		{name: "guest conversation skips pick", runtime: "claude", channel: proto.NativeChannel("claude"), guestTools: []string{"web_search"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := mainChatFixture(t)
			ctx := t.Context()
			f.devices = []Device{{ID: "server", Name: "Server", Online: true, Reachable: true, ClaudeVersion: "2.1.322"}}
			_ = s.models().ModelProviders(ctx)
			sess, err := s.startOn(ctx, "server", StartParams{
				Text:       "hello",
				Runtime:    tc.runtime,
				Channel:    tc.channel,
				Purpose:    tc.purpose,
				GuestTools: tc.guestTools,
			}, tc.purpose == "" && tc.guestTools == nil)
			got, ok, readErr := s.models().ReadModelPick(ctx, "server", sess.SessionID)
			if err != nil || readErr != nil {
				t.Fatalf("startOn: %v; readModelPick: %v", err, readErr)
			}
			if tc.wantPick && (sess.ModelPick == nil || !ok || got.Runtime != "claude" || got.Channel != proto.NativeChannel("claude")) {
				t.Fatalf("expected persisted model_pick, got sess=%+v ok=%v stored=%+v", sess.ModelPick, ok, got)
			}
			if !tc.wantPick && (sess.ModelPick != nil || ok) {
				t.Fatalf("unexpected model_pick for %s: sess=%+v ok=%v stored=%+v", tc.name, sess.ModelPick, ok, got)
			}
		})
	}
}
