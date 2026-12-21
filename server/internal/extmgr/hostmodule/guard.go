package hostmodule

import (
	"context"
	"errors"
	"fmt"
	"sync"

	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
)

var (
	// ErrDisabled means the guard or requested extension is not enabled.
	ErrDisabled = errors.New("host module guard is disabled")
	// ErrInvalidContext means an invocation failed its bounded contract checks.
	ErrInvalidContext = errors.New("invalid host module invocation context")
	// ErrInvalidCall means an invocation has no context or executor.
	ErrInvalidCall = errors.New("invalid host module call")
	// ErrInvalidPermissions means a grant set is malformed or unbounded.
	ErrInvalidPermissions = errors.New("invalid host module permissions")
	// ErrStaleGeneration means a disable/enable cycle or restart retired the invocation.
	ErrStaleGeneration = errors.New("stale host module generation")
	// ErrPermissionDenied means the active generation lacks the required grant.
	ErrPermissionDenied = errors.New("host module permission denied")
	// ErrRevoked means an admitted call lost its active grant while running.
	ErrRevoked = errors.New("host module permission revoked")
	// ErrAudit means the configured audit sink refused an admission record.
	ErrAudit = errors.New("host module audit failed")
	// ErrGenerationExhausted means no further nonzero generation can be issued.
	ErrGenerationExhausted = errors.New("host module generation exhausted")
)

// Audit receives admission decisions without parameters, results or
// credentials. An error fails closed: the host operation does not execute.
type Audit interface {
	RecordHostModuleCall(context.Context, contract.Event) error
}

// Guard is an in-memory host execution fence. Its zero value and NewGuard are
// disabled. It starts no goroutines, opens no files and writes no state. A
// Guard must not be copied after first use.
type Guard struct {
	mu         sync.Mutex
	audit      Audit
	enabled    bool
	generation contract.Generation
	active     map[contract.ModuleExtensionID]*activation
}

type activation struct {
	generation  contract.Generation
	permissions map[contract.Permission]struct{}
	lifetime    context.Context
	cancel      context.CancelFunc
}

// NewGuard returns a disabled guard with an optional audit sink.
func NewGuard(audit Audit) *Guard { return &Guard{audit: audit} }

// SetEnabled turns the guard itself on or off. Turning it off withdraws every
// activation and cancels their admitted calls. Turning it on restores none.
func (g *Guard) SetEnabled(enabled bool) {
	g.mu.Lock()
	if enabled {
		g.enabled = true
		g.mu.Unlock()
		return
	}
	g.enabled = false
	cancels := g.takeActivationsLocked()
	g.mu.Unlock()
	cancelAll(cancels)
}

// Enable starts a new generation for extension with exactly permissions.
// Replacing an existing generation cancels its calls, preventing ABA reuse.
func (g *Guard) Enable(extension contract.ModuleExtensionID, permissions ...contract.Permission) (contract.Generation, error) {
	if !extension.Valid() {
		return 0, ErrInvalidContext
	}
	grants, err := permissionSet(permissions)
	if err != nil {
		return 0, err
	}
	g.mu.Lock()
	if !g.enabled {
		g.mu.Unlock()
		return 0, ErrDisabled
	}
	next := g.generation + 1
	if next == 0 {
		g.mu.Unlock()
		return 0, ErrGenerationExhausted
	}
	lifetime, cancel := context.WithCancel(context.Background())
	previous := g.active[extension]
	if g.active == nil {
		g.active = make(map[contract.ModuleExtensionID]*activation)
	}
	g.active[extension] = &activation{generation: next, permissions: grants, lifetime: lifetime, cancel: cancel}
	g.generation = next
	g.mu.Unlock()
	if previous != nil {
		previous.cancel()
	}
	return next, nil
}

// Disable withdraws extension's active generation and cancels its calls. Its
// in-memory grant set is discarded; a later Enable always gets a new generation.
func (g *Guard) Disable(extension contract.ModuleExtensionID) {
	g.mu.Lock()
	previous := g.active[extension]
	delete(g.active, extension)
	g.mu.Unlock()
	if previous != nil {
		previous.cancel()
	}
}

