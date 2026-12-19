package relaypriority

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// A2A protocol and JSON-RPC admission rules for the session A2A endpoint (#34788, Lane C2). The root HTTP handler
// keeps the wire DTO and the response writer; these rules are the protocol's admitted version, role scope, request-id
// and history-length shape, settled-state predicate and error-code table, so they unit-test without a Service or an
// HTTP server.
const (
	// ProtocolVersion is the A2A protocol version this endpoint speaks, checked against the A2A-Version header.
	ProtocolVersion = "1.0"
	// JSONRPCVersion is the only JSON-RPC envelope version accepted on the request line.
	JSONRPCVersion = "2.0"

	// JSON-RPC standard error codes.
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603

	// A2A-specific application error codes (the A2A 1.0 error range).
	CodeTaskNotFound       = -32001
	CodeTaskCancel         = -32002
	CodePushUnsupported    = -32003
	CodeOperationBusy      = -32004
	CodeContentRejected    = -32005
	CodeVersionUnsupported = -32009
	CodeExtendedCard       = -32007
)

// Device credential roles the A2A endpoint admits. The full role may do
// everything; a scoped device token opens only the scopes it was issued.
const (
	RoleFull   = "full"
	RoleScoped = "scoped"
)

// Errors specific to the JSON-RPC HTTP admission layer. The root keeps lowercase
// aliases of these so every existing call site stays unchanged. The six session
// sentinels shared across the root a2a*.go files stay declared beside the A2A task
// machinery and are injected as RPCErrors (the same injection shape as
// ParseA2AListParams' errInvalid) to avoid moving the active a2a.go sentinel
// block.
var (
	ErrUnsupported = errors.New("operation is not supported for this A2A task")
	ErrContent     = errors.New("only text/plain parts are supported")
	ErrPush        = errors.New("push notification configuration is unsupported")
)

// RPCErrors is the root package's canonical session A2A sentinels the error-code
// table recognizes. Its fields are unexported and built through NewRPCErrors so
// the set is one opaque injection value rather than a mutable record.
type RPCErrors struct {
	notFound    error
	unavailable error
	cancel      error
	invalid     error
	duplicate   error
	conflict    error
}

// NewRPCErrors binds the root session sentinels to the protocol error table.
func NewRPCErrors(notFound, unavailable, cancel, invalid, duplicate, conflict error) RPCErrors {
	return RPCErrors{
		notFound:    notFound,
		unavailable: unavailable,
		cancel:      cancel,
		invalid:     invalid,
		duplicate:   duplicate,
		conflict:    conflict,
	}
}

// HTTPRequestAllowed reports whether a device credential of role with the
// comma-separated scope header may call the A2A endpoint. A full role is admitted
// outright; a scoped role needs the agents.a2a scope.
func HTTPRequestAllowed(role, scopesHeader string) bool {
	if role == RoleFull {
		return true
	}
	return role == RoleScoped &&
		slices.Contains(strings.Split(scopesHeader, ","), assistantwire.ScopeA2A)
}

// ValidRequestID reports whether a raw JSON-RPC request id is a string or a
// number (positive or negative). Null, object and array ids are rejected by this
// endpoint's envelope contract.
func ValidRequestID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	switch id[0] {
	case '"', '-':
		return true
	default:
		return id[0] >= '0' && id[0] <= '9'
	}
}

// ValidHistoryLength reports whether an optional history length is non-negative;
// a nil pointer means the field was absent and is accepted.
func ValidHistoryLength(n *int) bool {
	return n == nil || *n >= 0
}

// Settled reports whether an internal A2A task state has reached a state in which
// a waiting SendMessage may return: terminal states plus the two states that wait
// on the owner (input_required / auth_required).
func Settled(state string) bool {
	return A2ATerminal(state) || state == "input_required" || state == "auth_required"
}

// RPCFailure maps an A2A send/query error to its JSON-RPC error code and the
// message the endpoint returns. Domain errors carry their own message; an
// unmapped error hides its detail behind the generic internal message. The
// conflict case keeps the internal code but surfaces the retry guidance.
func RPCFailure(err error, errs RPCErrors) (code int, message string) {
	code = CodeInternal
	switch {
	case errors.Is(err, errs.notFound), errors.Is(err, errs.unavailable):
		code = CodeTaskNotFound
	case errors.Is(err, errs.cancel):
		code = CodeTaskCancel
	case errors.Is(err, ErrPush):
		code = CodePushUnsupported
	case errors.Is(err, ErrUnsupported), errors.Is(err, db.ErrA2ATargetBusy):
		code = CodeOperationBusy
	case errors.Is(err, ErrContent):
		code = CodeContentRejected
	case errors.Is(err, errs.invalid), errors.Is(err, errs.duplicate):
		code = CodeInvalidParams
	case errors.Is(err, errs.conflict):
		return code, err.Error()
	default:
		return code, "Internal error"
	}
	return code, err.Error()
}
