package remotedriver

import (
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/rpc"
)

// Stable machine-readable error codes shared with the runtime protocol.
const (
	// CodeUnsupported is returned when the connection did not advertise the
	// capability a method needs or answered the method with "unsupported".
	CodeUnsupported = "unsupported"
	// CodeRuntimeAway is returned when the connection is gone while a call is
	// in flight or before it is sent. Consumers map it to offline/away.
	CodeRuntimeAway = "runtime_away"
)

// Sentinel errors support errors.Is without depending on the concrete type.
var (
	ErrUnsupported = errors.New("remotedriver: capability unsupported by remote runtime")
	ErrRuntimeAway = errors.New("remotedriver: remote runtime connection is away")
)

// UnsupportedError names the gated capability/method that is unavailable.
type UnsupportedError struct {
	capability string
	method     string
	// remote is true when the peer itself answered unsupported; otherwise the
	// local capability gate refused before sending.
	remote bool
	cause  error
}

func newUnsupported(capability, method string) *UnsupportedError {
	return &UnsupportedError{capability: capability, method: method}
}

func newRemoteUnsupported(method string, cause error) *UnsupportedError {
	return &UnsupportedError{method: method, remote: true, cause: cause}
}

// Capability is the gated capability name.
func (e *UnsupportedError) Capability() string { return e.capability }

// Method is the RPC method that was gated or rejected.
func (e *UnsupportedError) Method() string { return e.method }

// Remote reports whether the peer answered unsupported.
func (e *UnsupportedError) Remote() bool { return e.remote }

func (e *UnsupportedError) Error() string {
	if e == nil {
		return ErrUnsupported.Error()
	}
	if e.remote && e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", CodeUnsupported, e.method, e.cause)
	}
	return fmt.Sprintf("%s: %s needs %s", CodeUnsupported, e.method, e.capability)
}

func (e *UnsupportedError) Unwrap() error {
	if e != nil && e.cause != nil {
		return errors.Join(ErrUnsupported, e.cause)
	}
	return ErrUnsupported
}

// Code implements the protocol code interface used by node error mapping.
func (e *UnsupportedError) Code() string { return CodeUnsupported }

// AwayError marks a call that could not complete because the conn went away.
type AwayError struct {
	method string
	cause  error
}

func newAway(method string, cause error) *AwayError { return &AwayError{method: method, cause: cause} }

// Method is the RPC method that failed.
func (e *AwayError) Method() string { return e.method }

func (e *AwayError) Error() string {
	if e == nil {
		return ErrRuntimeAway.Error()
	}
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", CodeRuntimeAway, e.method, e.cause)
	}
	return fmt.Sprintf("%s: %s", CodeRuntimeAway, e.method)
}

func (e *AwayError) Unwrap() error {
	if e != nil && e.cause != nil {
		return errors.Join(ErrRuntimeAway, e.cause)
	}
	return ErrRuntimeAway
}

// Code implements the protocol code interface used by node error mapping.
func (e *AwayError) Code() string { return CodeRuntimeAway }

// CallError wraps any other transport/protocol failure without hiding it.
type CallError struct {
	method string
	cause  error
}

func newCallError(method string, cause error) *CallError {
	return &CallError{method: method, cause: cause}
}

// Method is the RPC method that failed.
func (e *CallError) Method() string { return e.method }

func (e *CallError) Error() string { return fmt.Sprintf("remotedriver: %s: %v", e.method, e.cause) }
func (e *CallError) Unwrap() error { return e.cause }

// classify maps a Conn.Call error to the Driver's typed failure family. A
// peer-reported unsupported stays Unsupported; a closed/dropped transport is
// runtime_away; everything else is a plain CallError.
func classify(method string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, rpc.ErrClosed) || errors.Is(err, rpc.ErrDropped) {
		return newAway(method, err)
	}
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) {
		switch rpcErr.Code {
		case CodeUnsupported:
			return newRemoteUnsupported(method, err)
		case CodeRuntimeAway:
			return newAway(method, err)
		}
	}
	return newCallError(method, err)
}
