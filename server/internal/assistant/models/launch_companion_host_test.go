package models

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A start that names the Antigravity companion as its host and no launcher runs the companion's own launcher, not a
// default of another kind the companion cannot run, and says so; a default that is an agy launcher (listed, or managed
// and not listed) stays, as does a default balanced pool of agy launchers. No companion launcher, or several to choose
// from, is refused, naming them, before anything starts (#30253).
func TestResolveLaunchCompanionHostWithoutALauncher(t *testing.T) {
	companion := proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy, BuiltinCompanion: true}
	for _, tc := range []struct {
		name, deflt string
		managed     bool     // deflt is a managed agy launcher the computer does not list
		pool        []string // the launchers of the user's default balanced pool, nil for none
		launchers   []proto.Launcher
		want        string // the launcher that runs
		noted       string // what the notices say, with the default's name, when the case says
		key, says   string // a refusal's message key, and what it says
	}{
		{name: "no default", launchers: []proto.Launcher{companion}, want: "agy"},
		{name: "a claude default", deflt: "claude", launchers: []proto.Launcher{companion}, want: "agy", noted: "Antigravity"},
		{name: "a listed agy default", deflt: "agy-wrapper", want: "agy-wrapper",
			launchers: []proto.Launcher{companion, {Name: "agy-wrapper", Agent: "agy", Source: "path", Assistant: true}}},
		{name: "a managed agy default", deflt: "agy-wrapper", managed: true, launchers: []proto.Launcher{companion}, want: "agy-wrapper"},
		{name: "an agy default pool", pool: []string{"agy", "agy-wrapper"}, managed: true, launchers: []proto.Launcher{companion}},
		{name: "not connected", deflt: "claude", launchers: []proto.Launcher{{Name: "agy", Agent: "agy", Source: "zshrc"}},
			key: "assistant-tasks.launcher_companion_none"},
		{name: "several", deflt: "claude", key: "assistant-tasks.launcher_companion_several", says: "agy, agy-pro",
			launchers: []proto.Launcher{companion, {Name: "agy-pro", Agent: "agy", Source: proto.HostAgy}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newRoleLaunchComponent(t, tc.launchers...)
			h.settings.collaborationRoles = false
			ctx := t.Context()
			if tc.managed {
				putLaunchers(t, c, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "agy-wrapper", Agent: "agy"}})
			}
			if tc.deflt != "" {
				if err := c.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher." + tc.deflt}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pool != nil {
				var candidates []TierCandidate
				for _, l := range tc.pool {
					candidates = append(candidates, TierCandidate{Launcher: l})
				}
				putRoleLaunchProfile(t, h, map[string]ModelTier{"dev": {Launcher: tc.pool[0], Candidates: candidates, Balanced: true}})
			}
			draft := assistantwire.LaunchDraftInput{Machine: "box", Workdir: "/code/app", Host: proto.HostAgy}
			got, _, err := c.ResolveLaunch(ctx, LaunchResolveReq{Draft: draft, DraftFn: launchadapt.DraftFromTaskPlan, TaskDispatch: true})
			if tc.key != "" {
				var said *i18n.Message
				if !errors.As(err, &said) || said.Key != tc.key || !strings.Contains(err.Error(), tc.says) {
					t.Fatalf("resolved %+v, error %v; want it refused with %s", got, err, tc.key)
				}
				return
			}
			launcher := cmp.Or(got.LegacyLauncher, got.Runtime)
			if err != nil || tc.want != "" && launcher != tc.want || tc.pool != nil && (got.Preset != "dev" || !slices.Contains(tc.pool, launcher)) {
				t.Fatalf("resolved launcher %q, preset %q, error %v; want %q (pool %q)", launcher, got.Preset, err, tc.want, tc.pool)
			}
			if notes := FormatLaunchNotices(got, i18n.En); tc.noted != "" && (!strings.Contains(notes, tc.noted) || !strings.Contains(notes, tc.deflt)) {
				t.Fatalf("notices %q, want them to say %q and the default %q", notes, tc.noted, tc.deflt)
			}
		})
	}
}

// The companion runs nothing but agy: a start that names it for a launcher of another kind is refused; any other host,
// an agy launcher, or an agent the hub could not tell (the node's to judge) passes.
func TestCheckHostLauncher(t *testing.T) {
	for _, tc := range []struct {
		host, agent string
		refused     bool
	}{
		{host: proto.HostAgy, agent: "claude", refused: true},
		{host: proto.HostAgy, agent: "agy"},
		{host: proto.HostAgy},
		{host: proto.EngineHerdr, agent: "claude"},
		{agent: "claude"},
	} {
		err := CheckHostLauncher(map[string]any{"host": tc.host, "launcher": "claude"}, StartAgent{Agent: tc.agent})
		if tc.refused != (err != nil) || tc.refused && (!strings.Contains(err.Error(), "runs only the Antigravity CLI") || !strings.Contains(err.Error(), "launcher claude")) {
			t.Fatalf("host %q, agent %q: %v", tc.host, tc.agent, err)
		}
	}
}
