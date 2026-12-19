package nodecmd

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/osproc"
)

// runAgy is `personad agy [agy args…]`: the agy on PATH, started with a fresh random token for its language server, so
// the local node can pass the phone's messages to it in a terminal no engine runs, such as Warp (node/agyoutside.go).
// An alias makes it the user's plain `agy` (docs/integrations/runtimes.md "agy in your own terminal").
func runAgy(stop func(), args []string) error {
	bin, err := exec.LookPath("agy")
	if err != nil {
		return errors.New("agy is not on PATH: install the Antigravity CLI first")
	}
	if self, err := os.Executable(); err == nil && sameFile(self, bin) {
		return errors.New("the agy on PATH is " + CommandName() + " itself: use an alias (alias agy='" + CommandName() + " agy') instead")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	stop()
	return osproc.Exec(bin, append([]string{bin}, args...), node.AgyTerminalEnv(os.Environ(), hex.EncodeToString(b)))
}

func sameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}
