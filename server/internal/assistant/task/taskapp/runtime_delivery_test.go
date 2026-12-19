package taskapp

import (
	"testing"

	wire "github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRuntimeDeliveryPolicyMatrix(test *testing.T) {
	for _, scenario := range []struct {
		mode  wire.CompletionMode
		floor string
		wait  bool
	}{
		{wire.CompletionModeInherit, DeliveryGateMerged, false},
		{"", DeliveryGateMerged, false},
		{wire.CompletionModeInherit, DeliveryGateOff, false},
		{wire.CompletionModeLanded, DeliveryGateLive, true},
		{wire.CompletionModeVerified, DeliveryGateOff, true},
		{"", DeliveryGateLive, true},
	} {
		for _, observation := range []string{"out", "not_in", "in", ""} {
			test.Run(string(scenario.mode)+"/"+scenario.floor+"/"+observation, func(test *testing.T) {
				facts := NewRuntimeFacts(EffectiveDeliveryGate(scenario.floor, scenario.mode), false)
				facts.Observe("first", "merged", "", false, observation, "build", "deployment pending", false)
				state, gate, actor := facts.ResolveRuntimeDelivery()
				phase, wait := facts.ResolveProviderRuntimeTransition("checks pending")
				wantState := "merged"
				if observation == "in" {
					wantState = "live"
				}
				if state != wantState {
					test.Fatalf("delivery=%s, want %s", state, wantState)
				}
				if scenario.wait && (observation == "out" || observation == "not_in") {
					if phase != wire.TaskPhaseWaiting || wait == nil || wait.Target.Ref != "first" || wait.Reason != gate || gate != "deployment pending" || actor != "other" {
						test.Fatalf("missing hold: %s %+v %q %q", phase, wait, gate, actor)
					}
				} else if phase != wire.TaskPhaseReviewing || wait != nil || gate != "" || actor == "other" {
					test.Fatalf("unexpected hold: %s %+v %q %q", phase, wait, gate, actor)
				}
			})
		}
	}
}

func TestRuntimeDeliveryRequiresAllObservations(test *testing.T) {
	for _, scenario := range []struct {
		status, checks, observation, build string
		state                              string
		phase                              wire.TaskPhase
		wait                               bool
	}{
		{"", "", "", "", "pr", "", false},
		{"open", "pending", "", "", "pr", wire.TaskPhaseWaiting, true},
		{"open", "success", "", "", "pr", wire.TaskPhaseReviewing, false},
		{"closed", "", "", "", "pr", wire.TaskPhaseWorking, false},
		{"merged", "", "out", "build", "merged", wire.TaskPhaseWaiting, true},
		{"merged", "", "in", "old", "merged", wire.TaskPhaseReviewing, false},
		{"merged", "", "in", "build", "live", wire.TaskPhaseReviewing, false},
	} {
		for _, reverse := range []bool{false, true} {
			facts := NewRuntimeFacts(DeliveryGateLive, false)
			for _, first := range []bool{reverse, !reverse} {
				if first {
					facts.Observe("first", "merged", "", false, "in", "build", "", true)
				} else {
					facts.Observe("second", scenario.status, scenario.checks, false, scenario.observation, scenario.build, "deploy", false)
				}
			}
			state, _, _ := facts.ResolveRuntimeDelivery()
			phase, wait := facts.ResolveProviderRuntimeTransition("checks")
			if state != scenario.state || phase != scenario.phase || (wait != nil) != scenario.wait || wait != nil && wait.Target.Ref != "second" {
				test.Errorf("%+v reverse=%t: state=%s phase=%s wait=%+v", scenario, reverse, state, phase, wait)
			}
		}
	}
}

func TestMissingTargetPreventsPartialDelivery(test *testing.T) {
	for _, build := range []string{"in", "out"} {
		facts := NewRuntimeFacts(DeliveryGateLive, true)
		facts.Observe("first", "merged", "", false, build, "build", "not deployed", true)
		state, gate, _ := facts.ResolveRuntimeDelivery()
		phase, wait := facts.ResolveProviderRuntimeTransition("checks")
		if state != "pr" || gate != "" || phase != "" || wait != nil {
			test.Fatalf("build=%s: missing target advanced to %s %q %s %+v", build, state, gate, phase, wait)
		}
	}
}

func TestRuntimeWaitRequiresMatchingEvidence(test *testing.T) {
	const first = "https://github.com/example/app/pull/1"
	const second = "https://github.com/example/app/pull/2"
	facts := NewRuntimeFacts(DeliveryGateMerged, false)
	facts.Observe(first, "merged", "", false, "out", "build", "deploy", true)
	facts.Observe(second, "open", "pending", false, "", "", "", false)
	wait := providerWait(first, "Wait for the reviewer")
	if facts.CanResolveWait(wait, false, false, second) || facts.CanResolveWait(wait, false, false, "") {
		test.Fatal("a replay or another PR resolved an explicit wait")
	}
	if !facts.CanResolveWait(wait, false, false, first) || !facts.CanResolveWait(wait, true, false, "") {
		test.Fatal("matching terminal evidence or policy replay failed to advance a provider wait")
	}
	if facts.CanResolveWait(wait, false, true, first) || !facts.CanResolveWait(wait, true, true, "") {
		test.Fatal("removing a reference should release only provider-generated waits")
	}
	for _, kind := range []wire.WaitKind{wire.WaitUser, wire.WaitDate, wire.WaitDependency} {
		wait.WaitingOn = kind
		if facts.CanResolveWait(wait, false, false, first) {
			test.Errorf("the provider resolved a %s wait", kind)
		}
	}
}