// Revoke removes one permission immediately. All calls admitted under the old
// grant snapshot are canceled; other current grants remain usable by new calls.
func (g *Guard) Revoke(extension contract.ModuleExtensionID, permission contract.Permission) {
	g.mu.Lock()
	previous := g.active[extension]
	if previous == nil {
		g.mu.Unlock()
		return
	}
	if _, ok := previous.permissions[permission]; !ok {
		g.mu.Unlock()
		return
	}
	grants := make(map[contract.Permission]struct{}, len(previous.permissions)-1)
	for granted := range previous.permissions {
		if granted != permission {
			grants[granted] = struct{}{}
		}
	}
	lifetime, cancel := context.WithCancel(context.Background())
	g.active[extension] = &activation{
		generation: previous.generation, permissions: grants, lifetime: lifetime, cancel: cancel,
	}
	g.mu.Unlock()
	previous.cancel()
}

// Invoke admits and runs fn. The callback must honor its context: cancellation
// is how Disable and Revoke stop in-flight work. Invoke also refuses to report
// success when the grant disappeared before fn returned.
func (g *Guard) Invoke(ctx context.Context, invocation contract.Context, fn func(context.Context) error) error {
	if ctx == nil || fn == nil {
		return ErrInvalidCall
	}
	g.mu.Lock()
	if !g.enabled {
		g.mu.Unlock()
		return ErrDisabled
	}
	if err := invocation.Validate(); err != nil {
		g.mu.Unlock()
		return fmt.Errorf("%w: %v", ErrInvalidContext, err)
	}
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return err
	}
	decision, active := g.admitLocked(invocation)
	if decision != contract.DecisionAllowed {
		g.mu.Unlock()
		err := decisionError(decision)
		if auditErr := g.record(ctx, contract.Event{Context: invocation, Decision: decision}); auditErr != nil {
			return errors.Join(err, auditErr)
		}
		return err
	}
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(active.lifetime, cancel)
	g.mu.Unlock()
	defer stop()
	defer cancel()

	if err := g.record(ctx, contract.Event{Context: invocation, Decision: decision}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := call.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrRevoked, err)
	}
	err := fn(call)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if call.Err() != nil {
		return fmt.Errorf("%w: %w", ErrRevoked, call.Err())
	}
	if err != nil {
		return err
	}
	g.mu.Lock()
	decision, _ = g.admitLocked(invocation)
	g.mu.Unlock()
	return decisionError(decision)
}

func (g *Guard) admitLocked(invocation contract.Context) (contract.Decision, *activation) {
	active := g.active[invocation.Extension]
	switch {
	case active == nil:
		return contract.DecisionDisabled, nil
	case active.generation != invocation.Generation:
		return contract.DecisionStaleGeneration, nil
	}
	if _, ok := active.permissions[invocation.Permission]; !ok {
		return contract.DecisionPermissionDenied, nil
	}
	return contract.DecisionAllowed, active
}

func (g *Guard) record(ctx context.Context, event contract.Event) error {
	if g.audit == nil {
		return nil
	}
	if err := g.audit.RecordHostModuleCall(ctx, event); err != nil {
		return fmt.Errorf("%w: %v", ErrAudit, err)
	}
	return nil
}

func (g *Guard) takeActivationsLocked() []context.CancelFunc {
	cancels := make([]context.CancelFunc, 0, len(g.active))
	for _, active := range g.active {
		cancels = append(cancels, active.cancel)
	}
	g.active = nil
	return cancels
}

func permissionSet(permissions []contract.Permission) (map[contract.Permission]struct{}, error) {
	if len(permissions) > contract.PermissionsMost {
		return nil, ErrInvalidPermissions
	}
	grants := make(map[contract.Permission]struct{}, len(permissions))
	for _, permission := range permissions {
		if !permission.Valid() {
			return nil, ErrInvalidPermissions
		}
		grants[permission] = struct{}{}
	}
	return grants, nil
}

func decisionError(decision contract.Decision) error {
	switch decision {
	case contract.DecisionAllowed:
		return nil
	case contract.DecisionDisabled:
		return ErrDisabled
	case contract.DecisionStaleGeneration:
		return ErrStaleGeneration
	case contract.DecisionPermissionDenied:
		return ErrPermissionDenied
	default:
		return ErrInvalidContext
	}
}

func cancelAll(cancels []context.CancelFunc) {
	for _, cancel := range cancels {
		cancel()
	}
}
