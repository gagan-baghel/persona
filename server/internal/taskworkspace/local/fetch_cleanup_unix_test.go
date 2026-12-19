//go:build unix

package local

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/nwverse/persona/server/internal/osproc"
)

func TestWorkspaceGitFailedFetchTracksSurvivingChild(t *testing.T) {
	// A surviving pack writer can close the command's output pipes while
	// retaining the descriptors that belong to the operation.
	cmd := exec.Command("sh", "-c", "sleep 20 >/dev/null 2>&1 & exit 128")
	cmd.SysProcAttr = osproc.GroupAttr()
	err, inFlight := runWorkspaceGit(cmd, true)
	if cmd.Process != nil {
		defer osproc.StopGroup(cmd.Process.Pid, true)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 || !inFlight {
		t.Fatalf("failed fetch returned %v, in flight = %t", err, inFlight)
	}
}
