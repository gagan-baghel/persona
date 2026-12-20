package devicelist

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSpaceRouteOutageEvidence(t *testing.T) {
	now := time.Now()
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"}
	for _, tc := range []struct {
		name                                         string
		age                                          time.Duration
		online, reachable, missing, untracked, allow bool
	}{
		{name: "at threshold", age: 5 * time.Minute, allow: true},
		{name: "below", age: 5*time.Minute - time.Nanosecond},
		{name: "unknown", age: time.Hour, missing: true},
		{name: "missing start", age: time.Hour, untracked: true},
		{name: "physical link reconnected", age: time.Hour, reachable: true},
		{name: "primary online", age: time.Hour, online: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := SpaceRoute{primary: "primary", backups: []string{"backup"}, threshold: 5 * time.Minute,
				same: func(a, b string) bool { return a == b }, ordinary: func(context.Context, string) bool { return true },
				link:         func(context.Context, string) (bool, bool, bool) { return tc.online, tc.reachable, !tc.missing },
				offlineSince: func(string) (time.Time, bool) { return now.Add(-tc.age), !tc.untracked }}
			d := assistantwire.Device{ID: "primary"}
			if r.eligible(t.Context(), target, d, now) != tc.allow {
				t.Fatal("wrong outage decision")
			}
			d.Reachable = true
			if r.eligible(t.Context(), target, d, now) {
				t.Fatal("ignored inventory conflict")
			}
		})
	}
}

type routeModels struct{}

func (routeModels) ChatStart(_ context.Context, machine string, p assistantwire.StartParams, s proto.ExecutionSpec, _ *assistantwire.TrackDispatchDefaults) (assistantwire.StartParams, error) {
	p.MachineID, p.Runtime, p.Channel, p.Model, p.RequireLauncher = machine, s.Runtime, s.Channel, s.Model, true
	return p, nil
}

func (routeModels) ProjectConversationStart(_ context.Context, _ string, p assistantwire.StartParams) (assistantwire.StartParams, error) {
	if p.Channel != "" {
		p.Launcher = p.Channel
	}
	return p, nil
}

func (routeModels) PickedModelEffortRefusal(context.Context, string, string, string, string) error {
	return nil
}

func TestSpaceRouteRechecksPolicyAndActualLauncher(t *testing.T) {
	ctx := t.Context()
	target := assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, Space: "research"}
	ordinary := true
	r := SpaceRoute{primary: "primary", backups: []string{"backup", "other"}, threshold: time.Minute,
		same: func(a, b string) bool { return a == b }, ordinary: func(context.Context, string) bool { return ordinary },
		link:          func(_ context.Context, id string) (bool, bool, bool) { return id != "primary", id != "primary", true },
		offlineSince:  func(string) (time.Time, bool) { return time.Now().Add(-time.Hour), true },
		supportsSpace: func(string) bool { return true },
		lookup: func(_ context.Context, id string) (assistantwire.Device, bool, error) {
			return assistantwire.Device{ID: id, Online: id != "primary", Reachable: id != "primary"}, true, nil
		},
		launcher: func(_ context.Context, id, name string) string {
			if name == "unsupported" {
				return ""
			}
			return name
		}}
	dp := &assistantwire.TrackDispatchDefaults{Launcher: "space-default", Model: "space-model"}
	selected := r.Pick(ctx, target, assistantwire.Device{ID: "primary"}, time.Now(), dp, routeModels{})
	if selected.ID != "backup" {
		t.Fatal(selected)
	}
	bind := func(spec *proto.ExecutionSpec) (assistantwire.StartParams, error) {
		return r.Bind(ctx, target, selected.ID, assistantwire.StartParams{Space: target.Space}, spec, dp, routeModels{})
	}
	p, err := bind(nil)
	if err != nil || !p.RequireLauncher || p.Launcher != "space-default" || p.Model != "space-model" {
		t.Fatal(p, err)
	}
	spec := &proto.ExecutionSpec{Runtime: "claude", Channel: "selected", Model: "selected-model"}
	p, err = bind(spec)
	if err != nil || p.MachineID != "backup" || p.Launcher != "selected" || p.Model != spec.Model {
		t.Fatal(p, err)
	}
	spec.Channel = "unsupported"
	if _, err = bind(spec); err == nil {
		t.Fatal("substituted a different launcher for a model command")
	}
	ordinary = false
	if _, err = bind(nil); err == nil {
		t.Fatal("sent after space became sensitive")
	}
	for _, during := range []string{"space-default", "selected"} {
		ordinary = true
		spec.Channel = "selected"
		r.launcher = func(_ context.Context, _, name string) string {
			if name == during {
				ordinary = false
			}
			return name
		}
		if _, err = bind(spec); err == nil || ordinary {
			t.Fatalf("failed to stop when policy tightened during %s check", during)
		}
	}
}
