// Package missingreply is the assistant's recovery of a missing reply: when an Assistant conversation's turn settles
// with no written answer to the owner's last message (only tool output, or a placeholder such as "No response
// requested."), it asks the conversation once to answer again (prompts' assistant/answer_again.md) and, when that
// cannot be done, leaves a notice in the conversation's feed that asks the owner to send the message again. The
// owner's last vouched app input of each conversation is kept under the assistant.reply_input/ settings, so that
// overlapping completions, a newer input and a replacement manager agree on that one attempt. It moved out of the root
// package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package missingreply

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the recovery takes from the rest of the assistant: the platform's base, the session lookup (its
// DecoratedSession, for the conversation a recheck looks at again), and what it asks of the other parts in its own
// words (docs/server/architecture.md "The assistant root package"). The root's missing_reply.go implements it.
type Host interface {
	platform.Base
	platform.SessionLookup

	// AfterSettle runs settled for machine's conversation sid once its turn stayed still, on a timer.
	AfterSettle(ctx context.Context, settled func(context.Context, string, string), machine string, sid string)
	// AppendFeedOnce writes a line with this id to conversation's feed, once whoever writes it and however often; fresh
	// is false when the feed has it already.
	AppendFeedOnce(ctx context.Context, id string, conversation string, kind string, ref string, body any) (bool, error)
	// HeldBy is the card that holds machine's conversation session's turn; nil when none does.
	HeldBy(ctx context.Context, machine string, session string) *proto.Interaction
	// HistorySource reads a conversation's history (method, a device method such as
	// assistantwire.DeviceSessionItems) from where it is kept, into out.
	HistorySource(ctx context.Context, machine string, method string, params any, out any) error
	// QueuedFor is how many messages the assistant's relay queue holds for conversation id.
	QueuedFor(id string) int
	// SendParams is the params of a message the manager writes, with what it runs on filled in. It never marks the
	// message as the owner's own words, as the Service's exported SendParams does an app's.
	SendParams(ctx context.Context, p assistantwire.SendParams) (map[string]any, error)
	// ClaimReply checks owner, the owner's input of conversation sid, against the inputs the owner sent through the
	// assistant (kept in memory), and records the one attempt to get its reply; false when the input is not one of
	// them or its reply was asked for already.
	ClaimReply(sid string, owner proto.Item) bool
}

// Component is the missing reply recovery. It holds no state of its own (the inputs it arbitrates are settings in
// the store, and the in-memory record of the owner's sends is the Host's), so the root makes one on each use.
type Component struct {
	host Host
}

// New is the recovery on h.
func New(h Host) *Component { return &Component{host: h} }

// edges are the root-only capabilities the recovery needs beyond platform.Base and SessionLookup.
type edges struct {
	AfterSettle    func(ctx context.Context, settled func(context.Context, string, string), machine, sid string)
	AppendFeedOnce func(ctx context.Context, id, conversation, kind, ref string, body any) (bool, error)
	HeldBy         func(ctx context.Context, machine, session string) *proto.Interaction
	HistorySource  func(ctx context.Context, machine, method string, params, out any) error
	QueuedFor      func(id string) int
	SendParams     func(ctx context.Context, p assistantwire.SendParams) (map[string]any, error)
	ClaimReply     func(sid string, owner proto.Item) bool
}

// Option sets one injected root edge.
type Option func(*edges)

func WithAfterSettle(f func(ctx context.Context, settled func(context.Context, string, string), machine, sid string)) Option {
	return func(e *edges) { e.AfterSettle = f }
}
func WithAppendFeedOnce(f func(ctx context.Context, id, conversation, kind, ref string, body any) (bool, error)) Option {
	return func(e *edges) { e.AppendFeedOnce = f }
}
func WithHeldBy(f func(ctx context.Context, machine, session string) *proto.Interaction) Option {
	return func(e *edges) { e.HeldBy = f }
}
func WithHistorySource(f func(ctx context.Context, machine, method string, params, out any) error) Option {
	return func(e *edges) { e.HistorySource = f }
}
func WithQueuedFor(f func(id string) int) Option { return func(e *edges) { e.QueuedFor = f } }
func WithSendParams(f func(ctx context.Context, p assistantwire.SendParams) (map[string]any, error)) Option {
	return func(e *edges) { e.SendParams = f }
}
func WithClaimReply(f func(sid string, owner proto.Item) bool) Option {
	return func(e *edges) { e.ClaimReply = f }
}

type funcHost struct {
	platform.Base
	platform.SessionLookup
	e edges
}

var _ Host = funcHost{}

func (h funcHost) AfterSettle(ctx context.Context, settled func(context.Context, string, string), m, sid string) {
	h.e.AfterSettle(ctx, settled, m, sid)
}
func (h funcHost) AppendFeedOnce(ctx context.Context, id, conv, kind, ref string, body any) (bool, error) {
	return h.e.AppendFeedOnce(ctx, id, conv, kind, ref, body)
}
func (h funcHost) HeldBy(ctx context.Context, m, sid string) *proto.Interaction {
	return h.e.HeldBy(ctx, m, sid)
}
func (h funcHost) HistorySource(ctx context.Context, m, method string, params, out any) error {
	return h.e.HistorySource(ctx, m, method, params, out)
}
func (h funcHost) QueuedFor(id string) int { return h.e.QueuedFor(id) }
func (h funcHost) SendParams(ctx context.Context, p assistantwire.SendParams) (map[string]any, error) {
	return h.e.SendParams(ctx, p)
}
func (h funcHost) ClaimReply(sid string, owner proto.Item) bool { return h.e.ClaimReply(sid, owner) }

// NewHost builds a Host from the shared platform base, session lookup and injected root edges.
func NewHost(base platform.Base, lookup platform.SessionLookup, opts ...Option) Host {
	var e edges
	for _, opt := range opts {
		opt(&e)
	}
	return funcHost{Base: base, SessionLookup: lookup, e: e}
}
