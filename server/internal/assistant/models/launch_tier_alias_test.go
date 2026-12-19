package models

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A new Agent whose model is one of Claude Code's own tier aliases (#26169). New Agent's form reads the computer's
// Claude Code model list before every start, and that list names several models of each tier, so the alias alone
// fitted all of them. A start on a picked Claude Code launcher was refused as ambiguous; a start that kept the default
// launcher moved to another agent whose catalog passes any ID on (Codex, started with `-m opus`); and a start with no
// model lost the alias Model Settings › Agents names.

type tierAliasHost struct{ *applyBindingHost }

func (h tierAliasHost) MachineByName(ctx context.Context, name string) (assistantwire.Device, bool) {
	return h.Device(ctx, name)
}
func (h tierAliasHost) PlacementHit(context.Context, string, string, i18n.Args)      {}
func (h tierAliasHost) AgentStartListTimeout() time.Duration                         { return time.Second }
func (h tierAliasHost) WithRequestDeviceMemo(ctx context.Context) context.Context    { return ctx }
func (h tierAliasHost) WithoutRequestDeviceMemo(ctx context.Context) context.Context { return ctx }
func (h tierAliasHost) WithRequestDevices(ctx context.Context, _ ...assistantwire.Device) context.Context {
	return ctx
}

// tierAliasComponent is a computer with plain Claude Code and Codex, Model Settings › Agents as binding, and Claude
// Code's model list read once, as New Agent's form reads it. The list has the alias rows opus and sonnet with what
// they stand for here, older models of both tiers, and three Fable models with no row for the alias fable.
func tierAliasComponent(t *testing.T, binding assistantwire.ModelBinding, stored ...StoredLauncher) *Component {
	t.Helper()
	ctx := t.Context()
	launchers := []proto.Launcher{
		{Name: "claude", DisplayName: "Claude Code"},
		{Name: "codex", Agent: "codex", Source: "zshrc", DisplayName: "Codex"},
	}
	rows := map[string][]proto.AgentModel{
		"claude": {
			{ID: "default", Resolved: "claude-opus-5-5", Default: true},
			{ID: "opus", Resolved: "claude-opus-5-5"},
			{ID: "sonnet", Resolved: "claude-sonnet-5-5"},
			{ID: "claude-fable-5-2[1m]", Resolved: "claude-fable-5-2"},
			{ID: "claude-fable-5-1"}, {ID: "claude-fable-5"},
			{ID: "claude-opus-5"}, {ID: "claude-opus-4-8"}, {ID: "claude-sonnet-5"},
		},
		"codex": {{ID: "gpt-6.2-sol", Default: true}, {ID: "gpt-6.1-sol"}},
	}
	h := tierAliasHost{newApplyBindingHost(t)}
	h.SetDevices(assistantwire.Device{ID: "box", Name: "box", Online: true, Reachable: true})
	h.HandleCalls(func(_ context.Context, _, method string, params any) (any, error) {
		switch method {
		case assistantwire.DeviceLaunchersList:
			return map[string]any{"launchers": launchers}, nil
		case assistantwire.DeviceLaunchersModels:
			name, _ := params.(map[string]any)["name"].(string)
			return proto.LauncherModels{Agent: map[bool]string{true: "codex", false: "claude"}[name == "codex"], Models: rows[name]}, nil
		}
		return nil, assistantwire.ErrNoDevice
	})
	for key, value := range map[string]any{discoveredOptInKey: defaultDiscoveredOptInStore(), LaunchersManagedKey: stored} {
		if err := h.MemStore().PutSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	c := New(h)
	c.models.Zshrc = map[string][]proto.Launcher{"box": launchers}
	if err := c.SaveModelRecord(ctx, "agent.new", 0, binding); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AskLauncherModels(ctx, "box", "claude", false); err != nil {
		t.Fatalf("Claude Code's model list: %v", err)
	}
	return c
}

// startParams is what a person's New Agent start on the computer resolves to, as agents.start_params sends it on,
// and the note the app shows with it.
func startParams(t *testing.T, c *Component, launcher, model string) (map[string]any, string, error) {
	t.Helper()
	wire, _, err := c.ResolveLaunch(WithPersonStart(t.Context()), LaunchResolveReq{
		Draft:   assistantwire.LaunchDraftInput{Machine: "box", Workdir: "/code", Launcher: launcher, Model: model},
		DraftFn: launchadapt.DraftFromHTTPSession, Caller: assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
		Lang: i18n.En, AllowUnlistedMachine: true,
	})
	if err != nil {
		return nil, "", err
	}
	params := map[string]any{}
	c.ApplyResolvedToParams(t.Context(), wire, params)
	return params, FormatLaunchNotices(wire, i18n.En), nil
}

func TestStartRunsClaudeTierAliasesOnClaude(t *testing.T) {
	c := tierAliasComponent(t, assistantwire.ModelBinding{Provider: "launcher.claude", Model: "opus", Effort: "max"})
	for _, tc := range []struct {
		name, launcher, model               string
		wantLauncher, wantModel, wantEffort string
	}{
		{"default launcher, an alias the list resolves", "", "opus", "claude", "claude-opus-5-5", "max"},
		{"default launcher, another alias the list resolves", "", "sonnet", "claude", "claude-sonnet-5-5", "max"},
		{"default launcher, an alias the list has no row for", "", "fable", "claude", "fable", "max"},
		{"picked launcher, an alias the list resolves", "claude", "opus", "claude", "claude-opus-5-5", "max"},
		{"picked launcher, an alias the list has no row for", "claude", "fable", "claude", "fable", "max"},
		{"the 1M variant of an alias", "", "opus[1m]", "claude", "claude-opus-5-5[1m]", "max"},
		{"a listed model ID", "", "claude-opus-4-8", "claude", "claude-opus-4-8", "max"},
		// With no model picked, the alias Model Settings names is the model that runs: it is sent, not replaced by
		// whatever the launcher's own settings default to.
		{"no model, default launcher", "", "", "claude", "claude-opus-5-5", "max"},
		{"no model, picked launcher", "claude", "", "claude", "claude-opus-5-5", "max"},
		// A model only another agent lists still moves the start there, with that agent's own effort.
		{"a model only Codex lists", "", "gpt-6.1-sol", "codex", "gpt-6.1-sol", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, note, err := startParams(t, c, tc.launcher, tc.model)
			effort, _ := got["effort"].(string)
			if err != nil || got["launcher"] != tc.wantLauncher || got["model"] != tc.wantModel || effort != tc.wantEffort {
				t.Fatalf("start = %v, %v; want %s with %s at %q", got, err, tc.wantLauncher, tc.wantModel, tc.wantEffort)
			}
			if note != "" {
				t.Fatalf("a start that runs what was asked said %q", note)
			}
		})
	}
}

