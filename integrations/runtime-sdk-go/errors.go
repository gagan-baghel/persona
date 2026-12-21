package runtimesdk

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Standard RPC error codes shared across the runtime.sock JSON-lines wire protocol.
const (
	ErrCodeClosed          = "closed"
	ErrCodeUnsupported     = "unsupported"
	ErrCodeNotConnected    = "not_connected"
	ErrCodeTimeout         = "timeout"
	ErrCodeCancelled       = "cancelled"
	ErrCodeInternal        = "internal"
	ErrCodeRuntimeConflict = "runtime_conflict"
	ErrCodeInvalidParams   = "invalid_params"
)

// Sentinel errors returned by Client operations.
var (
	ErrClosed               = &RPCError{Code: ErrCodeClosed, Message: "connection closed"}
	ErrUnsupported          = &RPCError{Code: ErrCodeUnsupported, Message: "unsupported"}
	ErrNotConnected         = &RPCError{Code: ErrCodeNotConnected, Message: "not connected to node"}
	ErrTimeout              = &RPCError{Code: ErrCodeTimeout, Message: "request timed out"}
	ErrCancelled            = &RPCError{Code: ErrCodeCancelled, Message: "request cancelled"}
	ErrRuntimeConflict      = &RPCError{Code: ErrCodeRuntimeConflict, Message: "runtime conflict"}
	ErrDriverSPIUnsupported = &RPCError{Code: ErrCodeUnsupported, Message: "node does not advertise driver_spi feature"}
)

// RPCError represents a structured wire error on runtime.sock.
type RPCError struct {
	Message string          `json:"message"`
	Code    string          `json:"code,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// NewRPCError constructs a typed wire error with optional structured JSON data.
func NewRPCError(code, message string, data json.RawMessage) *RPCError {
	if message == "" {
		message = code
	}
	return &RPCError{
		Message: message,
		Code:    code,
		Data:    data,
	}
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return "rpc error"
}

// Is allows errors.Is matching against sentinel RPCError values by Code.
func (e *RPCError) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	t, ok := target.(*RPCError)
	if !ok {
		return false
	}
	if t == ErrDriverSPIUnsupported {
		return e == ErrDriverSPIUnsupported
	}
	return t.Code != "" && e.Code == t.Code
}

// ErrorCode extracts the wire error code from err, or "" if err is not an *RPCError.
func ErrorCode(err error) string {
	var re *RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}
