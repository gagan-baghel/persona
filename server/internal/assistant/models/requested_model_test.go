package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestResolveLauncherModel(t *testing.T) {
	s, f := mainChatFixture(t)
	ctx := context.Background()
	f.agentModels = map[string][]proto.AgentModel{"gw": {{ID: "gemini-4-carbon"}, {ID: "gw-small", Resolved: "gemini-4-carbon[1m]"}}}
	f.agentModels["gw1m"] = []proto.AgentModel{{ID: "gemini-4-carbon[1m]"}}
	f.agentModels["gwroute"] = []proto.AgentModel{{ID: "route-a/gemini-4-carbon"}}
	for _, tc := range []struct {
		name, launcher, model, want string
		ok                          bool
	}{
		{name: "an exact id", launcher: "gw", model: "gemini-4-carbon", want: "gemini-4-carbon", ok: true},
		{name: "a routed echo", launcher: "gw", model: "passthrough/route-gemini-4-carbon/gemini-4-carbon", want: "gemini-4-carbon", ok: true},
		{name: "a bare echo of a route-prefixed listing", launcher: "gwroute", model: "gemini-4-carbon", want: "route-a/gemini-4-carbon", ok: true},
		{name: "the 1m variant of a plain listing", launcher: "gw1m", model: "gemini-4-carbon", want: "gemini-4-carbon[1m]", ok: true},
		{name: "the plain form of a 1m listing", launcher: "gw1m", model: "gemini-4-carbon[1m]", want: "gemini-4-carbon[1m]", ok: true},
		{name: "a removed model", launcher: "gw", model: "removed/model", ok: false},
		{name: "a gone small model", launcher: "gw", model: "gw-gone", ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := s.ResolveLauncherModel(ctx, "server", tc.launcher, tc.model)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("resolveLauncherModel(%q, %q) = %q, %v; want %q, %v", tc.launcher, tc.model, got, ok, tc.want, tc.ok)
			}
		})
	}
	// A typed id is the user's own: it is offered even when the list lacks it, and comes back as typed.
	s.RememberCustomModel(ctx, "server", "gw", "vendor/typed-model")
	if got, ok := s.ResolveLauncherModel(ctx, "server", "gw", "vendor/typed-model"); !ok || got != "vendor/typed-model" {
		t.Fatalf("a remembered typed id: %q, %v", got, ok)
	}
}
