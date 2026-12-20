package requestrole

import "context"

// The not-owner mark is who is asking a tool call, as the role header is who is asking a request: a conversation that
// is not the owner's, for the tools that may do for the owner what nobody else may (docs/assistant/knowledge.md
// "Rewrite pacing"). Such a conversation writes to other people (the Inbox's, Lark /agent's, one an extension opened),
// or someone else holds it though it runs as the owner's own does (a Lark private-DM visitor's full session), or one of
// these opened or scheduled it. The assistant's root package tells which from the conversations' origins and marks the
// call (WithNotOwner); kb_update then may not ask for a summary to be rewritten past the knowledge base's rewrite
// cooldown, and what conversation_new opens and what schedule_followup and schedule_routine schedule or change are
// noted not the owner's in turn (NotOwner), so the mark follows every conversation such a call leads to, now or when a
// scheduled run starts it. The root and two of its components (kbtools, schedule) read it.

// MarksNotOwner says whether the root marks a call of tool (WithNotOwner): the tools that read the mark.
func MarksNotOwner(tool string) bool {
	switch tool {
	case "kb_update", "conversation_new", "schedule_routine", "schedule_followup":
		return true
	}
	return false
}

type notOwnerKey struct{}

// WithNotOwner is ctx marked as that of a tool call from a conversation that is not the owner's, when notOwner is set.
func WithNotOwner(ctx context.Context, notOwner bool) context.Context {
	if !notOwner {
		return ctx
	}
	return context.WithValue(ctx, notOwnerKey{}, true)
}

// NotOwner says whether ctx is that of a tool call from a conversation that is not the owner's (WithNotOwner).
func NotOwner(ctx context.Context) bool {
	v, _ := ctx.Value(notOwnerKey{}).(bool)
	return v
}
