package remotedriver

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// attachSerialPeer attaches one peer with an explicit monotonic connection
// serial so same-key reconnect ordering can be exercised deterministically.
func attachSerialPeer(t *testing.T, b *Bridge, peer *rpc.Peer, runtime string, desc *proto.DriverDescriptorWire, serial int) *Registration {
	t.Helper()
	reg, err := b.AttachNode(NewNodeHello(peer, runtime, "agent-"+runtime, "Hello "+runtime,
		true, true, true, true, true, desc, serial))
	if err != nil {
		t.Fatalf("AttachNode(%s, serial=%d): %v", runtime, serial, err)
	}
	return reg
}

// TestOwnerFenceMissingOwnerGhostUpdate closes the missing-owner hole: after B
// replaces A and B detaches first, revokeDescriptor removes descriptorOwners[key]
// and unregisters B's slot. A is still tracked as active. Its late update must
// still be fenced even though no owner entry remains; accepting it would let
// replaceDescriptor mint a fresh generation that A's later leave cannot revoke
// (the owner check sees the absent entry and skips Unregister), leaking a ghost
// descriptor permanently.
func TestOwnerFenceMissingOwnerGhostUpdate(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)

	peerA := newUpdatePeer(t)
	peerB := newUpdatePeer(t)

	regA := attachSerialPeer(t, b, peerA, "traex", validUpdateWire(1, "A v1"), 1)
	key := regA.Key()
	regB := attachSerialPeer(t, b, peerB, "traex", validUpdateWire(2, "B v2"), 2)
	if regB.Key() != key {
		t.Fatalf("reconnect key = %v, want %v", regB.Key(), key)
	}

	// The newer owner B disconnects first and removes the slot and owner entry.
	b.DetachPeer(peerB)
	if _, ok := r.Descriptors.Lookup(key); ok {
		t.Fatal("B detach should remove the descriptor slot")
	}
	b.mu.Lock()
	_, ownerPresent := b.descriptorOwners[key]
	b.mu.Unlock()
	if ownerPresent {
		t.Fatal("B detach should delete the descriptor owner entry")
	}

	// A's late update with no current owner must be rejected, not mint a ghost.
	err := b.UpdateDescriptor(peerA, descriptorParams(t, validUpdateWire(3, "A ghost v3")))
	if !errors.Is(err, ErrPeerSuperseded) {
		t.Fatalf("A late update after B detached err = %v, want ErrPeerSuperseded", err)
	}
	if _, ok := r.Descriptors.Lookup(key); ok {
		t.Fatal("rejected A update left a ghost descriptor in the table")
	}

	// A's own later cleanup must leave the registry and owner map clean.
	b.DetachPeer(peerA)
	if _, ok := r.Descriptors.Lookup(key); ok {
		t.Fatal("descriptor leaked after A detach")
	}
	if keys := r.Descriptors.Keys(); len(keys) != 0 {
		t.Fatalf("descriptor table not empty after both detaches: %v", keys)
	}
	b.mu.Lock()
	ownerCount := len(b.descriptorOwners)
	b.mu.Unlock()
	if ownerCount != 0 {
		t.Fatalf("descriptorOwners not empty after both detaches: %d entries", ownerCount)
	}
}

// TestOwnerFenceLateLowSerialAttach closes the serial-order hole: a high-serial
// B attaches first and owns the key; the low-serial A's hello reaches Attach
// late (the concurrent same-key hello reorder). A must be rejected before any
// slot registration, so it cannot overwrite B's descriptor or ownership. B
// keeps updating and its detach removes the key cleanly.
func TestOwnerFenceLateLowSerialAttach(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)

	peerB := newUpdatePeer(t)
	peerA := newUpdatePeer(t)

	regB := attachSerialPeer(t, b, peerB, "traex", validUpdateWire(2, "B first v2"), 2)
	key := regB.Key()

	// Low-serial A reaches Attach after the high-serial owner B.
	regA, err := b.AttachNode(NewNodeHello(peerA, "traex", "agent-traex", "Hello traex",
		true, true, true, true, true, validUpdateWire(1, "A late v1"), 1))
	if !errors.Is(err, ErrPeerSuperseded) {
		t.Fatalf("late low-serial Attach err = %v, want ErrPeerSuperseded", err)
	}
	if regA != nil {
		t.Fatalf("rejected Attach returned non-nil registration %v", regA)
	}

	// A's late hello must not have overwritten B's descriptor or owner.
	if d := storedDescriptor(t, r, key); d.Version != 2 || d.Presentation.DisplayName != "B first v2" {
		t.Fatalf("late A Attach overwrote B descriptor: v%d %q", d.Version, d.Presentation.DisplayName)
	}
	b.mu.Lock()
	owner := b.descriptorOwners[key]
	aTracked := b.active[peerA]
	b.mu.Unlock()
	if owner != regB {
		t.Fatalf("descriptor owner = %v, want B registration %v", owner, regB)
	}
	if aTracked != nil {
		t.Fatal("rejected late A was still tracked as active")
	}

	// A's eventual peer-close cleanup is a harmless no-op.
	b.DetachPeer(peerA)

	// B remains the valid owner and can hot-update normally.
	if err := b.UpdateDescriptor(peerB, descriptorParams(t, validUpdateWire(3, "B v3"))); err != nil {
		t.Fatalf("owner B update after late A Attach: %v", err)
	}
	if d := storedDescriptor(t, r, key); d.Version != 3 || d.Presentation.DisplayName != "B v3" {
		t.Fatalf("B update not visible: v%d %q", d.Version, d.Presentation.DisplayName)
	}

	// Only B's detach removes the key; nothing leaks.
	b.DetachPeer(peerB)
	requireAbsent(t, &r.Descriptors, key, "descriptor after owner B detach")
	if keys := r.Descriptors.Keys(); len(keys) != 0 {
		t.Fatalf("descriptor table not empty after B detach: %v", keys)
	}
	b.mu.Lock()
	ownerCount := len(b.descriptorOwners)
	b.mu.Unlock()
	if ownerCount != 0 {
		t.Fatalf("descriptorOwners not empty after B detach: %d entries", ownerCount)
	}
}
