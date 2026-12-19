package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const featureTerminalReplay = "terminal_replay"

func terminalLocalOutputEnabled() bool {
	value := strings.TrimSpace(os.Getenv("PERSONA_TERMINAL_LOCAL_OUTPUT"))
	return value != "0" && !strings.EqualFold(value, "false")
}

// terminalOutputTarget identifies both hops. The Manager fences the second hop
// again at dispatch, and the Node checks the watch ID it installed.
type terminalOutputTarget struct {
	machine     *Machine
	manager     *busConn
	connectedAt time.Time
}

func (h *Hub) terminalOutputTarget(m *Machine) terminalOutputTarget {
	if m == nil {
		return terminalOutputTarget{}
	}
	m.mu.Lock()
	connected, at, owner := m.managed && m.connected, m.connectedAt, m.owner
	m.mu.Unlock()
	if !connected || at.IsZero() {
		return terminalOutputTarget{}
	}
	if owner == "" {
		owner = h.devicesOwner()
	}
	manager := h.busWithCapability(owner, devicewire.CapabilityTerminalOutput)
	if manager == nil || h.machineOwner(m.cfg.ID) != owner || !h.devicesUpFor(owner) {
		return terminalOutputTarget{}
	}
	return terminalOutputTarget{m, manager, at}
}

type terminalOutputWatch struct {
	id     devicewire.TerminalOutputWatchID
	target terminalOutputTarget
}

type terminalOutputSubscriber struct {
	client *client
	asked  string
}

type terminalOutputLease struct {
	relay  *termRelay
	watch  terminalOutputWatch
	sub    terminalOutputSubscriber
	local  string
	grant  devicewire.TerminalOutputGrant
	cancel context.CancelFunc
	done   chan struct{}
}

// stopTerminalOutput runs under terms.mu. The worker revokes over the exact
// Manager connection on which the proof was sent.
func (r *termRelay) stopTerminalOutput(sub terminalOutputSubscriber) {
	if lease := r.outputs[sub]; lease != nil {
		delete(r.outputs, sub)
		lease.cancel()
	}
}

func (r *termRelay) stopTerminalOutputs() {
	r.outputWatch = terminalOutputWatch{}
	for sub := range r.outputs {
		r.stopTerminalOutput(sub)
	}
}

func (h *Hub) stopClientTerminalOutputs(c *client) {
	h.terms.mu.Lock()
	defer h.terms.mu.Unlock()
	for _, r := range h.terms.relays {
		for asked := range r.subs[c] {
			r.stopTerminalOutput(terminalOutputSubscriber{c, asked})
		}
	}
}

