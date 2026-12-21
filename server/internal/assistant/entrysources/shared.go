package entrysources

import (
	"bytes"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// What the ledger's sources use of the root package's small helpers, here so they do not reach back for them. Each is
// a copy of the root's (named after it), which keeps its own.

// strictParams decodes a call's params into out, refusing a field out does not have (the root's conversations_rpc.go).
func strictParams(method string, raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return conversationsInvalid(method, err.Error())
	}
	return nil
}

// conversationsInvalid is the invalid_params error of a call (the root's conversations_rpc.go).
func conversationsInvalid(method, message string) error {
	return &rpc.Error{Code: bus.CodeInvalidParams, Message: method + ": " + message}
}

// spaceOf is the space of an assistant conversation: its own Space when the hub set it, else its directory's (the
// root's health.go).
func spaceOf(c proto.Session) string {
	if c.Space != "" {
		return c.Space
	}
	return identity.SpaceOf(c.Cwd)
}
