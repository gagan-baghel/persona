package node

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A node serving its connection itself moves to a resident node that starts after it (#24268). `node --stdio` tries
// the resident node's socket once, when it starts (Relay), and serves the connection itself when nothing listens. The
// resident node can come later: a Mac's starts only once someone signs in to its desktop, so after a restart the
// hub's ssh nodes serve themselves until then, and a deploy can restart it while the hub reconnects. Such a
// connection has none of a resident node's capabilities (node_resume_v1, secret_env, browser_secret_fill_v1) for as
// long as it lasts, so a node serving itself keeps looking: once a resident node listens and ending the connection
// would cut nothing, it ends it as a planned restart, and the manager's next connection is relayed to the resident.

// residentLookEvery is how often a node serving its connection itself looks for a resident node, and, once one
// listens, whether ending the connection would cut work. A variable so tests shorten it.
var residentLookEvery = 5 * time.Second

// residentBarrierWait bounds the manager's answer to the restart barrier before the connection ends anyway.
const residentBarrierWait = 30 * time.Second

// errMovedToResident is a stdio connection's end when it was handed to a resident node (serveStdio returns nil).
var errMovedToResident = errors.New("a resident node listens now: the connection moves to it")

// connectionWouldCut says whether ending a self-served stdio connection would cut work (a busy headless assistant or
// an Agent still starting). A variable so tests decide.
var connectionWouldCut = func(ctx context.Context, n *Node) bool {
	if AssistantsBusy() {
		return true
	}
	isStarting := func(s proto.Session) bool { return s.Starting }
	return slices.ContainsFunc(n.sessionList(ctx, true), isStarting) ||
		slices.ContainsFunc(n.starts.listed(nil), isStarting)
}

// residentListening says whether a resident node accepts on path. The dial is closed before anything is written: a
// resident node drops a transport that ends before its first line without replacing the connection it serves
// (Attach, TestAttachIgnoresATransportThatSaidNothing), as OpenResidentTransport's own check is dropped. A socket
// file that refuses (its node stopped, or not started since the computer did) or none at all is no.
func residentListening(path string) bool {
	c, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// residentPending says whether this node serves its connection itself (ResidentSocket set: `node --stdio`, not
// relayed) on a computer a resident node has run on: its socket file is there (the uninstallers remove it). The node
// announces it (nodeproto.ResidentPending), and moves to that node once it listens (moveToResident).
func (n *Node) residentPending() bool {
	if n.ResidentSocket == "" || n.keeper() != nil {
		return false
	}
	_, err := os.Lstat(n.ResidentSocket)
	return err == nil
}

// moveToResident runs beside the connection of a node serving it itself, until ctx ends. Once a resident node listens
// on n.ResidentSocket and ending the connection would cut nothing, it announces a planned restart
// (nodeproto.EventRestarting, then the restart barrier: the manager holds its calls for the next connection instead
// of failing them, and answers once the replies to earlier ones arrived) and has the connection end through end. Work
// that began meanwhile takes the barrier back, and the look goes on.
func (n *Node) moveToResident(ctx context.Context, peer *rpc.Peer, end func()) {
	ready, waited := n.sessionConfigReady, false
	t := time.NewTicker(residentLookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if ready != nil { // the manager configured the connection: it takes a restart as one
			select {
			case <-ready:
			default:
				continue
			}
		}
		if !residentListening(n.ResidentSocket) {
			continue
		}
		if connectionWouldCut(ctx, n) {
			if !waited {
				n.logf("a resident node listens on %s: moving this connection to it once no work would be cut", n.ResidentSocket)
				waited = true
			}
			continue
		}
		if err := peer.NotifyContext(ctx, nodeproto.EventRestarting, map[string]any{}); err != nil {
			return // the connection is ending anyway
		}
		bctx, cancel := context.WithTimeout(ctx, residentBarrierWait)
		err := peer.Call(bctx, "state.load", map[string]bool{"restart_barrier": true}, nil)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil && (connectionWouldCut(ctx, n) || !residentListening(n.ResidentSocket)) {
			_ = peer.Call(ctx, "state.load", map[string]bool{"restart_barrier": false}, nil)
			continue
		}
		n.logf("a resident node listens on %s: this connection moves to it", n.ResidentSocket)
		end()
		return
	}
}
