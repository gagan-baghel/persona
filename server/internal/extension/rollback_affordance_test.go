package extension

import (
	"errors"
	"testing"
)

// TestRollbackTargetForAffordance pins the server-computed rollback affordance to the exact
// acceptance of Registry.Rollback. The web admin gates its Roll back button on this detail field
// instead of inferring it from PreviousVersion, which is empty in the anchor-less built-in
// predecessor state even though rollback succeeds (#21926, Observation 4 of #16263).
func TestRollbackTargetForAffordance(t *testing.T) {
	ctx := t.Context()
	b := dormantBuiltin(t, nil)
	store := newMemStore()
	dir := t.TempDir()
	official := officialTestMarket(t)

	withModule := moduleBuild(t, dir, store, b, false)

	// Built-in 9.0.0 handed over to the official package 1.0.0: the row is anchored to the
	// built-in (PreviousVersion/PreviousOrigin) and the built-in is yielded by this build.
	pv, err := official.preview(t, withModule, dormantID, dormantManifest("1.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withModule.UpgradePlan(ctx, dormantID, pv.ID, pv.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	anchored := withModule.Snapshot(dormantID)
	if version, builtin, ok := withModule.RollbackTargetFor(anchored); !ok || !builtin || version != "9.0.0" {
		t.Fatalf("anchored hand-off target = version %q builtin=%v ok=%v, want builtin 9.0.0", version, builtin, ok)
	}

	// A package-to-package upgrade replaces the built-in anchor with the immediate previous
	// package version: rollback restores package 1.0.0, not the built-in.
	pv, err = official.preview(t, withModule, dormantID, dormantManifest("2.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withModule.Upgrade(ctx, dormantID, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	upgraded := withModule.Snapshot(dormantID)
	if version, builtin, ok := withModule.RollbackTargetFor(upgraded); !ok || builtin || version != "1.0.0" {
		t.Fatalf("package upgrade target = version %q builtin=%v ok=%v, want previous package 1.0.0", version, builtin, ok)
	}

	// On a build without the built-in, rolling 2.0.0 back to 1.0.0 drops the anchor: the row
	// is anchor-less (PreviousVersion/PreviousOrigin empty, BuiltinPredecessor still verified)
	// but this registry has no yielded built-in, so Rollback cannot reach the built-in and the
	// affordance must say unavailable (the second Rollback in the cross-build test fails too).
	without := moduleBuild(t, dir, store, nil, false)
	if _, err := without.Rollback(ctx, dormantID, "test"); err != nil {
		t.Fatal(err)
	}
	anchorlessNoBuiltin := without.Snapshot(dormantID)
	if anchorlessNoBuiltin.Record.PreviousVersion != "" || anchorlessNoBuiltin.Record.PreviousOrigin != "" {
		t.Fatalf("expected the anchor dropped, got %+v", anchorlessNoBuiltin.Record)
	}
	if version, builtin, ok := without.RollbackTargetFor(anchorlessNoBuiltin); ok {
		t.Fatalf("anchor-less row on a build without the built-in must not offer rollback, got version %q builtin=%v", version, builtin)
	}

	// Back on a build that ships the built-in, Load yields it again: the anchor-less row now
	// offers rollback to the compiled-in 9.0.0, and the same target is what Rollback restores.
	again := moduleBuild(t, dir, store, b, false)
	anchorless := again.Snapshot(dormantID)
	if version, builtin, ok := again.RollbackTargetFor(anchorless); !ok || !builtin || version != "9.0.0" {
		t.Fatalf("anchor-less with yielded built-in target = version %q builtin=%v ok=%v, want builtin 9.0.0", version, builtin, ok)
	}
	back, err := again.Rollback(ctx, dormantID, "test")
	if err != nil {
		t.Fatalf("the affordance promised a rollback that failed: %v", err)
	}
	if back.Record.Source != SourceBuiltin || back.Record.Version != "9.0.0" {
		t.Fatalf("rollback restored %s %s, want builtin 9.0.0", back.Record.Source, back.Record.Version)
	}

	// After the rollback the snapshot is the built-in itself: no rollback affordance.
	if _, _, ok := again.RollbackTargetFor(again.Snapshot(dormantID)); ok {
		t.Fatal("a built-in source must not offer rollback")
	}

	// A nil snapshot and a fresh installed package with no previous version offer nothing.
	if _, _, ok := again.RollbackTargetFor(nil); ok {
		t.Fatal("nil snapshot must not offer rollback")
	}
	fresh := moduleBuild(t, t.TempDir(), newMemStore(), nil, false)
	pv, err = official.preview(t, fresh, "", dormantManifest("1.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	if version, builtin, ok := fresh.RollbackTargetFor(fresh.Snapshot(dormantID)); ok {
		t.Fatalf("fresh install with no previous version must not offer rollback, got version %q builtin=%v", version, builtin)
	}
}

// TestRollbackTargetForAnchoredCrossBuild is the anchored variant of the cross-build divergence
// found in review of #21937: after the built-in 9.0.0 -> verified official package 1.0.0 hand-off the
// row is anchored to the compiled-in built-in (PreviousVersion="9.0.0",
// PreviousOrigin="builtin:<id>"). A later hub build that does not ship the built-in (core-only or
// volc-excluded) loads the same store and package dir with no yielded snapshot. Registry.Rollback
// still routes the anchored row to rollbackBuiltin, which refuses with ErrIdentity; the affordance
// must report unavailable with the same acceptance instead of naming 9.0.0 as a previous package.
func TestRollbackTargetForAnchoredCrossBuild(t *testing.T) {
	ctx := t.Context()
	b := dormantBuiltin(t, nil)
	store := newMemStore()
	dir := t.TempDir()
	official := officialTestMarket(t)

	withBuiltin := moduleBuild(t, dir, store, b, false)
	pv, err := official.preview(t, withBuiltin, dormantID, dormantManifest("1.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withBuiltin.UpgradePlan(ctx, dormantID, pv.ID, pv.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	anchoredOnYielding := withBuiltin.Snapshot(dormantID)
	if anchoredOnYielding.Record.PreviousVersion != "9.0.0" ||
		anchoredOnYielding.Record.PreviousOrigin != builtinOrigin(dormantID) ||
		!anchoredOnYielding.Record.VerifiedBuiltinPredecessor() {
		t.Fatalf("setup: expected a verified anchored hand-off row, got %+v", anchoredOnYielding.Record)
	}
	if version, builtin, ok := withBuiltin.RollbackTargetFor(anchoredOnYielding); !ok || !builtin || version != "9.0.0" {
		t.Fatalf("anchored row on the yielding build = version %q builtin=%v ok=%v, want builtin 9.0.0", version, builtin, ok)
	}

	// The same store/dir on a build without the compiled-in built-in: the anchored row loads as an
	// ordinary installed row and r.yielded[id] is nil.
	withoutBuiltin := moduleBuild(t, dir, store, nil, false)
	anchored := withoutBuiltin.Snapshot(dormantID)
	if anchored.Record.PreviousVersion != "9.0.0" || anchored.Record.PreviousOrigin != builtinOrigin(dormantID) {
		t.Fatalf("the anchored row must survive the cross-build load, got %+v", anchored.Record)
	}
	if version, builtin, ok := withoutBuiltin.RollbackTargetFor(anchored); ok {
		t.Fatalf("anchored row on a build without the built-in must report unavailable, got version %q builtin=%v", version, builtin)
	}
	if _, err := withoutBuiltin.Rollback(ctx, dormantID, "test"); !errors.Is(err, ErrIdentity) {
		t.Fatalf("Rollback on the anchored row without a yielded built-in = %v, want ErrIdentity", err)
	}
	// The refusal happens before any commit: the anchored package row is still the live snapshot.
	still := withoutBuiltin.Snapshot(dormantID)
	if still.Record.Source != SourceInstalled || still.Record.Version != "1.0.0" ||
		still.Record.PreviousVersion != "9.0.0" || still.Record.PreviousOrigin != builtinOrigin(dormantID) {
		t.Fatalf("the refused rollback mutated the row: %+v", still.Record)
	}
}

// TestRollbackTargetForAnchoredUnverified covers rollbackBuiltin's own verification acceptance
// (builtin_handoff.go): an anchored row whose predecessor no longer verifies against the official
// signing keys while a built-in snapshot is yielded must be reported unavailable, and Rollback must
// refuse with ErrIdentity rather than falling through to the previous-package proxy.
func TestRollbackTargetForAnchoredUnverified(t *testing.T) {
	ctx := t.Context()
	b := dormantBuiltin(t, nil)
	store := newMemStore()
	dir := t.TempDir()
	official := officialTestMarket(t)

	r := moduleBuild(t, dir, store, b, false)
	pv, err := official.preview(t, r, dormantID, dormantManifest("1.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.UpgradePlan(ctx, dormantID, pv.ID, pv.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	anchored := r.Snapshot(dormantID)
	if !anchored.Record.VerifiedBuiltinPredecessor() {
		t.Fatal("setup: the hand-off row should verify with the test official key")
	}
	if _, _, ok := r.RollbackTargetFor(anchored); !ok {
		t.Fatal("the verified anchored row with a yielded built-in should offer rollback")
	}

	// Drop the verified market key on the live row: the built-in anchor and the yielded snapshot
	// remain, but rollbackBuiltin rejects the unverified predecessor.
	r.extensions[dormantID].Record.MarketKey = ""
	bad := r.Snapshot(dormantID)
	if bad.Record.VerifiedBuiltinPredecessor() {
		t.Fatal("setup: clearing MarketKey must make the predecessor unverified")
	}
	if version, builtin, ok := r.RollbackTargetFor(bad); ok {
		t.Fatalf("unverified anchored row must not offer rollback, got version %q builtin=%v", version, builtin)
	}
	if _, err := r.Rollback(ctx, dormantID, "test"); !errors.Is(err, ErrIdentity) {
		t.Fatalf("Rollback of the unverified anchored row = %v, want ErrIdentity", err)
	}
}
