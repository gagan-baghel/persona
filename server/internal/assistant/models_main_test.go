//go:build !assistant_shard || assistant_models

package assistant

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

func TestMainExecutionSettingsDoNotChangeNewConversationDefaults(t *testing.T) {
	s, f := pickFixture(t)
	shared := ModelBinding{Provider: "launcher.gw", Model: "shared-model", Effort: "low"}
	main := ModelBinding{Provider: "launcher.claude", Model: "opus", Effort: "high"}
	setModel(t, s, "assistant", shared)
	if got, err := s.models().ResolveModel(t.Context(), models.PurposeMain); err != nil || got != shared {
		t.Fatalf("legacy main fallback: %+v %v", got, err)
	}
	setModel(t, s, models.PurposeMain, main)
	if p, err := send(t, s, "main", map[string]any{}); err != nil || p["launcher"] != "claude" || p["model"] != main.Model || p["effort"] != main.Effort {
		t.Fatalf("main next message: %v %v", p, err)
	}
	for _, tc := range []struct {
		body string
		want ModelBinding
	}{
		{`{"prompt":"side"}`, shared},
		{`{"prompt":"main","main":true}`, main},
		{`{"prompt":"another side"}`, shared},
	} {
		code, session := startConv(t, s, tc.body)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != strings.TrimPrefix(tc.want.Provider, "launcher.") || p["model"] != tc.want.Model || p["effort"] != tc.want.Effort || session.Effort != tc.want.Effort {
			t.Fatalf("%s: %d %+v %v", tc.body, code, session, p)
		}
	}
	again := newServiceOn(t, f, s.store())
	if got, err := again.models().ResolveModel(t.Context(), models.PurposeMain); err != nil || got != main {
		t.Fatalf("main after manager restart: %+v %v", got, err)
	}
	if got, err := again.models().ResolveModel(t.Context(), "assistant"); err != nil || got != shared {
		t.Fatalf("shared defaults after manager restart: %+v %v", got, err)
	}
}

func TestMainReadinessAndExplicitConversationPickStayIndependent(t *testing.T) {
	s, _ := pickFixture(t)
	setModel(t, s, models.PurposeMain, ModelBinding{Provider: "launcher.claude", Model: "opus", Effort: "high"})
	launcher, model, effort, err := s.readiness().TurnTarget(t.Context(), "server", "")
	if err != nil || launcher != "claude" || model != "opus" || effort != "high" {
		t.Fatalf("main-start readiness probes another default: %s %s %s %v", launcher, model, effort, err)
	}
	if r := putPick(t, s, "main", `{"launcher":"gw","model":"picked-model","effort":"low"}`); r.Code != http.StatusOK {
		t.Fatal(r.Body.String())
	}
	if p, err := send(t, s, "main", map[string]any{}); err != nil || p["launcher"] != "gw" || p["model"] != "picked-model" || p["effort"] != "low" {
		t.Fatalf("main default replaced an explicit conversation pick: %v %v", p, err)
	}
}
