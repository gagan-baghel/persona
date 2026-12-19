package agentexec_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestResolutionIsPurposeSpecific(t *testing.T) {
	launcher := proto.Launcher{Name: "work", Agent: "codex", QuotaScope: "account"}
	protocols := map[agentexec.LaunchPurpose]agentexec.Protocol{
		agentexec.InteractiveSession: "terminal",
		agentexec.HostedAssistant:    "app-server",
		agentexec.ModelInvocation:    "cli",
		agentexec.ModelDiscovery:     "catalog",
		agentexec.HealthProbe:        "check",
	}
	var resolver agentexec.Resolver = agentexec.Rules{
		Lookup: func(p agentexec.LaunchPurpose, l proto.Launcher) (agentexec.AdapterKey, bool) {
			return agentexec.AdapterKey{Family: "codex", Protocol: protocols[p]}, l == launcher
		},
		Probe: func(context.Context, agentexec.LaunchPurpose, proto.Launcher) (agentexec.AdapterKey, error) {
			t.Fatal("probed a known launcher")
			return agentexec.AdapterKey{}, nil
		},
	}
	for purpose, protocol := range protocols {
		req := agentexec.LaunchRequest{Purpose: purpose, Launcher: launcher}
		plan, err := resolver.Resolve(t.Context(), req)
		want := agentexec.AdapterKey{Family: "codex", Protocol: protocol}
		if err != nil || plan.Adapter != want || plan.LaunchRequest != req {
			t.Errorf("purpose %d: got %+v, %v, want %v and the original request", purpose, plan, err, want)
		}
	}
}

func TestUnknownLauncherNeedsExplicitEvidence(t *testing.T) {
	req := agentexec.LaunchRequest{Purpose: agentexec.InteractiveSession, Launcher: proto.Launcher{Name: "new-wrapper"}}
	rules := agentexec.Rules{Lookup: func(agentexec.LaunchPurpose, proto.Launcher) (agentexec.AdapterKey, bool) {
		return agentexec.AdapterKey{Family: "claude", Protocol: "terminal"}, false
	}}
	for _, resolver := range []agentexec.Rules{{}, rules} {
		if plan, err := resolver.Resolve(t.Context(), req); !errors.Is(err, agentexec.ErrUnknownLauncher) || plan != (agentexec.LaunchPlan{}) {
			t.Fatalf("unknown launcher = %+v, %v", plan, err)
		}
	}

	key := agentexec.AdapterKey{Family: "pi", Protocol: "terminal"}
	ctx, cancel := context.WithCancel(t.Context())
	rules.Probe = func(ctx context.Context, purpose agentexec.LaunchPurpose, l proto.Launcher) (agentexec.AdapterKey, error) {
		if purpose != req.Purpose || l != req.Launcher {
			t.Fatal("probe lost purpose or launcher")
		}
		return key, ctx.Err()
	}
	plan, err := rules.Resolve(ctx, req)
	cancel()
	if err != nil || plan.Adapter != key {
		t.Fatalf("probe = %+v, %v", plan, err)
	}
	if plan, err := rules.Resolve(ctx, req); !errors.Is(err, context.Canceled) || plan != (agentexec.LaunchPlan{}) {
		t.Fatalf("failed probe yielded %+v, %v", plan, err)
	}
}

func TestResumeUsesOnlyTheOriginalBinding(t *testing.T) {
	old := agentexec.Binding{SessionID: "s1", Launcher: "work", Adapter: agentexec.AdapterKey{Family: "codex", Protocol: "app-server"}}
	rules := agentexec.Rules{Lookup: func(agentexec.LaunchPurpose, proto.Launcher) (agentexec.AdapterKey, bool) {
		t.Fatal("tried to select a new route for an existing session")
		return agentexec.AdapterKey{}, false
	}}
	req := agentexec.LaunchRequest{Purpose: agentexec.ResumeSession, Launcher: proto.Launcher{Name: "work"}, Previous: old}
	plan, err := rules.Resolve(t.Context(), req)
	if err != nil || plan.Adapter != old.Adapter || plan.Previous != old {
		t.Fatalf("resume = %+v, %v", plan, err)
	}
}

func TestInvalidRequestsNeverReachDiscovery(t *testing.T) {
	launcher := proto.Launcher{Name: "work"}
	remote := proto.Launcher{Name: "alias", RemoteAgent: true}
	key := agentexec.AdapterKey{Family: "agy", Protocol: "terminal"}
	old := agentexec.Binding{Launcher: "work", SessionID: "s1", Adapter: key}
	rules := agentexec.Rules{
		Lookup: func(agentexec.LaunchPurpose, proto.Launcher) (agentexec.AdapterKey, bool) {
			t.Fatal("invalid request reached lookup")
			return key, true
		},
		Probe: func(context.Context, agentexec.LaunchPurpose, proto.Launcher) (agentexec.AdapterKey, error) {
			t.Fatal("invalid request reached probe")
			return key, nil
		},
	}
	for name, req := range map[string]agentexec.LaunchRequest{
		"no purpose":        {Launcher: launcher},
		"future purpose":    {Purpose: 255, Launcher: launcher},
		"blank name":        {Purpose: agentexec.ModelDiscovery, Launcher: proto.Launcher{Name: " "}},
		"new with history":  {Purpose: agentexec.InteractiveSession, Launcher: launcher, Previous: old},
		"no binding":        {Purpose: agentexec.ResumeSession, Launcher: launcher},
		"wrong launcher":    {Purpose: agentexec.ResumeSession, Launcher: remote, Previous: old},
		"no session":        {Purpose: agentexec.ResumeSession, Launcher: launcher, Previous: agentexec.Binding{Launcher: "work", Adapter: key}},
		"no adapter":        {Purpose: agentexec.ResumeSession, Launcher: launcher, Previous: agentexec.Binding{Launcher: "work", SessionID: "s1"}},
		"remote assistant":  {Purpose: agentexec.HostedAssistant, Launcher: remote},
		"remote invocation": {Purpose: agentexec.ModelInvocation, Launcher: remote},
	} {
		if plan, err := rules.Resolve(t.Context(), req); err == nil || plan != (agentexec.LaunchPlan{}) {
			t.Errorf("%s yielded %+v, %v", name, plan, err)
		}
	}
}
