package topics

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The topics' test hooks (#7891): what the root package's integration tests of the topics still take of the
// component, because they still organize a board through the whole Service. Each goes when the last root test that
// uses it moves into this package (docs/server/architecture.md "The assistant root package"). The component's own
// code uses the unexported names these wrap. A hook carries a name of its own where production code selects the plain
// one for something else (Resolve, FromRequest, Materials): the guard that keeps
// production code off the hooks matches names.

// WorkersState is the organization's book of jobs, follow-ups and backoffs, whose clock and timer a test sets and
// whose entries it reads under its lock.
func (c *Component) WorkersState() *ConversationTopicWorkerBook { return &c.conversationTopicWorkers }

// SetJSONModel makes m the topics' model instead of the configured knowledge model.
func (c *Component) SetJSONModel(m JSONModel) { c.conversationTopicJSON = m }

// ResolveTopics resolves conversation id on machine to its board's key, logical conversation and store.
func (c *Component) ResolveTopics(ctx context.Context, machine, id string) (ConversationTopicResolved, error) {
	return c.resolveConversationTopics(ctx, machine, id)
}

// TopicsFromRequest is ResolveTopics on the machine the request's conversation runs on.
func (c *Component) TopicsFromRequest(ctx context.Context, id string) (ConversationTopicResolved, error) {
	return c.conversationTopicsFromRequest(ctx, id)
}

// Organize runs one organization pass over the resolved conversation now.
func (c *Component) Organize(ctx context.Context, resolved ConversationTopicResolved) error {
	return c.organizeConversationTopics(ctx, resolved)
}

// ReadHistory reads the history a pass over the resolved conversation reads, given the board's snapshot.
func (c *Component) ReadHistory(ctx context.Context, resolved ConversationTopicResolved,
	snapshot *db.AssistantConversationTopicSnapshot) (ConversationTopicHistory, error) {
	return c.readConversationTopicHistory(ctx, resolved, snapshot)
}

// ProofFromItems is the handoff proof items give topic, against the current board.
func (c *Component) ProofFromItems(ctx context.Context, resolved ConversationTopicResolved,
	current *db.AssistantConversationTopicSnapshot, topic db.AssistantConversationTopicRow, items []proto.Item) string {
	return c.conversationTopicProofFromItems(ctx, resolved, current, topic, items)
}

// TopicMaterials are items as the model's materials, whether any was cut, and the seq where the input budget ran
// out (0: it did not).
func TopicMaterials(items []proto.Item) ([]ConversationTopicMaterial, bool, int) {
	return conversationTopicMaterials(items)
}

// ItemRunes is the per-item rune limit for the model's materials.
const ItemRunes = conversationTopicItemRunes
