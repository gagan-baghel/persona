package topics

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/durablehistory"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func conversationSendTool(name string) bool {
	name = compat.CanonicalMCPToolName(strings.TrimSpace(name))
	return name == "conversation_send" || slices.Contains(compat.MCPToolNames([]string{"conversation_send"}), name)
}

func conversationSendToolResult(items []proto.Item, toolUseID string) (proto.Item, bool) {
	if strings.TrimSpace(toolUseID) == "" {
		return proto.Item{}, false
	}
	for _, item := range items {
		if item.Kind == proto.KindToolResult && item.ToolUseID == toolUseID && (item.Stored == nil || item.Stored.Complete) {
			return item, true
		}
	}
	return proto.Item{}, false
}

var conversationQueueReceipts = i18n.NewCatalogMatcher(func(key string) bool {
	return key == "assistant-conversations.relay_queued_at_receiver" || key == "assistant-conversations.relay_kept_for_next_turn"
})

// parseConversationSendReceipt classifies a conversation_send tool_result text produced by toolConversationSend.
// Only an explicit non-error "Sent to ..." receipt counts as delivered; queued, kept/Later, error, and unknown texts
// never prove delivery.
func parseConversationSendReceipt(res proto.Item) (delivered, queued bool, targetID string) {
	if res.IsError {
		return false, false, ""
	}
	text := strings.TrimSpace(res.Text)
	if text == "" {
		return false, false, ""
	}
	if strings.HasPrefix(text, "Kept for ") || strings.HasPrefix(text, "Queued for ") || strings.Contains(text, "is queued (") || conversationQueueReceipts.Key(text) != "" {
		return false, true, ""
	}
	if !strings.HasPrefix(text, "Sent to ") {
		return false, false, ""
	}
	first := text
	if nl := strings.IndexByte(first, '\n'); nl >= 0 {
		first = first[:nl]
	}
	if dot := strings.Index(first, ")."); dot > 0 {
		if open := strings.LastIndexByte(first[:dot], '('); open >= 0 {
			id := strings.TrimSpace(first[open+1 : dot])
			if id != "" && !strings.ContainsAny(id, " \t\r\n") {
				return true, false, id
			}
		}
	}
	return true, false, ""
}

func (c *Component) resolveConversationTopicTarget(ctx context.Context, resolved ConversationTopicResolved, rawID string) (proto.Session, bool) {
	rawID = strings.TrimSpace(rawID)
	if rawID == "" || resolved.Key.MachineID == "" {
		return proto.Session{}, false
	}
	space := resolved.Key.Space
	target, err := c.host.SpaceConversationOnMachine(ctx, resolved.Key.MachineID, rawID, &space)
	if err != nil || target.SessionID == "" {
		return proto.Session{}, false
	}
	return target, true
}

func conversationTopicTargetMatches(rawID, fullID string) bool {
	rawID = strings.TrimSpace(rawID)
	fullID = strings.TrimSpace(fullID)
	if rawID == "" || fullID == "" {
		return false
	}
	return rawID == fullID || (len(rawID) >= 8 && strings.HasPrefix(fullID, rawID))
}

// normalizeConversationTopicTarget resolves a target conversation ID (including an 8+ character prefix) to its full
// canonical session ID using the owning space's session registry or the matching conversation_send receipt.
func (c *Component) normalizeConversationTopicTarget(ctx context.Context, resolved ConversationTopicResolved, rawTarget, sourceItemID string, items []proto.Item) string {
	rawTarget = strings.TrimSpace(rawTarget)
	if rawTarget == "" {
		return ""
	}
	if target, ok := c.resolveConversationTopicTarget(ctx, resolved, rawTarget); ok {
		return target.SessionID
	}
	if sourceItemID != "" {
		for _, item := range items {
			if item.ID != sourceItemID || item.Kind != proto.KindToolUse || !conversationSendTool(item.ToolName) {
				continue
			}
			if res, ok := conversationSendToolResult(items, item.ToolUseID); ok {
				if delivered, _, receiptID := parseConversationSendReceipt(res); delivered && conversationTopicTargetMatches(rawTarget, receiptID) {
					return receiptID
				}
			}
			var call struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(item.ToolInput, &call) == nil {
				if target, ok := c.resolveConversationTopicTarget(ctx, resolved, call.ID); ok && conversationTopicTargetMatches(rawTarget, target.SessionID) {
					return target.SessionID
				}
			}
			break
		}
	}
	return rawTarget
}

