package convswitch

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
)

// logicalStore is the part of the manager store these lookups need.
type logicalStore interface {
	LogicalConversation(context.Context, string, string) (*db.LogicalConversation, error)
}

type logicalConversationsStore interface {
	LogicalConversations(context.Context) ([]db.LogicalConversation, error)
}

type logicalSessionConversationsStore interface {
	LogicalConversationsForSession(context.Context, string) ([]db.LogicalConversation, error)
}

// logicalSweepGate is implemented by the manager database. Test stores and older implementations without it keep
// the unconditional read.
type logicalSweepGate interface {
	LogicalSweepNeeded(context.Context) (bool, error)
}

// SweepRows returns the conversations the periodic logical sweep must examine. When the store can tell that no
// switch, input delivery, or segment close is pending, it returns no rows rather than reading every conversation.
func SweepRows(ctx context.Context, store any) ([]db.LogicalConversation, error) {
	st, ok := store.(logicalConversationsStore)
	if !ok {
		return nil, nil
	}
	if gate, ok := store.(logicalSweepGate); ok {
		needed, err := gate.LogicalSweepNeeded(ctx)
		if err != nil || !needed {
			return nil, err
		}
	}
	return st.LogicalConversations(ctx)
}

// PickRows loads the conversations a session-only model-pick update may affect. Stores with the targeted read use
// the session index; test stores keep the full read.
func PickRows(ctx context.Context, store any, session string) ([]db.LogicalConversation, error) {
	if st, ok := store.(logicalSessionConversationsStore); ok {
		return st.LogicalConversationsForSession(ctx, session)
	}
	st, ok := store.(logicalConversationsStore)
	if !ok {
		return nil, nil
	}
	return st.LogicalConversations(ctx)
}

// ExecutionMachine is the active segment's machine for a logical conversation, or machine when it has none.
func ExecutionMachine(ctx context.Context, store any, machine, session string) string {
	st, ok := store.(logicalStore)
	if !ok {
		return machine
	}
	c, err := st.LogicalConversation(ctx, machine, session)
	if err == nil && c != nil {
		if a, ok := c.Active(); ok {
			return a.MachineID
		}
	}
	return machine
}

// PickConversation returns a conversation whose model pick may follow a non-root segment. A missing, deleted, or
// first-segment conversation needs no logical pick handling.
func PickConversation(ctx context.Context, store any, machine, session string) (*db.LogicalConversation, error) {
	st, ok := store.(logicalStore)
	if !ok {
		return nil, nil
	}
	c, err := st.LogicalConversation(ctx, machine, session)
	if err != nil || c == nil {
		return nil, err
	}
	a, ok := c.Active()
	if !ok || c.Deleted || a.Ordinal == 1 {
		return nil, nil
	}
	return c, nil
}
