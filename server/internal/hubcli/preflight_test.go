package hubcli

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/upgrade"
)

func TestPreflightExportsCompiledDeclaration(t *testing.T) {
	if os.Getenv("PREFLIGHT_EXPORT_FIXTURE") == "1" {
		if err := Hub(t.Context(), update.Build{}, []string{"preflight", "--export"}); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	home := t.TempDir()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPreflightExportsCompiledDeclaration$")
	command.Env = []string{"PREFLIGHT_EXPORT_FIXTURE=1", "PERSONA_HOME=" + home}
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	manifest := update.Manifest{MinAppBuild: -1, MinClientProtocol: -1}
	if err := json.Unmarshal(output, &manifest); err != nil || manifest.Protocol != proto.Protocol || manifest.MinAppBuild != proto.MinAppBuild || manifest.MinClientProtocol != proto.MinClientProtocol {
		t.Fatalf("wrong compiled declaration: %s, %v", output, err)
	}
	if err := upgrade.VerifyPublishedHubPolicy(manifest.HubPreflight); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("export changed the installation: %v, %v", entries, err)
	}
}