func (c *Component) conversationTopicProofItems(ctx context.Context, resolved ConversationTopicResolved, sourceItemID string) []proto.Item {
	page, err := c.host.LogicalHistoryPage(ctx, resolved.Store, resolved.Logical, durablehistory.Params{SessionID: resolved.Logical.SessionID, Turns: 6, LazyImages: true})
	if err != nil {
		return nil
	}
	if sourceItemID == "" {
		return page.Items
	}
	for _, item := range page.Items {
		if item.ID == sourceItemID {
			return page.Items
		}
	}
	raw, err := c.host.LogicalFullItem(ctx, resolved.Logical, "session.item", durablehistory.Params{SessionID: resolved.Logical.SessionID, ItemID: sourceItemID, LazyImages: true})
	if err != nil {
		return page.Items
	}
	var source proto.Item
	if json.Unmarshal(raw, &source) != nil || source.Seq <= 0 {
		return page.Items
	}
	from, through := source.Seq, source.Seq+10
	scoped, err := c.host.LogicalHistoryPage(ctx, resolved.Store, resolved.Logical, durablehistory.Params{
		SessionID: resolved.Logical.SessionID, From: &from, Through: &through, LazyImages: true,
	})
	if err != nil {
		return page.Items
	}
	return scoped.Items
}

func (c *Component) conversationTopicProof(ctx context.Context, resolved ConversationTopicResolved,
	current *db.AssistantConversationTopicSnapshot, topic db.AssistantConversationTopicRow) (string, error) {
	if topic.Status != "handed_off" {
		return "none", nil
	}
	items := c.conversationTopicProofItems(ctx, resolved, topic.SourceItemID)
	return c.conversationTopicProofFromItems(ctx, resolved, current, topic, items), nil
}

func (c *Component) conversationTopicProofFromItems(ctx context.Context, resolved ConversationTopicResolved,
	current *db.AssistantConversationTopicSnapshot, topic db.AssistantConversationTopicRow, items []proto.Item) string {
	if topic.Status != "handed_off" {
		return "none"
	}
	// A previously verified handoff stays verified when its source leaves the incremental page or the linked work later
	// changes state. The read projection exposes that newer to-do state without rewriting the discussion's history.
	if current != nil {
		for _, old := range current.Topics {
			if old.ID == topic.ID && old.Status == "handed_off" && old.TodoID == topic.TodoID &&
				old.TargetConversationID == topic.TargetConversationID && old.SourceItemID == topic.SourceItemID && old.DeletedAt == nil {
				if topic.TodoID != "" {
					return "todo"
				}
				if topic.TargetConversationID != "" {
					return "delivered"
				}
			}
		}
	}
	if topic.TodoID != "" && c.host.TodoOpen(ctx, topic.TodoID) {
		return "todo"
	}
	topicTargetID := c.normalizeConversationTopicTarget(ctx, resolved, topic.TargetConversationID, topic.SourceItemID, items)
	if topicTargetID == "" {
		return "none"
	}
	for _, item := range items {
		if item.ID != topic.SourceItemID || item.Kind != proto.KindToolUse || !conversationSendTool(item.ToolName) {
			continue
		}
		var call struct {
			ID   string `json:"id"`
			Text string `json:"text"`
			Wake *bool  `json:"wake"`
		}
		if json.Unmarshal(item.ToolInput, &call) != nil || strings.TrimSpace(call.Text) == "" {
			return "none"
		}
		if call.Wake != nil && !*call.Wake {
			return "queued"
		}
		res, hasResult := conversationSendToolResult(items, item.ToolUseID)
		if !hasResult {
			return "none"
		}
		delivered, queued, receiptTargetID := parseConversationSendReceipt(res)
		if queued {
			return "queued"
		}
		if !delivered {
			return "none"
		}
		callTarget, callOK := c.resolveConversationTopicTarget(ctx, resolved, call.ID)
		if callOK && receiptTargetID != "" && callTarget.SessionID != receiptTargetID {
			return "none"
		}
		verifiedTargetID := ""
		switch {
		case callOK:
			verifiedTargetID = callTarget.SessionID
		case receiptTargetID != "" && conversationTopicTargetMatches(call.ID, receiptTargetID):
			verifiedTargetID = receiptTargetID
		default:
			return "none"
		}
		if verifiedTargetID == topicTargetID {
			return "delivered"
		}
		return "none"
	}
	return "none"
}
