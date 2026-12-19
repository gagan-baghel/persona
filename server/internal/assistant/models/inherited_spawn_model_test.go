package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInheritedSpawnModelReadsOnlyTheParentsCatalog(t *testing.T) {
	const launcher, reply, route = "relay", "upstream/model-x", "relay/model-x"
	requested, launcherDefault := "explicit/model", ""
	for _, tc := range []struct {
		name, host, defaultHost, source, reported, want string
		requested                                       *string
		exact                                           bool
		reads                                           int
	}{
		{name: "requested", reported: reply, requested: &requested, want: requested},
		{name: "launcher default", reported: reply, requested: &launcherDefault},
		{name: "no model"},
		{name: "exact node row on cold fleet", host: "herdr", exact: true, reported: reply, want: reply, reads: 1},
		{name: "shell provider", host: "herdr", reported: reply, want: reply, reads: 1},
		{name: "runtime owns the same name", host: "paseo", reported: reply, want: route, reads: 1},
		{name: "default engine owns the same name", defaultHost: "paseo", reported: reply, want: route, reads: 1},
		{name: "runtime source without a host", source: proto.SourceRuntime, reported: reply, want: route, reads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newReviewCodeComponent(t)
			h.base.SetDevices(assistantwire.Device{ID: "box", Online: true, Engine: tc.defaultHost}, assistantwire.Device{ID: "other", Online: true})
			if !tc.exact {
				launchers := []StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: launcher, Model: reply}}}
				if err := c.PutSetting(t.Context(), LaunchersManagedKey, launchers); err != nil {
					t.Fatal(err)
				}
			}
			rows := []proto.AgentModel{{ID: route, Resolved: reply}}
			if tc.exact {
				rows = append(rows, proto.AgentModel{ID: reply})
			}
			reads := 0
			h.base.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
				args, ok := params.(map[string]any)
				if device != "box" || method != assistantwire.DeviceLaunchersModels || !ok || args["name"] != launcher ||
					args["refresh"] != false || (tc.host != "" && args["host"] != tc.host) {
					t.Fatalf("unexpected inventory read on %s: %s %v", device, method, params)
				}
				reads++
				return proto.LauncherModels{Models: rows}, nil
			})
			parent := proto.Session{Launcher: launcher, Model: tc.reported, RequestedModel: tc.requested, Host: tc.host, SourceKind: tc.source}
			if got := c.InheritedSpawnModel(t.Context(), "box", parent); got != tc.want || reads != tc.reads {
				t.Fatalf("model %q with %d catalog reads, want %q with %d", got, reads, tc.want, tc.reads)
			}
		})
	}
}

type spawnCatalogHost struct{ *reviewCodeHost }

func (spawnCatalogHost) SameMachine(a, b string) bool { return a == b }

func TestInheritedSpawnModelUsesDeclarationsOnTheParentsMachine(t *testing.T) {
	const reply, route, gateway = "upstream/model-x", "relay/model-x", "https://relay.example.invalid"
	ctx := t.Context()
	c, h := newReviewCodeComponent(t)
	c.host = spawnCatalogHost{h}
	h.base.SetDevices(assistantwire.Device{ID: "box", Online: true}, assistantwire.Device{ID: "other", Online: true})
	for key, value := range map[string]any{
		LaunchersManagedKey: []StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "scoped", Model: reply},
			Share: ShareSelected, ScopeMachines: []string{"other"}}},
		LaunchersZshrcKey: map[string][]proto.Launcher{
			"box":   {{Name: "shell", Source: "zshrc", BaseURL: gateway + "/v1"}, {Name: "wrapper", Source: "path", Model: reply}},
			"other": {{Name: "other-shell", Source: "zshrc", BaseURL: gateway}},
		},
		LaunchersCustomModelsKey: []CustomModel{
			{Machine: "box", Launcher: "remembered", Model: reply}, {Machine: "other", Launcher: "other-pick", Model: reply},
		},
	} {
		if err := c.PutSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	h.base.HandleAppCalls(func(_ context.Context, app, method string, _ any) (any, error) {
		if app != assistantwire.AppPlugins || method != assistantwire.PluginsPresets {
			t.Fatalf("unexpected app call %s %s", app, method)
		}
		return map[string]any{"presets": []LauncherPreset{{ID: "plugin/gw", Kind: "launcher", BaseURL: gateway, Models: []extwire.ProviderModel{{ID: reply}}}}}, nil
	})
	for name, want := range map[string]string{"remembered": reply, "shell": reply, "wrapper": reply,
		"scoped": route, "other-shell": route, "other-pick": route, "unknown": route} {
		t.Run(name, func(t *testing.T) {
			h.base.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
				if device != "box" || method != assistantwire.DeviceLaunchersModels || params.(map[string]any)["name"] != name {
					t.Fatalf("unexpected inventory read on %s: %s %v", device, method, params)
				}
				return proto.LauncherModels{Models: []proto.AgentModel{{ID: route, Resolved: reply}}}, nil
			})
			got := c.InheritedSpawnModel(ctx, "box", proto.Session{Launcher: name, Model: reply, Host: "herdr"})
			if got != want {
				t.Fatalf("model %q, want %q for box/%s", got, want, name)
			}
		})
	}
}
