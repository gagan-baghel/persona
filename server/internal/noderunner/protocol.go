// Package noderunner hosts a headless process independently of the node control plane. A node process adopts the
// runners an earlier one handed over (adopt.go); every resident node hosts its conversations in runners and announces
// session_host_v1 for the verified hot handover.
//
//persona:layer application
package noderunner

import (
	"errors"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/lazyre"
)

const MaxLogBytes int64 = 64 << 20

// A 16 MiB Claude stream-json line expands by 4/3 when encoded as event data.
const maxFrame = 24 << 20

var validID = lazyre.New(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func paths(dir, conv string) (string, string, error) {
	if !validID.MatchString(conv) {
		return "", "", errors.New("invalid runner conversation id")
	}
	root, err := runnerRoot(dir, conv)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(root, conv+".sock"), filepath.Join(root, conv+".json"), nil
}
