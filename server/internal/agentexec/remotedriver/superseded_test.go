package remotedriver

import (
	"errors"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// attachDescriptorPeer attaches one real peer to an existing bridge with the
// given runtime and hello descriptor, sharing the bridge across reconnects.
func attachDescriptorPeer(t *testing.T, b *Bridge, peer *rpc.Peer, runtime string, desc *proto.DriverDescriptorWire) *Registration {
	t.Helper()
	reg, err := b.AttachNode(NewNodeHello(peer, runtime, "agent-"+runtime, "Hello "+runtime,
		true, true, true, true, true, desc, 0))
	if err != nil {
		t.Fatalf("AttachNode(%s): %v", runtime, err)
	}
	return reg
}

// TestUpdateDescriptorSupersededConnectionFenced reproduces the ARK P2 chain:
// connection A binds a key, connection B reconnects to the same key and becomes
// the owner, then A's buffered driver.descriptor.changed arrives late. A must
// be rejected without overwriting B's descriptor, and A's later detach must not
// revoke B's slot. B remains able to hot-update and only B's detach removes it.
func TestUpdateDescriptorSupersededConnectionFenced(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)

	peerA := newUpdatePeer(t)
	peerB := newUpdatePeer(t)

	regA := attachDescriptorPeer(t, b, peerA, "traex", validUpdateWire(1, "A v1"))
	key := regA.Key()

	regB := attachDescriptorPeer(t, b, peerB, "traex", validUpdateWire(2, "B v2"))
	if regB.Key() != key {
		t.Fatalf("reconnect key = %v, want %v", regB.Key(), key)
	}

	// B's hello replaced the slot with its own snapshot.
	if d := storedDescriptor(t, r, key); d.Version != 2 || d.Presentation.DisplayName != "B v2" {
		t.Fatalf("post-reconnect descriptor = v%d %q, want B v2", d.Version, d.Presentation.DisplayName)
	}

	// A's buffered late event must be fenced: it cannot overwrite B.
	err := b.UpdateDescriptor(peerA, descriptorParams(t, validUpdateWire(3, "A late v3")))
	if !errors.Is(err, ErrPeerSuperseded) {
		t.Fatalf("late update from superseded A err = %v, want ErrPeerSuperseded", err)
	}
	if d := storedDescriptor(t, r, key); d.Version != 2 || d.Presentation.DisplayName != "B v2" {
		t.Fatalf("superseded A overwrote B: v%d %q", d.Version, d.Presentation.DisplayName)
	}

	// A's async cleanup (DetachPeer) runs after the reconnect. It must not
	// revoke the slot B owns.
	b.DetachPeer(peerA)
	if d, ok := r.Descriptors.Lookup(key); !ok || d.Version != 2 {
		t.Fatalf("A detach removed/changed B descriptor: ok=%v d=%+v", ok, d)
	}

	// B is still the owner and can hot-update.
	if err := b.UpdateDescriptor(peerB, descriptorParams(t, validUpdateWire(4, "B v4"))); err != nil {
		t.Fatalf("owner B update after A detach: %v", err)
	}
	if d := storedDescriptor(t, r, key); d.Version != 4 || d.Presentation.DisplayName != "B v4" {
		t.Fatalf("B update not visible: v%d %q", d.Version, d.Presentation.DisplayName)
	}

	// Only B's own detach removes the key.
	b.DetachPeer(peerB)
	requireAbsent(t, &r.Descriptors, key, "descriptor after owner B detach")
}

// A superseded peer's update racing the reconnect handoff and the owner's
// updates must stay race-free and never drop the descriptor.
func TestUpdateDescriptorReconnectHandoffConcurrentRace(t *testing.T) {
	r := &agentexec.Registry{}
	b := NewBridge(r)

	peerA := newUpdatePeer(t)
	peerB := newUpdatePeer(t)
	regA := attachDescriptorPeer(t, b, peerA, "traex", validUpdateWire(1, "A"))
	key := regA.Key()

	var wg sync.WaitGroup
	// A keeps sending updates; most are rejected once B owns the key.
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = b.UpdateDescriptor(peerA, descriptorParams(t, validUpdateWire(100+i, "A race")))
		}(i)
	}
	// B reconnects mid-stream.
	regB := attachDescriptorPeer(t, b, peerB, "traex", validUpdateWire(2, "B"))
	// B and readers hammer the slot.
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = b.UpdateDescriptor(peerB, descriptorParams(t, validUpdateWire(200+i, "B race")))
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = r.Descriptors.Lookup(key)
			}
		}()
	}
	wg.Wait()

	// A's late leave must not remove B's slot.
	b.DetachPeer(peerA)
	if _, ok := r.Descriptors.Lookup(key); !ok {
		t.Fatal("descriptor vanished after A detach during concurrent handoff")
	}
	_ = regB
	b.DetachPeer(peerB)
	requireAbsent(t, &r.Descriptors, key, "descriptor after B detach")
}
