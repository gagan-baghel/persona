package agentexec

import (
	"context"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
)

// Headless model.run keys. A model.run answers an API purpose with one
// isolated, zero-tool CLI invocation on the user's own login. Every family is
// driven through its one-shot CLI protocol, so the protocol part of the key is
// the same for claude, codex and agy even though agy also has warm ACP paths
// internally.
const (
	FamilyClaude Family = "claude"
	FamilyCodex  Family = "codex"
	FamilyAgy    Family = "agy"

	// ProtocolHeadlessCLI is the one-shot CLI protocol used by model.run.
	ProtocolHeadlessCLI Protocol = "cli"
)

// ErrModelInvokerNotFound is the sentinel behind a typed miss from
// LookupModelInvoker. Callers can errors.Is it to distinguish an unknown
// family/protocol from a failure inside the adapter.
var ErrModelInvokerNotFound = errors.New("agentexec: no model invoker registered for adapter key")

// ModelInvokerNotFoundError names the exact key that had no ModelInvoker. It is
// returned rather than a silent default driver so an unregistered family fails
// closed.
type ModelInvokerNotFoundError struct {
	Key AdapterKey
}

func (e *ModelInvokerNotFoundError) Error() string {
	return fmt.Sprintf("%s: %q/%q", ErrModelInvokerNotFound, e.Key.Family, e.Key.Protocol)
}

func (e *ModelInvokerNotFoundError) Unwrap() error { return ErrModelInvokerNotFound }

// LookupModelInvoker resolves one typed model invoker. A miss is a
// *ModelInvokerNotFoundError wrapping ErrModelInvokerNotFound.
func LookupModelInvoker(r *Registry, key AdapterKey) (ModelInvoker, error) {
	if r == nil {
		return nil, &ModelInvokerNotFoundError{Key: key}
	}
	invoker, ok := r.ModelInvokers.Lookup(key)
	if !ok {
		return nil, &ModelInvokerNotFoundError{Key: key}
	}
	return invoker, nil
}

// ModelRunHost is the node-side execution surface a ModelInvoker drives. The
// node package implements it with the existing per-family model.run
// implementations; this contract keeps agentexec free of any node import.
// dir is the fresh isolated working directory for claude/codex (empty for agy,
// which manages its own folders), and timeout is the typed deadline error the
// implementation returns when the run context wins.
type ModelRunHost interface {
	RunClaudeModel(ctx context.Context, params proto.ModelRunParams, dir string, timeout error) (proto.ModelRunAnswer, error)
	RunCodexModel(ctx context.Context, params proto.ModelRunParams, dir string, timeout error) (proto.ModelRunAnswer, error)
	RunAgyModel(ctx context.Context, params proto.ModelRunParams, agyBacked bool, timeout error) (proto.ModelRunAnswer, error)
}

// ModelInvokeRequest is the fully typed input for one isolated model.run. It
// carries no map[string]any: the protocol params are the wire type and the
// execution context is explicit. Host is the per-connection node bound by the
// caller, which is what lets one process-level Registry serve every connection
// without storing a node reference.
type ModelInvokeRequest struct {
	Plan      LaunchPlan
	Params    proto.ModelRunParams
	Timeout   error
	AgyBacked bool
	Host      ModelRunHost
}

// ModelInvoker answers one model.run for its AdapterKey. Implementations are
// stateless and safe for concurrent use; all per-connection state arrives on
// the request's Host.
type ModelInvoker interface {
	Invoke(context.Context, ModelInvokeRequest) (proto.ModelRunAnswer, error)
}
