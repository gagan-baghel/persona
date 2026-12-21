package node

import (
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/localpath"
)

var errDirUnavailable = errors.New("directory unavailable")

var dirProbeEval = localpath.ProbeDirectory

func (n *Node) dirReadable(dir string, deadline time.Time) (string, bool) {
	if n == nil {
		return dirProbeEval(dir)
	}
	return n.dirProbes.Readable(dir, deadline, dirProbeEval)
}

func (n *Node) resolveReadableDir(dir string, deadline time.Time) (string, error) {
	real, ok := n.dirReadable(dir, deadline)
	if !ok {
		return "", errDirUnavailable
	}
	return real, nil
}
