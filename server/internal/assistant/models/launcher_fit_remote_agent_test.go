package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A launcher whose agy runs on remote agents (proto.Launcher.RemoteAgent) is never picked in place of another: it runs
// only when someone picks it.
func TestLauncherReplacementSkipsRemoteAgentLaunchers(t *testing.T) {
	remote := proto.Launcher{Name: "agy-remote-cli", Agent: "agy", Source: "zshrc", DisplayName: "Antigravity CLI (remote)", RemoteAgent: true}
	wrapper := proto.Launcher{Name: "agy-research", Agent: "agy", Source: "path", RemoteAgent: true}
	local := proto.Launcher{Name: "agy", Agent: "agy", Source: "zshrc", DisplayName: "Antigravity CLI"}
	if got := LauncherInsteadForFamily(assistantwire.Device{}, []proto.Launcher{remote, wrapper, local}, "agy"); got != "agy" {
		t.Fatalf("replacement = %q, want the local agy", got)
	}
	if got := LauncherInsteadForFamily(assistantwire.Device{}, []proto.Launcher{remote, wrapper}, "agy"); got != "claude" {
		t.Fatalf("replacement = %q, want no remote launcher", got)
	}
}

// The launcher list never offers a remote-agent launcher for model requests: the node refuses them there. (Like any
// discovered agy wrapper, the row is shown only once the user turns it on; the test turns everything on.)
func TestLauncherViewsKeepRemoteAgentOutOfModelRuns(t *testing.T) {
	s, _ := discoveredTestService(t)
	s.discoveredAllowAll = true
	zshrc := []ZshrcLaunchers{{MachineID: "box-a", Launchers: []proto.Launcher{
		{Name: "agy", Source: "zshrc", Agent: "agy", DisplayName: "Antigravity CLI"},
		{Name: "agy-remote-cli", Source: "zshrc", Agent: "agy", DisplayName: "Antigravity CLI (remote)", RemoteAgent: true},
	}}}
	seen := map[string]bool{}
	for _, v := range s.LauncherViewsFrom(t.Context(), zshrc, s.StoredLaunchers(t.Context())) {
		seen[v.Name] = true
		if want := v.Name == "agy"; (len(v.ModelRunMachines) > 0) != want {
			t.Errorf("%s model-run machines = %v, want any: %v", v.Name, v.ModelRunMachines, want)
		}
	}
	if !seen["agy"] || !seen["agy-remote-cli"] {
		t.Fatalf("views = %v", seen)
	}
}
