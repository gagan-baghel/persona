package turnresume

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

type fakePeer struct {
	allowed bool
	calls   int
	err     error
}

func (p *fakePeer) Call(_ context.Context, _ string, _ any, out any) error {
	p.calls++
	if p.err != nil {
		return p.err
	}
	if o, ok := out.(*struct {
		Allowed bool `json:"allowed"`
	}); ok {
		o.Allowed = p.allowed
	}
	return nil
}

type gateDeps struct {
	cause   proto.StopCause
	peer    *fakePeer
	refused bool
}

func (d *gateDeps) StopCause(string) proto.StopCause { return d.cause }
func (d *gateDeps) PeerCall() PeerCall               { return d.peer }
func (d *gateDeps) Refusal(string, string) error {
	d.refused = true
	return errors.New("refused")
}

func TestBeforeWriteChecksManagerOnce(t *testing.T) {
	req := &Request{ownerID: "o", claimToken: "tok"}
	d := &gateDeps{peer: &fakePeer{allowed: true}}
	gate := BeforeWrite(context.Background(), d, "s", req)
	if err := gate(); err != nil {
		t.Fatalf("allowed fence: %v", err)
	}
	if err := gate(); err == nil {
		t.Fatal("second write must be refused")
	}
	if d.peer.calls != 1 {
		t.Fatalf("manager check calls=%d, want exactly 1", d.peer.calls)
	}
}

func TestBeforeWriteRejectsStopAndDenied(t *testing.T) {
	req := &Request{ownerID: "o", claimToken: "tok"}
	d := &gateDeps{cause: proto.StopUser, peer: &fakePeer{allowed: true}}
	if err := BeforeWrite(context.Background(), d, "s", req)(); err == nil || !d.refused {
		t.Fatal("user stop must refuse")
	}
	d = &gateDeps{peer: &fakePeer{allowed: false}}
	if err := BeforeWrite(context.Background(), d, "s", req)(); err == nil {
		t.Fatal("manager denial must refuse")
	}
	d = &gateDeps{peer: &fakePeer{err: errors.New("unavailable")}}
	if err := BeforeWrite(context.Background(), d, "s", req)(); err == nil {
		t.Fatal("manager error must fail closed")
	}
}
