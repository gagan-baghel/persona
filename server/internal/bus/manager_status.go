package bus

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ManagerStatusReporter sends a manager's live roster state over a client connection.
type ManagerStatusReporter struct {
	client *Client
	read   func() (capabilities, moduleFeatures []string)

	mu                  sync.Mutex // orders snapshots and writes from the live and binary-restart publishers
	live                bool       // the hub supports live capability and module lists
	helloPendingRestart bool       // the restart flag sent in the handshake
	pendingRestart      bool       // waiting to restart onto a replaced binary
	pendingSince        time.Time  // when pendingRestart last became true, for the switch object
	sentPeer            *rpc.Peer
	sentStatus          assistantwire.ManagerStatus
}

// NewManagerStatusReporter uses read to sample the manager's current effective capabilities and module flags.
func NewManagerStatusReporter(client *Client, read func() ([]string, []string)) *ManagerStatusReporter {
	return &ManagerStatusReporter{client: client, read: read}
}

// Hello takes the full state for the manager.hello request, including on reconnect.
func (r *ManagerStatusReporter) Hello() assistantwire.ManagerStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.helloPendingRestart = r.pendingRestart
	return r.snapshot()
}

// AfterHello records the hub's support. Once the peer is writable, reconcile changes made during the handshake.
func (r *ManagerStatusReporter) AfterHello(ctx context.Context, live bool) {
	r.mu.Lock()
	r.live = live
	r.mu.Unlock()
	if ctx != nil {
		go func() {
			if r.client.Wait(ctx) == nil {
				r.mu.Lock()
				defer r.mu.Unlock()
				// A restart still pending at hello is sent again too: the switch object is not in the handshake.
				r.send(r.pendingRestart != r.helloPendingRestart || r.pendingRestart)
			}
		}()
	}
}

// SetPendingRestart reports whether this manager is waiting for idle to restart onto a replaced binary.
func (r *ManagerStatusReporter) SetPendingRestart(pending bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingRestart == pending {
		return
	}
	if pending {
		r.pendingSince = time.Now()
	}
	r.pendingRestart = pending
	r.send(true)
}

// Publish reports the lists after the manager publishes the running state they describe.
func (r *ManagerStatusReporter) Publish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.send(false)
}

func (r *ManagerStatusReporter) snapshot() assistantwire.ManagerStatus {
	capabilities, modules := r.read()
	return assistantwire.ManagerStatus{
		PendingRestart: r.pendingRestart,
		Capabilities:   append([]string{}, capabilities...),
		ModuleFeatures: append([]string{}, modules...),
		Switch:         r.switchStatus(),
	}
}

// switchStatus is the manager's switch object as it is now: pending while a restart waits for idle, not needed otherwise.
// Its blockers are not reported yet: the idle report is taken only when the restart is attempted.
func (r *ManagerStatusReporter) switchStatus() *assistantwire.SwitchStatus {
	if !r.pendingRestart {
		return &assistantwire.SwitchStatus{State: assistantwire.SwitchNotNeeded}
	}
	return &assistantwire.SwitchStatus{State: assistantwire.SwitchPending, Since: r.pendingSince}
}

// send uses the peer that finished its hello. The caller holds mu.
func (r *ManagerStatusReporter) send(restartChanged bool) {
	peer := r.client.Peer()
	if peer == nil || !r.live && !restartChanged {
		return
	}
	status := assistantwire.ManagerStatus{PendingRestart: r.pendingRestart, Switch: r.switchStatus()}
	if r.live {
		status = r.snapshot()
		if peer == r.sentPeer && status.PendingRestart == r.sentStatus.PendingRestart &&
			slices.Equal(status.Capabilities, r.sentStatus.Capabilities) &&
			slices.Equal(status.ModuleFeatures, r.sentStatus.ModuleFeatures) {
			return
		}
	}
	if err := peer.Notify(assistantwire.EventManagerStatus, status); err == nil && r.live {
		r.sentPeer, r.sentStatus = peer, status
	}
}
