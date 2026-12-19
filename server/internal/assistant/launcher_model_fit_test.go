//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A start whose launcher refused its model ("Unknown model ID: gemini") suggests that same launcher first: retried
// with only its name, it runs its own default model. agy is no longer left out because it is the one that failed.
func TestRetryLaunchersKeepTheLauncherAfterAModelFailure(t *testing.T) {
	f := newFakeHub().withMachine()
	f.sessions["box"] = nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/u", Online: true, Reachable: true},
		{ID: "box", Name: "box", Home: "/home/u", Online: true, Reachable: true, ClaudeVersion: "2.1.300"},
	}
	f.launcherList = []proto.Launcher{
		{Name: "work", Agent: "claude", Source: "zshrc"},
		{Name: "agy", Agent: "agy", Source: proto.HostAgy},
	}
	s := newTestService(t, f)
	ctx := context.Background()
	m := f.devices[1]
	task := PlanTask{Machine: "box", Launcher: "agy", Model: "gemini", Title: "Draft a synthetic summary",
		ErrorArgs: map[string]string{"launcher": "agy"}}
	got := s.retryLaunchers(ctx, m, task, errors.New("Unknown model ID: gemini"))
	if len(got) == 0 || got[0] != "agy" {
		t.Fatalf("retryLaunchers after a model failure = %v, want agy first", got)
	}
	if !slices.Contains(got, "claude") && !slices.Contains(got, "work") {
		t.Fatalf("retryLaunchers dropped the other launchers: %v", got)
	}
	// Any other launcher failure still suggests only the others.
	got = s.retryLaunchers(ctx, m, task, errors.New("401 Unauthorized: invalid api key"))
	if slices.Contains(got, "agy") {
		t.Fatalf("retryLaunchers after an auth failure = %v, want agy left out", got)
	}
}
