package models

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// WritePresets writes each preset read for a computer on a line of its own, with what it runs, its description and
// whether its launcher failed its latest check; a computer whose presets could not be read gets one line saying so,
// and one that was not read gets none.
func TestWritePresets(t *testing.T) {
	read := Presets{
		"box": {presets: []WorkerPreset{
			{Name: "deep", Launcher: "gateway", Model: "gw-deep", Effort: "high", Description: "the deep one", Unavailable: true},
			{Name: "quick", Launcher: "gateway", ResolvedModel: "gw-quick", FallbackModels: []string{"gw-a", "gw-b"}},
		}},
		"l4":    {err: errors.New("no launcher list here")},
		"empty": {},
	}
	var b strings.Builder
	for _, machine := range []string{"box", "l4", "empty", "gone"} {
		WritePresets(&b, read, machine)
	}
	want := "  - tier deep: gateway · gw-deep · high (the deep one); unavailable now: its launcher's latest check failed\n" +
		"  - tier quick: gateway · gw-quick (fallback: gw-a / gw-b)\n" +
		"  - its Agent presets could not be read this time\n"
	if got := b.String(); got != want {
		t.Fatalf("WritePresets wrote\n%q\nwant\n%q", got, want)
	}
}

// LaunchWhere is the folder, then the tier the launch named with what it resolved to, else the model it resolved to,
// then the launch's notices, in the user's language.
func TestLaunchWhere(t *testing.T) {
	note := []assistantwire.LaunchNoticeWire{{Kind: "note", Text: "kept on gw-quick"}}
	for _, tc := range []struct {
		name, lang, tier string
		resolved         *assistantwire.ResolvedLaunchWire
		want             string
	}{
		{name: "not resolved", lang: "en", tier: "deep", want: "/w"},
		{name: "tier", lang: "en", tier: "deep", resolved: &assistantwire.ResolvedLaunchWire{
			Runtime: "claude", LegacyLauncher: "gateway", Model: "gw-deep", Effort: "high", Speed: "fast", Notices: note,
		}, want: "/w · preset deep: gateway · gw-deep · high · fast · kept on gw-quick"},
		{name: "tier on the runtime with the launcher's own model", lang: "en", tier: "quick", resolved: &assistantwire.ResolvedLaunchWire{
			Runtime: "codex", Model: "gpt-x", Effort: "low", Sources: assistantwire.LaunchSourcesWire{Model: "launcher_default"},
		}, want: "/w · preset quick: codex · low"},
		{name: "model", lang: "en", resolved: &assistantwire.ResolvedLaunchWire{Runtime: "claude", Model: "m1", Notices: note},
			want: "/w · model: m1 · kept on gw-quick"},
		{name: "the launcher's own model", lang: "en", resolved: &assistantwire.ResolvedLaunchWire{
			Runtime: "claude", Model: "m1", Sources: assistantwire.LaunchSourcesWire{Model: "launcher_default"},
		}, want: "/w"},
		{name: "tier in Chinese", lang: "zh-Hans", tier: "deep", resolved: &assistantwire.ResolvedLaunchWire{Runtime: "claude", Model: "m1"},
			want: "/w · 预设 deep：claude · m1"},
		{name: "model in Japanese", lang: "ja", resolved: &assistantwire.ResolvedLaunchWire{Runtime: "claude", Model: "m1"},
			want: "/w · モデル：m1"},
	} {
		if got := LaunchWhere(i18n.Lang(tc.lang), "/w", tc.tier, tc.resolved); got != tc.want {
			t.Errorf("%s: LaunchWhere = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// PresetsOn reads each computer's presets where its new Agents start, and asks no computer while the profile in use
// has no tiers; A2AComputers lists the computers a launch can go to with those presets and the launch catalog's
// runtimes of the online ones.
func TestPresetsOnAndA2AComputers(t *testing.T) {
	s, f := launcherFitHubM7(t) // box has the launcher gateway, l4 has other, server's launcher list fails
	ctx := t.Context()
	f.mu.Lock()
	f.devices = append(f.devices, assistantwire.Device{ID: "far", Name: "far", Home: "/home/me", Online: true, Reachable: true})
	f.devices[1].Online, f.devices[1].Reachable = false, false // l4
	devices := slices.Clone(f.devices)
	f.mu.Unlock()
	callsNow := func() []assistantwire.DeviceCall {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Clone(f.calls)
	}

	noneAsked := func(what string) {
		t.Helper()
		before := callsNow()
		if got := s.PresetsOn(ctx, devices); len(got) != 0 {
			t.Fatalf("%s: PresetsOn = %+v", what, got)
		}
		if after := callsNow(); !reflect.DeepEqual(after, before) {
			t.Fatalf("%s: PresetsOn asked the computers: %+v", what, after[len(before):])
		}
	}
	if err := s.host.Store().PutSetting(ctx, ModelProfileStateKey, ModelProfileState{}); err != nil {
		t.Fatal(err)
	}
	noneAsked("no profile in use")
	saveTiersSR(t, s, map[string]ModelTier{})
	noneAsked("a profile in use with no tiers")

	saveTiersSR(t, s, map[string]ModelTier{
		"deep":      {Launcher: "gateway", Model: "gw-deep", Effort: "high", Description: "the deep one"},
		"elsewhere": {Launcher: "other", Model: "o-1"},
	})
	resets := time.Now().Add(2 * time.Hour)
	s.RecordHealth(ctx, "box", "gateway", HealthResult{Err: "usage limit reached", Source: HealthSourceSession,
		Kind: ErrKindUsageLimit, ResetsAt: &resets})
	if got := s.PresetsOn(ctx, nil); len(got) != 0 {
		t.Fatalf("no computers: PresetsOn = %+v", got)
	}
	read := s.PresetsOn(ctx, []assistantwire.Device{devices[0], devices[2]}) // server, box
	var b strings.Builder
	for _, machine := range []string{"server", "l4", "box"} {
		b.WriteString(machine + "\n")
		WritePresets(&b, read, machine)
	}
	want := "server\n  - its Agent presets could not be read this time\nl4\nbox\n" +
		"  - tier deep: gateway · gw-deep · high (the deep one); unavailable now: its launcher's latest check failed\n"
	if got := b.String(); got != want {
		t.Fatalf("PresetsOn, as WritePresets writes it:\n%s\nwant\n%s", got, want)
	}

	var asked []string
	allowed := func(_ context.Context, cfg assistantwire.A2AConfig, machine string) bool {
		if !cfg.LaunchAllowed() {
			t.Errorf("allowed got another config: %+v", cfg)
		}
		asked = append(asked, machine)
		return machine != "far"
	}
	boxPresets, err := s.MachinePresets(ctx, "box", AgentStartHost(devices[2], ""))
	if err != nil || len(boxPresets) != 1 || boxPresets[0].Name != "deep" || !boxPresets[0].Unavailable {
		t.Fatalf("box's presets = %+v, %v", boxPresets, err)
	}
	runtimes := map[string][]assistantwire.LaunchCatalogRuntime{}
	for _, mc := range s.LaunchCatalog(ctx, "") {
		runtimes[string(mc.Machine)] = mc.Runtimes
	}
	if len(runtimes["server"]) == 0 || len(runtimes["box"]) == 0 {
		t.Fatalf("the launch catalog has no runtimes for server or box: %+v", runtimes)
	}
	wantAll := []A2AComputer{
		{Machine: "server", Name: "server", Online: true, Runtimes: runtimes["server"], Unread: true},
		{Machine: "l4", Name: "l4"},
		{Machine: "box", Name: "box", Online: true, Presets: boxPresets, Runtimes: runtimes["box"]},
	}
	if got := s.A2AComputers(ctx, assistantwire.A2AConfig{}, "", allowed); !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("A2AComputers = %+v\nwant %+v", got, wantAll)
	}
	if want := []string{"server", "l4", "box", "far"}; !slices.Equal(asked, want) {
		t.Fatalf("allowed was asked about %q, want %q", asked, want)
	}

	asked = nil
	if got := s.A2AComputers(ctx, assistantwire.A2AConfig{}, "box", allowed); !reflect.DeepEqual(got, wantAll[2:]) {
		t.Fatalf("A2AComputers for box = %+v\nwant %+v", got, wantAll[2:])
	}
	if want := []string{"box"}; !slices.Equal(asked, want) {
		t.Fatalf("allowed was asked about %q, want %q", asked, want)
	}

	asked = nil
	off := false
	if got := s.A2AComputers(ctx, assistantwire.A2AConfig{Launch: &off}, "", allowed); got == nil || len(got) != 0 || asked != nil {
		t.Fatalf("launching off: A2AComputers = %#v, allowed asked about %q", got, asked)
	}
}
