package kbdoc

import "errors"

// Bounds for the bounded document and asset contract. These are the boundary
// the Core and every caller share; the Core may impose tighter limits on the
// books it owns.
const (
	// MaxAssetIDLen is the maximum length of a logical asset id.
	MaxAssetIDLen = 120
	// MaxAssetBytes is the largest decoded payload a one-shot AssetPut carries
	// (1 MiB). Photos and artifact images share this ceiling; larger media uses
	// chunked or dedicated channels.
	MaxAssetBytes = 1 << 20
	// MaxDocParts is the maximum number of document parts in one Commit.
	MaxDocParts = 16
	// MaxListLimit is the largest page size a ListQuery may request; a larger
	// limit is cut to it.
	MaxListLimit = 200
	// DefaultListLimit is the page size used when ListQuery.Limit is zero.
	DefaultListLimit = 30
	// MaxIdempotencyKeyLen bounds a client-supplied idempotency key, matching
	// the house convention for idempotency keys.
	MaxIdempotencyKeyLen = 128
	// MaxMIMELen bounds a MIME type string.
	MaxMIMELen = 255
)

// ErrorCode is a stable, domain-neutral failure code. The literal values are
// the same as the wire KB error codes (sdk/go/wire KBErrorCode*), so an
// adapter maps a kbdoc error to the wire error of the same value without
// translation.
type ErrorCode string

const (
	CodeInvalidParams ErrorCode = "invalid_params"
	CodeNotFound      ErrorCode = "not_found"
	CodeConflict      ErrorCode = "conflict"
	CodeUnavailable   ErrorCode = "kb_unavailable"
)

// Error is a kbdoc validation or store failure. Code is always one of the
// Code* constants; Field names the offending DTO field when the failure is a
// parameter problem.
type Error struct {
	Code    ErrorCode
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "kbdoc: " + string(e.Code) + ": " + e.Field + ": " + e.Message
	}
	return "kbdoc: " + string(e.Code) + ": " + e.Message
}

// ErrorCodeOf returns the stable kbdoc code carried by err, or "" when err is
// not a kbdoc *Error. Because the code literals equal the frozen wire KB error
// codes, an adapter maps the result straight to the wire error code.
func ErrorCodeOf(err error) ErrorCode {
	var ke *Error
	if errors.As(err, &ke) {
		return ke.Code
	}
	return ""
}

func invalidField(field, message string) *Error {
	return &Error{Code: CodeInvalidParams, Field: field, Message: message}
}
