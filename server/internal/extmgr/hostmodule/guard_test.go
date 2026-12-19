package hostmodule_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	guard "github.com/nwverse/persona/server/internal/extmgr/hostmodule"
)

type auditRecorder struct {
	mu     sync.Mutex
	events []contract.Event
	path   string
	err    error
}

func (r *auditRecorder) RecordHostModuleCall(_ context.Context, event contract.Event) error {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
	if r.path != "" {
		return os.WriteFile(r.path, []byte("admission"), 0o600)
	}
	return r.err
}

func (r *auditRecorder) snapshot() []contract.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contract.Event(nil), r.events...)
}

func enabledGuard(t *testing.T, audit guard.Audit) *guard.Guard {
	t.Helper()
	g := guard.NewGuard(audit)
	g.SetEnabled(true)
	t.Cleanup(func() { g.SetEnabled(false) })
	return g
}

func fixtureContext(generation contract.Generation, invocation contract.InvocationID, permission contract.Permission) contract.Context {
	return contract.Context{
		Extension: "fixture", Invocation: invocation, Method: "storage.get", Generation: generation, Permission: permission,
	}
}

func enableFixture(t *testing.T, g *guard.Guard, permissions ...contract.Permission) contract.Generation {
	t.Helper()
	generation, err := g.Enable("fixture", permissions...)
	if err != nil {
		t.Fatalf("Enable() error = %v", err)
	}
	if !generation.Valid() {
		t.Fatal("Enable() returned the zero generation")
	}
	return generation
}

