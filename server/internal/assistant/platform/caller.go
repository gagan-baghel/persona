package platform

import "context"

// Tool caller context carries the machine and conversation a model's tool call came from. The assistant root tags
// it on the context before a tool reaches a kernel/seam module, so a domain module's narrow Host can ask only for
// the caller identity it needs instead of receiving the whole Service. The hub's own calls carry none. The key
// lives here so the root and every component package tag the same value; card_source.go is the same pattern.
type toolCallerKey struct{}

// WithToolCaller returns ctx tagged with the machine and conversation the call came from.
func WithToolCaller(ctx context.Context, machine, session string) context.Context {
	return context.WithValue(ctx, toolCallerKey{}, [2]string{machine, session})
}

// ToolCallerFromContext returns the tagged machine and conversation; both are "" when the call did not come through
// the assistant's model-tool entry (for example a hub-internal dispatch).
func ToolCallerFromContext(ctx context.Context) (machine, session string) {
	c, _ := ctx.Value(toolCallerKey{}).([2]string)
	return c[0], c[1]
}
