package rulebooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// What the rulebooks use of the root package's small helpers, here so they do not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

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

// entrySourceID is a ledger entry's id derived from parts, the same for the same parts (entries_sources.go, which
// moved from the root to internal/assistant/entrysources and keeps its own there).
func entrySourceID(parts ...string) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return "entry_" + hex.EncodeToString(sum[:16])
}

// entriesStore is the ledger as the store has it (internal/assistant/entries's Ledger).
type entriesStore interface {
	AppendAssistantEntry(context.Context, proto.AssistantEntry) (proto.AssistantEntry, error)
	ListAssistantEntries(context.Context, proto.AssistantEntriesParams, bool) (proto.AssistantEntriesResult, error)
	AssistantEntry(context.Context, string) (proto.AssistantEntry, error)
}

// entriesDB is the store's ledger; nil without the manager database (internal/assistant/entries's DB).
func (c *Component) entriesDB() entriesStore {
	st, _ := c.host.Store().(entriesStore)
	return st
}