// A name that is no tier alias and fits several listed models is refused on the launcher it was asked for, naming
// them. It never moves to an agent that lists none of them, whether or not the name says whose model it is.
func TestStartAmbiguousModelStaysOnItsLauncher(t *testing.T) {
	c := tierAliasComponent(t, assistantwire.ModelBinding{Provider: "launcher.claude"})
	for model, fits := range map[string][]string{"claude-opus": {"claude-opus-5-5", "claude-opus-4-8"}, "fab": {"claude-fable-5-1", "claude-fable-5"}} {
		for _, launcher := range []string{"", "claude"} {
			got, _, err := startParams(t, c, launcher, model)
			if err == nil || !strings.Contains(err.Error(), fits[0]) || !strings.Contains(err.Error(), fits[1]) {
				t.Fatalf("%s on launcher %q: start = %v, %v; want a refusal naming %v", model, launcher, got, err, fits)
			}
		}
	}
}

// A provider kept in Persona resolves a tier alias to the model its tier field names, on a start as on a saved pick.
// Its gateway serves no model called "opus", so an alias nothing resolves, or one this computer's menu resolves
// differently, is refused there and never sent as it is.
func TestStartResolvesAManagedProvidersTierAlias(t *testing.T) {
	c := tierAliasComponent(t, assistantwire.ModelBinding{Provider: "launcher.claude"}, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "gw", OpusModel: "claude-opus-5-5",
		Models: []proto.ProviderModel{{ID: "claude-opus-5-5"}, {ID: "claude-opus-4-6"}, {ID: "claude-sonnet-5-5"}, {ID: "claude-sonnet-5"}},
	}})
	if got, _, err := startParams(t, c, "gw", "opus"); err != nil || got["launcher"] != "gw" || got["model"] != "claude-opus-5-5" {
		t.Fatalf("start = %v, %v; want gw with claude-opus-5-5", got, err)
	}
	for _, model := range []string{"sonnet", "opus"} {
		if model == "opus" { // this computer's menu now says another model than the provider's tier field
			c.CacheLauncherModelRows(t.Context(), "box", "gw", []proto.AgentModel{{ID: "claude-opus-4-6", Aliases: []string{"opus"}}})
		}
		if got, _, err := startParams(t, c, "gw", model); err == nil {
			t.Fatalf("%s: start = %v; want a refusal", model, got)
		}
	}
}

// The alias evidence is the asked launcher's where two launchers run one pair: each provider's tier field names its
// own model, and the pair's first launcher by name does not answer for the other.
func TestTierAliasesFollowTheAskedLauncher(t *testing.T) {
	d := testDecl()
	d.Aliases = append(d.Aliases, ExecAlias{Name: "gw-claude-old", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw"}})
	d.modelAliases = map[execModelScope]execModelAliases{
		{launcher: "gw-claude"}:     {"opus": "claude-opus-5-5"},
		{launcher: "gw-claude-old"}: {"opus": "claude-opus-4-8"},
	}
	listed := []proto.ChannelModel{{Canonical: "claude-opus-5-5"}, {Canonical: "claude-opus-4-8"}}
	pair := execPair{runtime: "claude", channel: "gw"}
	for asked, want := range map[string]string{"": "claude-opus-5-5", "gw-claude": "claude-opus-5-5", "gw-claude-old": "claude-opus-4-8", "gw-codex": "claude-opus-5-5"} {
		pinned, own := d.tierAliasesOn("m1", pair, asked, listed)
		if pinned["opus"] != want || len(pinned) != 1 || strings.Join(own, " ") != "sonnet haiku fable" {
			t.Fatalf("asked %q: pinned %v, own %v; want opus as %s and the rest the CLI's own", asked, pinned, own, want)
		}
	}
	if pinned, own := d.tierAliasesOn("m1", execPair{runtime: "codex", channel: "gw"}, "", listed); pinned != nil || own != nil {
		t.Fatalf("another runtime got aliases: %v, %v", pinned, own)
	}
}
