package host

import (
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ErrCallTimeout marks a call the host bounded with its own per-call timeout and that elapsed that bound. It is a
// host-generated condition, distinguishable from a plugin program's own JSON-RPC error that happens to use the
// standard "timeout" code (extension.CodeTimeout): a program may return {code:"timeout", message:"backend queue
// expired"} as an ordinary failure, and callers must preserve its message. Only this sentinel (or an elapsed context
// deadline) maps to the fixed "did not answer within …" deadline text.
var ErrCallTimeout = errors.New("extension host call timed out")

// callFailure keeps RPC codes and sentinel identity while rendering the hub-owned explanation in a request's language.
// timeout is true only for the host-bounded deadline produced by newCallTimeout; other call failures (for example
// Proc.notRunningErr) must not carry ErrCallTimeout, or callers would misreport a stopped program as a deadline.
type callFailure struct {
	message error
	cause   error
	timeout bool
}

func (e *callFailure) Error() string { return e.message.Error() }
func (e *callFailure) Text(l i18n.Lang) string {
	return i18n.ExtensionStatusText(l, i18n.Localize(e.message, l))
}
func (e *callFailure) Unwrap() []error {
	if e.timeout {
		return []error{e.message, e.cause, ErrCallTimeout}
	}
	return []error{e.message, e.cause}
}

// IsCallTimeout reports whether err is a host-bounded call timeout (the Proc.call deadline converted by
// newCallTimeout). A bare *rpc.Error with code extension.CodeTimeout returned by a plugin program is NOT a host
// timeout and returns false.
func IsCallTimeout(err error) bool { return errors.Is(err, ErrCallTimeout) }

func newCallTimeout(name, method string, duration time.Duration) error {
	msg := i18n.ErrEnglish("extension-status.call_timeout", i18n.Args{"name": name, "method": method, "duration": duration.String()})
	return &callFailure{message: msg, cause: &rpc.Error{Code: extension.CodeTimeout, Message: msg.Error()}, timeout: true}
}
