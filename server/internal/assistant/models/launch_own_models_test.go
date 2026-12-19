package models

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A managed provider's own models (its default, its tier slots) are models it runs, whether or not its checked list
// repeats them: Settings shows the default as checked and the New Agent picker offers every slot, so a task that
// names one must not be refused as "not available here" while the same launcher starts it when nothing is named.
func TestDispatchRunsLauncherOwnModels(t *testing.T) {
	gateway := func(edit func(*StoredLauncher)) StoredLauncher {
		l := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "example-gateway", Kind: "launcher", API: "messages", Auth: "bearer", BaseURL: "https://gateway.example.com",
			Models: []proto.ProviderModel{{ID: "example-claude-model"}, {ID: "Example-GPT-Model"}},
		}, Share: "all", KeySealed: "sealed", Created: time.Now(), Updated: time.Now()}
		l.GatewayCatalog = &gatewayModelCatalog{SyncedAt: time.Now(), Models: []proto.ProviderModel{
			{ID: "example-claude-model"}, {ID: "Example-GPT-Model"}, {ID: "gpt-new-model"}, {ID: "gpt-unchecked-model"},
		}}
		edit(&l)
		return l
	}
	for _, tc := range []struct {
		name, model, want, refused string
		edit                       func(*StoredLauncher)
	}{
		{name: "default model", model: "gpt-new-model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.Model = "gpt-new-model" }},
		{name: "default model named in another case", model: "GPT-New-Model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.Model = "gpt-new-model" }},
		{name: "default model with a context marker", model: "gpt-new-model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.Model = "gpt-new-model[1m]" }},
		{name: "tier slot", model: "gpt-new-model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.OpusModel = "gpt-new-model" }},
		{name: "subagent model", model: "gpt-new-model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.SubagentModel = "gpt-new-model" }},
		{name: "listed model in another case keeps the listed spelling", model: "example-gpt-model", want: "Example-GPT-Model",
			edit: func(l *StoredLauncher) { l.Model = "example-gpt-model" }},
		{name: "checked model", model: "gpt-new-model", want: "gpt-new-model",
			edit: func(l *StoredLauncher) { l.Models = append(l.Models, proto.ProviderModel{ID: "gpt-new-model"}) }},
		// The gateway's catalog is what Settings offers to check, not what the provider runs (#28683).
		{name: "unchecked catalog model", model: "gpt-unchecked-model", refused: "gpt-unchecked-model is not available here",
			edit: func(l *StoredLauncher) {}},
		// Claude Code resolves its own aliases: a slot holding one adds no model called "opus".
		{name: "alias in a slot", model: "opus", refused: "opus is not available here",
			edit: func(l *StoredLauncher) { l.Model = "opus"; l.HaikuModel = "default" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newRoleLaunchComponent(t)
			if err := h.MemStore().PutSetting(t.Context(), LaunchersManagedKey, []StoredLauncher{gateway(tc.edit)}); err != nil {
				t.Fatal(err)
			}
			got, _, err := c.ResolveLaunch(t.Context(), LaunchResolveReq{
				Draft:   assistantwire.LaunchDraftInput{Machine: "box", Launcher: "example-gateway", Model: tc.model},
				DraftFn: launchadapt.DraftFromTaskPlan, TaskDispatch: true,
			})
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("task with model %q = %+v, %v; want refused with %q", tc.model, got, err, tc.refused)
				}
				return
			}
			if err != nil || got.Channel != "example-gateway" || got.EffectiveModel() != tc.want {
				t.Fatalf("task with model %q = channel %q model %q, %v; want %q on example-gateway", tc.model, got.Channel, got.EffectiveModel(), err, tc.want)
			}
		})
	}
}

// A provider that lists no models keeps a channel that lists none: it stays passthrough, so naming its default does
// not turn it into the only model it runs.
func TestDispatchLauncherWithoutListStaysPassthrough(t *testing.T) {
	c, h := newRoleLaunchComponent(t)
	l := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "example-gateway", Kind: "launcher", API: "messages", Auth: "bearer", BaseURL: "https://gateway.example.com",
		Model: "example-default-model",
	}, Share: "all", KeySealed: "sealed", Created: time.Now(), Updated: time.Now()}
	if err := h.MemStore().PutSetting(t.Context(), LaunchersManagedKey, []StoredLauncher{l}); err != nil {
		t.Fatal(err)
	}
	got, _, err := c.ResolveLaunch(t.Context(), LaunchResolveReq{
		Draft:   assistantwire.LaunchDraftInput{Machine: "box", Launcher: "example-gateway", Model: "example-other-model"},
		DraftFn: launchadapt.DraftFromTaskPlan, TaskDispatch: true,
	})
	if err != nil || got.EffectiveModel() != "example-other-model" {
		t.Fatalf("task on a provider with no model list = model %q, %v; want the named model passed through", got.EffectiveModel(), err)
	}
}
