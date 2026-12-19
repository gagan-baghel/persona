package nodecua

// shared.go holds small dependency-neutral helpers the CUA/LCU cluster uses. They stay inside the module so the
// optional package does not grow the node root's grandfathered nodekit package (whose net size may not grow relative
// to main) and never imports the node root.

import (
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
)

// randomHex returns n cryptographically random bytes encoded as lowercase hex.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// clearBytes zeroes every byte slice in place (secret values after use).
func clearBytes(values [][]byte) {
	for _, v := range values {
		clear(v)
	}
}

// killGroupOnCancel makes cmd's whole process group terminate when its context is cancelled and bounds the wait on
// the pipe. The node root adds its own platform desktop-job setup for its long-lived children; the Cua/Lcu installers
// need only this minimal shape (they run on desktop OSes).
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = osproc.SessionGroupAttr()
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return osproc.StopGroup(cmd.Process.Pid, true)
	}
	cmd.WaitDelay = 2 * time.Second
}
