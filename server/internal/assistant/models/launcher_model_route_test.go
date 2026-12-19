package models

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A launcher check whose default model cannot be routed blocks that model, not the launcher: the check's own
// default (a start naming no model) and the failing model stay refused, an explicit other model and its preset start,
// and a channel failure still blocks every model (#35897). The models are compared as given: no alias mapping is
// configured, so this holds apart from how a stale display name would be normalized (#35881).
func TestModelRouteCheckBlocksOnlyItsModel(t *testing.T) {
	const (
		stale = "Gemini 4 Neon (Medium)"
		high  = "gemini-4-neon-high"
	)
	ctx := t.Context()
	c, h := newRoleLaunchComponent(t, proto.Launcher{Name: "agy", Agent: "agy", Source: "agy"})
	h.settings.collaborationRoles = false
	putRoleLaunchProfile(t, h, map[string]ModelTier{
		"high":   {Launcher: "agy", Model: high, Effort: "high"},
		"medium": {Launcher: "agy", Model: stale},
	})
	routeFail := HealthResult{Agent: "agy", Err: "Unknown model ID: " + stale, Source: HealthSourceCheck}
	c.RecordHealth(ctx, "box", "agy", routeFail)
	rec := c.RecordHealth(ctx, "box", "agy", routeFail)
	if rec.Kind != ErrKindModelRoute || rec.Fails != 2 || rec.RouteModel != stale {
		t.Fatalf("the check's record must name its unroutable model: %+v", rec)
	}

	resolve := func(model string) error {
		t.Helper()
		_, _, err := c.ResolveLaunch(ctx, LaunchResolveReq{
			Draft:      assistantwire.LaunchDraftInput{Machine: "box", Launcher: "agy", Model: model},
			DraftFn:    launchadapt.DraftFromAgentStart,
			EntryPoint: "agent_start",
			Caller:     assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
		})
		return err
	}
	refusedUnhealthy := func(model string) {
		t.Helper()
		err := resolve(model)
		if refusal, ok := errors.AsType[*assistantwire.LaunchRefusalError](err); !ok || refusal.Code != assistantwire.LaunchFailChannelUnavailable {
			t.Fatalf("a start with model %q must be refused as unavailable, got %v", model, err)
		}
	}
	presets := func() map[string]bool {
		t.Helper()
		list, err := c.MachinePresets(ctx, "box", "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, p := range list {
			out[p.Name] = p.Unavailable
		}
		return out
	}

	if _, bad := c.LauncherUnusable(ctx, "box", "agy"); !bad {
		t.Fatal("the launcher's default model, which the check ran, must stay unusable")
	}
	if _, bad := c.LauncherUnusableFor(ctx, "box", "agy", high); bad {
		t.Fatal("an explicit other model must not be blocked by the default model's route failure")
	}
	if _, bad := c.LauncherUnusableFor(ctx, "box", "agy", stale); !bad {
		t.Fatal("the model that failed to route must stay blocked")
	}
	if _, bad := c.LauncherUnusableNowFor(ctx, "box", "agy", high); bad {
		t.Fatal("the dispatch gate refused an explicit other model")
	}
	if err := resolve(high); err != nil {
		t.Fatalf("an explicit High start must resolve: %v", err)
	}
	// The stale display name is no model id a draft takes; a start on the launcher's default is what runs it.
	refusedUnhealthy("")
	if got := presets(); got["high"] || !got["medium"] {
		t.Fatalf("only the failing model's preset may be unavailable: %v", got)
	}

	// A second, different model that cannot be routed either: the failure is the channel's.
	rec = c.RecordHealth(ctx, "box", "agy", HealthResult{Agent: "agy", Err: "Unknown model ID: gemini-4-carbon", Source: HealthSourceStart})
	if rec.Kind != ErrKindModelRoute || rec.RouteModel != "" {
		t.Fatalf("two models failing to route must block the launcher: %+v", rec)
	}
	if _, bad := c.LauncherUnusableFor(ctx, "box", "agy", high); !bad {
		t.Fatal("two unroutable models left another model usable")
	}

	// A channel failure blocks every model.
	c.RecordHealth(ctx, "box", "agy", HealthResult{Ok: true, Agent: "agy", Model: high, Source: HealthSourceCheck})
	rec = c.RecordHealth(ctx, "box", "agy", HealthResult{Agent: "agy", Err: "authentication failed: invalid credentials", Kind: ErrKindAuth, Source: HealthSourceCheck})
	if rec.Kind != ErrKindAuth || rec.RouteModel != "" {
		t.Fatalf("a channel failure must not name a model: %+v", rec)
	}
	if _, bad := c.LauncherUnusableFor(ctx, "box", "agy", high); !bad {
		t.Fatal("a channel failure must block an explicit model")
	}
	refusedUnhealthy(high)
	if got := presets(); !got["high"] || !got["medium"] {
		t.Fatalf("a channel failure must mark every preset unavailable: %v", got)
	}
}

func TestFailedRouteModel(t *testing.T) {
	for _, tc := range []struct{ model, err, want string }{
		{"", "Unknown model ID: Gemini 4 Neon (Medium)", "Gemini 4 Neon (Medium)"},
		{"", "agy: unknown model id: 'gemini-x'.\nsee logs", "gemini-x"},
		{"gemini-4-neon-high", "Unknown model ID: something else", "gemini-4-neon-high"},
		{"", "model route failed", ""},
	} {
		if got := failedRouteModel(tc.model, tc.err); got != tc.want {
			t.Errorf("failedRouteModel(%q, %q) = %q, want %q", tc.model, tc.err, got, tc.want)
		}
	}
}
