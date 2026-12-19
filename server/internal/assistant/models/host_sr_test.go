package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// What the tests of the start routes (start_preset_routes_test.go and session_start_options_test.go) and the models
// tests in models_moved_sr_test.go, moved here from the root package for #7891, need beyond serviceHost: copies of
// the root's test fixtures they used, each saying what of the root's it is. They carry the suffix SR so that tests
// moved here by another change at the same time cannot declare the same name twice.

// saveTiersSR is the root's saveTiers (testkit_conversation): a model profile with these tiers in use.
func saveTiersSR(t *testing.T, s *Component, tiers map[string]ModelTier) {
	t.Helper()
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{{ID: "p", Name: "P", Tiers: tiers}}}
	if err := s.host.Store().PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "p"}); err != nil {
		t.Fatal(err)
	}
}

// defaultsHubSR is the root's defaultsHub (testkit_conversation): launcherFitHubM7 (box has the launcher gateway, l4
// has other; Model Settings › Agents runs gateway's gw-model at high) with three presets in use.
func defaultsHubSR(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	s, f := launcherFitHubM7(t)
	saveTiersSR(t, s, map[string]ModelTier{
		"deep":  {Launcher: "gateway", Model: "gw-deep", Effort: "high"},
		"quick": {Launcher: "gateway", Model: "gw-quick"},
		"plain": {Launcher: "claude", Model: "claude-plain"},
	})
	return s, f
}

// guestServiceSR is the root's guestService (testkit_conversation) as the start-options tests use it: the hub with
// the machine "server" and the component on it with an in-memory store. The root's also saved the assistant's machine
// as "server", which the hub's hello already names, and gave the Service a guest extension, which the start-options
// route never reads.
func guestServiceSR(t *testing.T) (*serviceHost, *Component) {
	t.Helper()
	f := newFakeHub().withMachine()
	return f, newTestService(t, f)
}

// readonlyTaskServiceSR is the root's readonlyTaskService (testkit_task): the hub with the machine box, whose launcher
// list names Claude Code, and the component on it with no database.
func readonlyTaskServiceSR(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub()
	f.sessions["box"] = nil
	f.launcherList = []proto.Launcher{{Name: "claude", Agent: "claude"}}
	f.ownModels = true
	return newStorelessService(t, f), f
}
