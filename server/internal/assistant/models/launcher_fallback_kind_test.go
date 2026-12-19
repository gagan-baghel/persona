package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A managed Claude provider is a substitute of the same kind; one whose list is known and lacks the model runs its own
// default, and the note says the model was dropped (a list that can't be read counts as having it, launcherHasModel).
func TestMainChatFallbackToAManagedLauncherDropsAModelItLacks(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	ctx := context.Background()
	s, f := kindFixtureM7(t)
	fastLauncherRecoveryM7(t)
	f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"wrap": {"gw"}}}}
	f.devices[0].ClaudeVersion = ""
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}})
	f.agentModels["gw"] = []proto.AgentModel{{ID: "m1"}} // its list is known, without the model
	params := map[string]any{"launcher": "wrap", "model": "claude-opus-5-5"}
	note, err := s.FinishMainChatModel(ctx, "server", "assistant", params, false)
	if err != nil || params["launcher"] != "gw" || params["model"] == "claude-opus-5-5" ||
		note != i18n.T(s.host.Lang(ctx), "assistant-start.launcher_swapped_model", i18n.Args{"launcher": "wrap", "machine": "box", "to": "gw", "model": "claude-opus-5-5"}) {
		t.Fatalf("%v %q %v", params, note, err)
	}
}

// A new Agent's default launcher that is hidden still starts (#4659): hiding takes it out of the pickers only.
func TestAgentStartKeepsAHiddenDefault(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	ctx := context.Background()
	s, _ := launcherFitHubM7(t)
	if err := s.PutSetting(ctx, LaunchersHiddenKey, []string{"gateway"}); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"launcher": "gateway"}
	note, _, err := s.FitLauncher(ctx, assistantwire.Device{ID: "box", Name: "box", ClaudeVersion: "2.1.0"}, StartPick{}, params)
	if err != nil || note != "" || params["launcher"] != "gateway" {
		t.Fatalf("hidden default: %v %q %v", params, note, err)
	}
}
