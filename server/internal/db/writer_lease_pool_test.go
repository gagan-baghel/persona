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
	lease := &rolePool{role: PoolLease}

	g := &guardedPool{
		primary: fg,
		roles: map[PoolRole]*rolePool{
			PoolBackground: bg,
			PoolControl:    ctl,
			PoolLease:      lease,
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
	if got := g.pick(WithRole(t.Context(), PoolLease)); got != lease {
		t.Fatalf("lease context picked %v, want lease", got.role)
	}

	// A database without the dedicated lease role falls back to control.
	legacy := &guardedPool{primary: fg, roles: map[PoolRole]*rolePool{PoolControl: ctl}}
	if got := legacy.pick(WithRole(t.Context(), PoolLease)); got != ctl {
		t.Fatalf("lease fallback picked %v, want ctl", got.role)
	}

	// Single-pool databases without a control role fall back to primary.
	single := &guardedPool{primary: fg}
	if got := single.pick(Control(Background(t.Context()))); got != fg {
		t.Fatalf("single-pool Control context picked %v, want primary", got.role)
	}
}

func TestManagerWriterLeaseUsesDedicatedLeasePoolWhenControlIsSaturated(t *testing.T) {
	d, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolBackground, 1),
		WithRolePool(PoolControl, 1),
		WithRolePool(PoolLease, 1),
	)
	ctx := t.Context()
	lease, err := d.TakeoverManagerWriterLease(ctx, "mgr-dedicated-lease", 5*time.Second)
	if err != nil || lease == nil {
		t.Fatalf("takeover lease: %+v %v", lease, err)
	}
	d.SetWriterLease(lease)

	fgTx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fgTx.Rollback(context.Background()) }()
	bgTx, err := d.pool.Begin(Background(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bgTx.Rollback(context.Background()) }()
	ctlTx, err := d.pool.Begin(Control(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctlTx.Rollback(context.Background()) }()

	opCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var timing WriterLeaseTiming
	if err := d.RenewManagerWriterLease(WithWriterLeaseTiming(opCtx, &timing), lease, 5*time.Second); err != nil {
		t.Fatalf("renew with fg+bg+ctl saturated: %v", err)
	}
	if timing.PoolRole != PoolLease {
		t.Fatalf("renew pool=%v, want dedicated lease", timing.PoolRole)
	}
	if err := d.ReleaseManagerWriterLease(opCtx, lease); err != nil {
		t.Fatalf("release: %v", err)
	}
}

func TestManagerBackgroundLeaseUsesControlWhenBackgroundIsSaturated(t *testing.T) {
	d, _ := guardedTestDB(t, ManagerSet,
		WithPoolRole(PoolForeground), WithMaxConns(1),
		WithRolePool(PoolBackground, 1),
		WithRolePool(PoolControl, 1),
	)
	ctx := t.Context()
	fgTx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fgTx.Rollback(context.Background()) }()
	bgTx, err := d.pool.Begin(Background(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bgTx.Rollback(context.Background()) }()

	opCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lease, err := d.AcquireManagerBackgroundLease(opCtx, "background-sweep", "holder", 5*time.Second)
	if err != nil || lease == nil {
		t.Fatalf("acquire background lease with fg+bg saturated: %+v %v", lease, err)
	}
	if err := d.RenewManagerBackgroundLease(Background(opCtx), lease, 5*time.Second); err != nil {
		t.Fatalf("renew background lease: %v", err)
	}
	if err := d.ReleaseManagerBackgroundLease(opCtx, lease); err != nil {
		t.Fatalf("release background lease: %v", err)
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