func TestDefaultOffHasNoExecutionAuditOrPersistentWrite(t *testing.T) {
	dir := t.TempDir()
	audit := &auditRecorder{path: filepath.Join(dir, "audit")}
	g := guard.NewGuard(audit)
	var calls atomic.Int64

	if _, err := g.Enable("fixture", "storage.read"); !errors.Is(err, guard.ErrDisabled) {
		t.Fatalf("Enable() error = %v, want ErrDisabled", err)
	}
	err := g.Invoke(t.Context(), fixtureContext(1, "default-off", "storage.read"), func(context.Context) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, guard.ErrDisabled) {
		t.Fatalf("Invoke() error = %v, want ErrDisabled", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("executor ran %d times while disabled", calls.Load())
	}
	if events := audit.snapshot(); len(events) != 0 {
		t.Fatalf("audit received %d events while disabled", len(events))
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("default-off directory = (%v, %v), want no writes", entries, err)
	}
}

func TestDisableEnableABARejectsStaleGeneration(t *testing.T) {
	audit := &auditRecorder{}
	g := enabledGuard(t, audit)
	oldGeneration := enableFixture(t, g, "storage.read")
	oldCall := fixtureContext(oldGeneration, "before-disable", "storage.read")

	g.Disable("fixture")
	newGeneration := enableFixture(t, g, "storage.read")
	if oldGeneration == newGeneration {
		t.Fatal("disable then enable reused a generation")
	}
	var calls atomic.Int64
	err := g.Invoke(t.Context(), oldCall, func(context.Context) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, guard.ErrStaleGeneration) || calls.Load() != 0 {
		t.Fatalf("stale Invoke() = (%v, %d calls), want ErrStaleGeneration and no execution", err, calls.Load())
	}
	newCall := oldCall
	newCall.Generation = newGeneration
	newCall.Invocation = "after-enable"
	if err := g.Invoke(t.Context(), newCall, func(context.Context) error {
		calls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("current Invoke() error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("executor ran %d times, want only the current generation", calls.Load())
	}
	events := audit.snapshot()
	if len(events) != 2 || events[0].Decision != contract.DecisionStaleGeneration || events[1].Decision != contract.DecisionAllowed {
		t.Fatalf("audit decisions = %+v, want stale then allowed", events)
	}
}

func TestRevokeCancelsInflightAndRejectsImmediately(t *testing.T) {
	g := enabledGuard(t, nil)
	generation := enableFixture(t, g, "storage.read", "storage.write")
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- g.Invoke(context.Background(), fixtureContext(generation, "inflight-revoke", "storage.read"), func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	waitSignal(t, started, "invocation start")
	g.Revoke("fixture", "storage.read")
	if err := waitResult(t, done, "revoked invocation"); !errors.Is(err, guard.ErrRevoked) {
		t.Fatalf("in-flight Invoke() error = %v, want ErrRevoked", err)
	}
	var calls atomic.Int64
	err := g.Invoke(t.Context(), fixtureContext(generation, "after-revoke", "storage.read"), func(context.Context) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, guard.ErrPermissionDenied) || calls.Load() != 0 {
		t.Fatalf("revoked Invoke() = (%v, %d calls), want immediate denial", err, calls.Load())
	}
	if err := g.Invoke(t.Context(), fixtureContext(generation, "remaining-grant", "storage.write"), func(context.Context) error {
		calls.Add(1)
		return nil
	}); err != nil || calls.Load() != 1 {
		t.Fatalf("remaining grant Invoke() = (%v, %d calls), want one execution", err, calls.Load())
	}
}

func TestDisableCancelsInflight(t *testing.T) {
	g := enabledGuard(t, nil)
	generation := enableFixture(t, g, "storage.read")
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- g.Invoke(context.Background(), fixtureContext(generation, "inflight-disable", "storage.read"), func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	waitSignal(t, started, "invocation start")
	g.Disable("fixture")
	if err := waitResult(t, done, "disabled invocation"); !errors.Is(err, guard.ErrRevoked) {
		t.Fatalf("in-flight Invoke() error = %v, want ErrRevoked", err)
	}
	if err := g.Invoke(t.Context(), fixtureContext(generation, "after-disable", "storage.read"), func(context.Context) error {
		return nil
	}); !errors.Is(err, guard.ErrDisabled) {
		t.Fatalf("disabled Invoke() error = %v, want ErrDisabled", err)
	}
}

func TestAuditFailureFailsClosed(t *testing.T) {
	audit := &auditRecorder{err: errors.New("audit unavailable")}
	g := enabledGuard(t, audit)
	generation := enableFixture(t, g, "storage.read")
	var calls atomic.Int64
	err := g.Invoke(t.Context(), fixtureContext(generation, "audit-failure", "storage.read"), func(context.Context) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, guard.ErrAudit) || calls.Load() != 0 {
		t.Fatalf("Invoke() = (%v, %d calls), want audit failure and no execution", err, calls.Load())
	}
}

func TestEnableValidatesGrantBoundsBeforeChangingState(t *testing.T) {
	g := enabledGuard(t, nil)
	tooMany := make([]contract.Permission, contract.PermissionsMost+1)
	for i := range tooMany {
		tooMany[i] = contract.Permission("permission." + strconv.Itoa(i))
	}
	if _, err := g.Enable("fixture", tooMany...); !errors.Is(err, guard.ErrInvalidPermissions) {
		t.Fatalf("Enable() error = %v, want ErrInvalidPermissions", err)
	}
	if _, err := g.Enable("fixture", "invalid permission"); !errors.Is(err, guard.ErrInvalidPermissions) {
		t.Fatalf("Enable() error = %v, want invalid permission error", err)
	}
	if err := g.Invoke(t.Context(), fixtureContext(1, "no-activation", "storage.read"), func(context.Context) error {
		return nil
	}); !errors.Is(err, guard.ErrDisabled) {
		t.Fatalf("Invoke() error = %v, want no activation after rejected grants", err)
	}
}

func TestConcurrentInvokeDisableEnableAndRevoke(t *testing.T) {
	g := enabledGuard(t, nil)
	generation := enableFixture(t, g, "storage.read", "storage.write")
	start := make(chan struct{})
	errs := make(chan error, 64)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(generation contract.Generation) {
			defer wg.Done()
			<-start
			errs <- g.Invoke(context.Background(), fixtureContext(generation, "concurrent", "storage.read"), func(ctx context.Context) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
					return nil
				}
			})
		}(generation)
	}
	close(start)
	for i := 0; i < 32; i++ {
		g.Revoke("fixture", "storage.read")
		g.Disable("fixture")
		generation = enableFixture(t, g, "storage.read", "storage.write")
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil || errors.Is(err, guard.ErrRevoked) || errors.Is(err, guard.ErrDisabled) ||
			errors.Is(err, guard.ErrStaleGeneration) || errors.Is(err, guard.ErrPermissionDenied) || errors.Is(err, context.Canceled) {
			continue
		}
		t.Errorf("concurrent Invoke() returned unexpected error: %v", err)
	}
	if err := g.Invoke(t.Context(), fixtureContext(generation, "final-current", "storage.read"), func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("final current Invoke() error = %v", err)
	}
}

func TestZeroGuardIsDisabled(t *testing.T) {
	var g guard.Guard
	if err := g.Invoke(t.Context(), fixtureContext(1, "zero-guard", "storage.read"), func(context.Context) error {
		t.Fatal("zero Guard executed a call")
		return nil
	}); !errors.Is(err, guard.ErrDisabled) {
		t.Fatalf("zero Guard Invoke() error = %v, want ErrDisabled", err)
	}
}

func waitSignal(t *testing.T, signal <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
	}
}

func waitResult(t *testing.T, result <-chan error, name string) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
		return nil
	}
}
