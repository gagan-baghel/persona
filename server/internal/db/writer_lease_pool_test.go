package db

import (
	"context"
	"testing"
	"time"
)

func TestControlContextRoutesToControlPool(t *testing.T) {
	fg := &rolePool{role: PoolForeground}
	bg := &rolePool{role: PoolBackground}
	ctl := &rolePool{role: PoolControl}

	g := &guardedPool{
		primary: fg,
		roles: map[PoolRole]*rolePool{
			PoolBackground: bg,
			PoolControl:    ctl,
		},
	}

	if got := g.pick(t.Context()); got != fg {
		t.Fatalf("default context picked %v, want fg", got.role)
	}
	if got := g.pick(Background(t.Context())); got != bg {
		t.Fatalf("Background context picked %v, want bg", got.role)
	}
	if got := g.pick(Control(t.Context())); got != ctl {
		t.Fatalf("Control context picked %v, want ctl", got.role)
	}
	// Writer lease reclaim callers often carry a background runCtx; Control(ctx) must override it.
	if got := g.pick(Control(Background(t.Context()))); got != ctl {
		t.Fatalf("Control(Background(ctx)) picked %v, want ctl", got.role)
	}

	// Single-pool databases without a control role fall back to primary.
	single := &guardedPool{primary: fg}
	if got := single.pick(Control(Background(t.Context()))); got != fg {
		t.Fatalf("single-pool Control context picked %v, want primary", got.role)
	}
}

func TestManagerWriterLeaseUsesControlPoolUnderSaturation(t *testing.T) {
	d, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolBackground, 1),
		WithRolePool(PoolControl, 1),
	)
	ctx := t.Context()

	lease, err := d.TakeoverManagerWriterLease(ctx, "mgr-ctl-pool", 5*time.Second)
	if err != nil || lease == nil {
		t.Fatalf("takeover lease: %+v %v", lease, err)
	}
	d.SetWriterLease(lease)

	// Saturate both foreground and background pools with open transactions.
	fgTx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin fg tx: %v", err)
	}
	defer func() { _ = fgTx.Rollback(context.Background()) }()

	bgTx, err := d.pool.Begin(Background(ctx))
	if err != nil {
		t.Fatalf("begin bg tx: %v", err)
	}
	defer func() { _ = bgTx.Rollback(context.Background()) }()

	// Renew, reclaim (even from a Background context), and release must run on PoolControl
	// without blocking on either saturated pool.
	opCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := d.RenewManagerWriterLease(opCtx, lease, 5*time.Second); err != nil {
		t.Fatalf("renew under fg+bg saturation: %v", err)
	}
	if err := d.ReclaimManagerWriterLease(Background(opCtx), lease, 5*time.Second); err != nil {
		t.Fatalf("reclaim from background ctx under fg+bg saturation: %v", err)
	}
	if err := d.ReleaseManagerWriterLease(Background(opCtx), lease); err != nil {
		t.Fatalf("release from background ctx under fg+bg saturation: %v", err)
	}
}
