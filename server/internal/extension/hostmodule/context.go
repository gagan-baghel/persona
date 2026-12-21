package hostmodule

import (
	"errors"
	"strings"
)

// Bounds are part of the host boundary, not caller-selected limits.
const (
	ExtensionIDMost  = 32
	InvocationIDMost = 128
	MethodMost       = 128
	PermissionMost   = 128
	PermissionsMost  = 64
)

// ModuleExtensionID identifies one extension using the existing manifest ID shape.
type ModuleExtensionID string

// Valid reports whether x is a bounded manifest extension ID.
func (x ModuleExtensionID) Valid() bool {
	if len(x) == 0 || len(x) > ExtensionIDMost || !lowerAlphaNumeric(x[0]) {
		return false
	}
	for i := 1; i < len(x); i++ {
		if !lowerAlphaNumeric(x[i]) && x[i] != '_' && x[i] != '-' {
			return false
		}
	}
	return true
}

// InvocationID correlates one admitted call with its audit record.
type InvocationID string

// Valid reports whether x is nonempty, bounded and safe for structured logs.
func (x InvocationID) Valid() bool { return boundedToken(string(x), InvocationIDMost, "._:-") }

// Method names the host operation being invoked.
type Method string

// Valid reports whether x is a bounded host method name.
func (x Method) Valid() bool { return boundedToken(string(x), MethodMost, "._:/-") }

// Permission is the single host permission a call requires.
type Permission string

// Valid reports whether x is a bounded permission name.
func (x Permission) Valid() bool { return boundedToken(string(x), PermissionMost, "._:-") }

// Generation identifies one enablement of an extension. Zero is never active.
type Generation uint64

// Valid reports whether x can identify an active enablement.
func (x Generation) Valid() bool { return x != 0 }

// Context is the complete authority boundary for one host module call. The
// manager, not extension input, supplies Extension and Generation.
type Context struct {
	Extension  ModuleExtensionID
	Invocation InvocationID
	Method     Method
	Generation Generation
	Permission Permission
}

// NewContext validates and returns one invocation context.
func NewContext(extension ModuleExtensionID, invocation InvocationID, method Method, generation Generation, permission Permission) (Context, error) {
	ctx := Context{Extension: extension, Invocation: invocation, Method: method, Generation: generation, Permission: permission}
	if err := ctx.Validate(); err != nil {
		return Context{}, err
	}
	return ctx, nil
}

// Validate rejects incomplete, malformed or unbounded invocation contexts.
func (c Context) Validate() error {
	switch {
	case !c.Extension.Valid():
		return errors.New("hostmodule: invalid extension ID")
	case !c.Generation.Valid():
		return errors.New("hostmodule: generation must be nonzero")
	case !c.Invocation.Valid():
		return errors.New("hostmodule: invalid invocation ID")
	case !c.Method.Valid():
		return errors.New("hostmodule: invalid host method")
	case !c.Permission.Valid():
		return errors.New("hostmodule: invalid permission")
	default:
		return nil
	}
}

// Decision is the admission verdict included in an audit Event.
type Decision string

const (
	DecisionAllowed          Decision = "allowed"
	DecisionDisabled         Decision = "disabled"
	DecisionStaleGeneration  Decision = "stale_generation"
	DecisionPermissionDenied Decision = "permission_denied"
)

// Valid reports whether d is a known admission decision.
func (d Decision) Valid() bool {
	return d == DecisionAllowed || d == DecisionDisabled || d == DecisionStaleGeneration || d == DecisionPermissionDenied
}

// Event is one host module admission decision. It contains no credentials,
// parameters, results or caller-supplied free-form text.
type Event struct {
	Context  Context
	Decision Decision
}

func lowerAlphaNumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func boundedToken(raw string, most int, punctuation string) bool {
	if raw == "" || len(raw) > most {
		return false
	}
	for _, r := range raw {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(punctuation, r) {
			continue
		}
		return false
	}
	return true
}