func (h *Hub) stopAllTerminalOutputs(ctx context.Context) {
	h.terms.mu.Lock()
	var stopped []<-chan struct{}
	for _, r := range h.terms.relays {
		for _, lease := range r.outputs {
			stopped = append(stopped, lease.done)
		}
		r.stopTerminalOutputs()
	}
	h.terms.mu.Unlock()
	for _, done := range stopped {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

// Status values for terminalOutputReply.Status on the wire.
const (
	terminalOutputUnavailable = "unavailable"
	terminalOutputAdmitted    = "admitted"
)

type terminalOutputReply struct {
	Type               string `json:"type"`
	MachineID          string `json:"machine_id"`
	SessionID          string `json:"session_id"`
	Nonce              string `json:"nonce"`
	Status             string `json:"status"`
	CanonicalMachineID string `json:"canonical_machine_id,omitempty"`
	Commitment         string `json:"commitment,omitempty"`
	LeaseMS            int64  `json:"lease_ms,omitempty"`
	RenewalMS          int64  `json:"renewal_ms,omitempty"`
}

func (h *Hub) terminalSocketActive(c *client) bool {
	select {
	case <-c.done:
		return false
	default:
		return !c.stopping.Load() && !c.dropped.Load() && !h.isDeviceRevoked(c.device) &&
			(c.expiresAt.IsZero() || time.Now().Before(c.expiresAt))
	}
}

func (h *Hub) terminalOutputAuth(ctx context.Context, c *client, asked, session, local, nonce string) {
	if !devicewire.ValidTerminalOutputSecret(nonce) {
		return
	}
	reply := terminalOutputReply{Type: "terminal_output_auth", MachineID: asked, SessionID: session, Nonce: nonce, Status: terminalOutputUnavailable}
	if !terminalLocalOutputEnabled() || c.role != roleFull || !h.terminalSocketActive(c) {
		c.sendTerm(reply)
		return
	}
	m := h.localMachine(asked)
	if m == nil || h.localMachine(local) != m {
		c.sendTerm(reply)
		return
	}

	t := &h.terms
	t.mu.Lock()
	r := t.relays[[2]string{m.cfg.ID, session}]
	sub := terminalOutputSubscriber{c, asked}
	if r == nil || r.outputWatch.id == "" || r.outputs[sub] != nil || r.outputWatch.target != h.terminalOutputTarget(m) {
		t.mu.Unlock()
		c.sendTerm(reply)
		return
	}
	if _, subscribed := r.subs[c][asked]; !subscribed {
		t.mu.Unlock()
		c.sendTerm(reply)
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	lease := &terminalOutputLease{relay: r, watch: r.outputWatch, sub: sub, local: local, cancel: cancel, done: make(chan struct{}),
		grant: devicewire.TerminalOutputGrant{MachineID: wireids.MachineID(m.cfg.ID), SessionID: wireids.SessionID(session), WatchID: r.outputWatch.id,
			Nonce: nonce, Proof: newTerminalOutputSecret()}}
	putEntry(&r.outputs, sub, lease)
	t.mu.Unlock()
	go h.serveTerminalOutputLease(ctx, lease, reply)
}

func newTerminalOutputSecret() string {
	var secret [32]byte
	rand.Read(secret[:])
	return base64.RawURLEncoding.EncodeToString(secret[:])
}

func terminalOutputCommitment(proof string) string {
	// The proof is generated locally from exactly 32 random bytes.
	secret, _ := base64.RawURLEncoding.DecodeString(proof)
	digest := sha256.Sum256(secret)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// terminalOutputCurrent runs under terms.mu, including immediately before
// queueing the commitment. A grant reply cannot authorize a replacement watch.
func (h *Hub) terminalOutputCurrent(ctx context.Context, l *terminalOutputLease) bool {
	key := [2]string{l.grant.MachineID.String(), l.grant.SessionID.String()}
	c := l.sub.client
	if ctx.Err() != nil || !terminalLocalOutputEnabled() || c.role != roleFull || !h.terminalSocketActive(c) ||
		h.terms.relays[key] != l.relay || l.relay.outputWatch != l.watch || l.relay.outputs[l.sub] != l {
		return false
	}
	_, subscribed := l.relay.subs[c][l.sub.asked]
	m := h.localMachine(l.sub.asked)
	return subscribed && m == l.watch.target.machine && h.localMachine(l.local) == m &&
		h.terminalOutputTarget(m) == l.watch.target
}

func (l *terminalOutputLease) call(ctx context.Context, grant *devicewire.TerminalOutputGrant, update *devicewire.TerminalOutputLeaseUpdate) (devicewire.TerminalOutputGranted, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return buswire.Call(ctx, l.watch.target.manager, devicewire.TerminalOutputMethod,
		devicewire.TerminalOutputCall{ConnectedAt: l.watch.target.connectedAt, Grant: grant, Lease: update})
}

func (h *Hub) serveTerminalOutputLease(ctx context.Context, l *terminalOutputLease, reply terminalOutputReply) {
	defer close(l.done)
	defer l.cancel()
	t := &h.terms
	defer func() {
		t.mu.Lock()
		if l.relay.outputs[l.sub] == l {
			delete(l.relay.outputs, l.sub)
		}
		t.mu.Unlock()
	}()

	current := func() bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return h.terminalOutputCurrent(ctx, l)
	}
	c := l.sub.client
	if !current() {
		c.sendTerm(reply)
		return
	}
	update := devicewire.TerminalOutputLeaseUpdate{MachineID: l.grant.MachineID, SessionID: l.grant.SessionID,
		WatchID: l.grant.WatchID, Nonce: l.grant.Nonce, Proof: l.grant.Proof}
	granted, err := l.call(ctx, &l.grant, nil)
	if err != nil || granted.Admitted {
		// An interrupted request may have reached the Node. Revoke its proof too.
		defer func() {
			update.Revoke = true
			_, _ = l.call(context.Background(), nil, &update)
		}()
	}
	if err != nil || !granted.Admitted {
		c.sendTerm(reply)
		return
	}
	t.mu.Lock()
	if !h.terminalOutputCurrent(ctx, l) {
		t.mu.Unlock()
		c.sendTerm(reply)
		return
	}
	reply.Status, reply.CanonicalMachineID = terminalOutputAdmitted, l.grant.MachineID.String()
	reply.Commitment = terminalOutputCommitment(l.grant.Proof)
	reply.LeaseMS, reply.RenewalMS = devicewire.TerminalOutputLease.Milliseconds(), devicewire.TerminalOutputRenewal.Milliseconds()
	data, _ := json.Marshal(reply)
	queued := c.queue(data)
	t.mu.Unlock()
	if !queued {
		return
	}

	tick := time.NewTicker(devicewire.TerminalOutputRenewal)
	defer tick.Stop()
	var expires <-chan time.Time
	if !c.expiresAt.IsZero() {
		deadline := time.NewTimer(time.Until(c.expiresAt))
		defer deadline.Stop()
		expires = deadline.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case <-l.watch.target.manager.peer.Done():
			return
		case <-expires:
			return
		case <-tick.C:
			if !current() {
				return
			}
			renewed, err := l.call(ctx, nil, &update)
			if err != nil || !renewed.Admitted {
				return
			}
		}
	}
}
