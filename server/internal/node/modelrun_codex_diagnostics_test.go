package node

import (
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/modelpool"
)

func TestCodexStderrIgnoresNoTerminalWarnings(t *testing.T) {
	for _, pid := range []string{"-1", "123"} {
		noise := "bash: cannot set terminal process group (" + pid + "): Inappropriate ioctl for device\nbash: no job control in this shell\n"
		for _, failure := range []string{"", "bash: unexpected EOF while looking for matching `\"'", "error: required option unavailable"} {
			got := checkOutput(modelpool.CodexStderrText(noise + failure))
			if got != failure {
				t.Errorf("got %q want %q", got, failure)
			}
		}
	}
}
