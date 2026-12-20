package runtimeextras

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type onceIDKey struct{}

// WithOnceID attaches an independent relay once_id to ctx so runtimes can deduplicate retries
// without setting client_msg_id on transcript items or owner-authored send tracking.
func WithOnceID(ctx context.Context, id assistantwire.RelayOnceID) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, onceIDKey{}, id)
}

// OnceIDFrom returns the relay once_id carried on ctx, or "" when absent.
func OnceIDFrom(ctx context.Context) assistantwire.RelayOnceID {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(onceIDKey{}).(assistantwire.RelayOnceID)
	return id
}

// ApplyRuntimeSendIDs populates runtime session.send deduplication fields.
// client_msg_id is forwarded only when explicitly supplied for an owner/logical message;
// once_id is forwarded independently and never borrowed as client_msg_id (#33163).
func ApplyRuntimeSendIDs(ctx context.Context, params map[string]any, clientMsgID string) {
	if clientMsgID != "" {
		params["client_msg_id"] = clientMsgID
	}
	if onceID := OnceIDFrom(ctx); onceID != "" {
		params["once_id"] = string(onceID)
	}
}

// ResolveAssistantDedupKey returns the node deduplication key for an assistant.send call to session, preferring
// once_id over client_msg_id, "" with neither. It is the conversation's: the same id sent to another conversation is
// another message, which goes in, not a repeat answered with the first one's receipt.
func ResolveAssistantDedupKey(session string, onceID assistantwire.RelayOnceID, clientMsgID string) string {
	id := clientMsgID
	if onceID != "" {
		id = string(onceID)
	}
	if id == "" {
		return ""
	}
	return session + "\x00" + id
}
