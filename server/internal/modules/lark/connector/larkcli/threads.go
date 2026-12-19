package larkcli

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/formats"
	"github.com/nwverse/persona/server/internal/connectorwire"

	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Thread preserves the source's message boundaries. Inbox context is a legacy
// text projection and cannot supply identity, direction or pagination for this page.
func (c *Connector) Thread(ctx context.Context, thread, before string, limit int) (connectorwire.ThreadPage, error) {
	chatID, topic, err := conversationIDs(thread)
	if err != nil {
		return connectorwire.ThreadPage{}, conversationError(err)
	}
	if limit <= 0 || limit > connectorwire.ThreadMost {
		limit = connectorwire.ThreadMost
	}
	if err := threadPolicyFastReject(c.replyVisibilityPolicy(), chatID); err != nil {
		return connectorwire.ThreadPage{}, err
	}
	auth, err := c.runner.AuthStatus(ctx)
	if err != nil {
		return connectorwire.ThreadPage{}, conversationError(err)
	}
	if !auth.LoggedIn || auth.Expired {
		return connectorwire.ThreadPage{}, conversationError(&adapter.Error{Kind: adapter.KindNotLoggedIn})
	}
	policy := c.replyVisibilityPolicy()
	if err := threadPolicyFastReject(policy, chatID); err != nil {
		return connectorwire.ThreadPage{}, err
	}
	var (
		record        chan chatRecord
		preflightRec  chatRecord
		verifiedGroup bool
	)
	if policy.direct {
		rec, ok := c.preflightThreadGroupChat(ctx, chatID)
		if !ok {
			return connectorwire.ThreadPage{}, threadVisibilityDeniedError()
		}
		preflightRec = rec
		verifiedGroup = true
	} else {
		// The chat's own record is read beside the messages: a first open waits for one of the two reads, not both.
		record = make(chan chatRecord, 1)
		go func() { record <- c.conversationChat(ctx, chatID) }()
	}
	source, err := c.runner.ListMessages(ctx, chatID, topic, before, limit)
	if err != nil {
		return connectorwire.ThreadPage{}, conversationError(err)
	}
	r := preflightRec
	if record != nil {
		r = <-record
	}
	// Re-read visibility controls after ListMessages and GetChat complete so a
	// concurrent exclusion or direct-chat update closes the TOCTOU window.
	policy = c.replyVisibilityPolicy()
	if err := threadPolicyFastReject(policy, chatID); err != nil {
		return connectorwire.ThreadPage{}, err
	}
	if policy.enabled && topic != "" && len(source.Messages) == 0 && source.HasMore {
		return connectorwire.ThreadPage{}, threadVisibilityDeniedError()
	}
	page := connectorwire.ThreadPage{Chat: connectorwire.ThreadChat{ID: thread, Kind: ""}, Messages: []connectorwire.ThreadMessage{}}
	seen := make(map[string]bool, len(source.Messages))
	for _, m := range source.Messages {
		if policy.enabled {
			if topic != "" && threadMessageChatID(m) != chatID {
				return connectorwire.ThreadPage{}, threadVisibilityDeniedError()
			}
			if (m.ChatID == "" || m.ChatID == chatID) &&
				(m.ChatType != "" || m.ChatMode != "" || m.IsGroup != adapter.ChatGroupUnspecified) &&
				policy.chatExcluded(chatID, m.ChatType, m.ChatMode, m.IsGroup) {
				return connectorwire.ThreadPage{}, threadVisibilityDeniedError()
			}
		}
		if m.MessageID == "" || seen[m.MessageID] {
			continue
		}
		seen[m.MessageID] = true
		// Never display a response belonging to a different chat or topic.
		if m.ChatID != "" && m.ChatID != chatID {
			continue
		}
		if topic != "" && m.ThreadID != "" && m.ThreadID != topic {
			continue
		}
		if m.ChatType == "p2p" {
			page.Chat.Kind = "dm"
		} else if m.ChatType == "group" {
			page.Chat.Kind = "group"
		}
		if m.ChatName != "" {
			page.Chat.Name = m.ChatName
		}
		mine := auth.OpenID != "" && (m.Sender.IDType == "" || m.Sender.IDType == "open_id") && m.Sender.ID == auth.OpenID
		text := conversationText(m.Content)
		format := ""
		if m.MsgType == "post" || m.MsgType == "interactive" {
			format = "markdown"
		}
		out := connectorwire.ThreadMessage{ID: m.MessageID, At: conversationTime(m.CreateTime), Sender: connectorwire.ThreadPerson{ID: m.Sender.ID, Name: m.Sender.Name}, Mine: mine, Text: text, Format: format, Edited: m.Updated, Media: messageImage(m)}
		if len(out.Media) > 0 {
			out.Text = ""
		}
		// Existing Inbox items may predate stored AppLinks. Their loaded original
		// message can still supply its source link without recollecting history.
		out.URL = sourceAppLink(m)
		if m.Deleted {
			out.Text = ""
			out.Format = ""
			out.Recalled = true
			// Keep the old event projection for clients that predate Recalled.
			out.Event = true
		}
		if m.ParentID != "" {
			out.ReplyTo = &connectorwire.ThreadQuote{ID: m.ParentID}
		}
		page.Messages = append(page.Messages, out)
	}
	if source.HasMore {
		page.Before = source.PageToken
	}
	page.Chat.Kind = cmp.Or(page.Chat.Kind, r.kind)
	page.Chat.Name = cmp.Or(page.Chat.Name, r.name)
	if policy.enabled {
		chatType := ""
		switch page.Chat.Kind {
		case "dm":
			chatType = "p2p"
		case "group":
			chatType = "group"
		}
		if chatType == "" && verifiedGroup {
			chatType = "group"
		}
		if policy.chatExcluded(chatID, chatType, "", adapter.ChatGroupUnspecified) {
			return connectorwire.ThreadPage{}, threadVisibilityDeniedError()
		}
	}
	if page.Chat.Kind == "dm" && page.Chat.Name == "" {
		// A direct chat's record has no name: it is the other person's, as the item's title is.
		for _, m := range page.Messages {
			if !m.Mine && !m.Event && m.Sender.Name != "" {
				page.Chat.Name = m.Sender.Name
				break
			}
		}
	}
	return page, nil
}

func threadVisibilityDeniedError() error {
	return &rpc.Error{Code: "no_permission", Message: errReplyVisibilityDenied.Error()}
}

func threadPolicyFastReject(policy replyVisibilityPolicy, chatID string) error {
	if !policy.enabled {
		return nil
	}
	chatID = strings.TrimSpace(chatID)
	if policy.invalid || chatID == "" {
		return threadVisibilityDeniedError()
	}
	if _, listed := policy.excluded[chatID]; listed {
		return threadVisibilityDeniedError()
	}
	return nil
}

func (c *Connector) preflightThreadGroupChat(ctx context.Context, chatID string) (chatRecord, bool) {
	now := c.currentTime()
	c.recordsMu.Lock()
	r, ok := c.chatRecords[chatID]
	c.recordsMu.Unlock()
	if ok && now.Before(r.until) && r.kind != "" {
		return r, r.kind == "group"
	}
	chat, err := c.runner.GetChat(ctx, chatID)
	if err != nil {
		return chatRecord{}, false
	}
	direct, known, consistent := replyDirectChatType(chat.ChatType, chat.ChatMode, chat.IsGroup)
	if !consistent || !known {
		return chatRecord{}, false
	}
	kind := "group"
	if direct {
		kind = "dm"
	}
	rec := chatRecord{
		kind:  kind,
		name:  strings.TrimSpace(chat.Name),
		until: now.Add(chatRecordKeep),
	}
	c.recordsMu.Lock()
	if c.chatRecords == nil {
		c.chatRecords = map[string]chatRecord{}
	}
	c.chatRecords[chatID] = rec
	c.recordsMu.Unlock()
	return rec, !direct
}

// chatRecord is what a chat's own record says of it: its kind as a conversation page has it ("dm", "group"; "" when
// it could not be read) and its name, until when that holds.
type chatRecord struct {
	kind, name string
	until      time.Time
}

// How long a chat's record is kept: its kind never changes, a renamed group shows its new name within the hour. A
// record that could not be read is asked for again a minute later.
const (
	chatRecordKeep  = time.Hour
	chatRecordRetry = time.Minute
)

// conversationChat is the chat's kind and name from its own record (lark-cli `im chats get`). The message list carries
// neither (lark-cli 1.0.98 to 1.0.100), and the apps show a page whose kind is not a chat's as the item's plain text:
// a Lark conversation opened on iOS and Android as all of its messages run together.
func (c *Connector) conversationChat(ctx context.Context, chatID string) chatRecord {
	now := c.currentTime()
	c.recordsMu.Lock()
	r, ok := c.chatRecords[chatID]
	c.recordsMu.Unlock()
	if ok && now.Before(r.until) {
		return r
	}
	r = chatRecord{until: now.Add(chatRecordRetry)}
	if chat, err := c.runner.GetChat(ctx, chatID); err == nil {
		if direct, known, consistent := replyDirectChatType(chat.ChatType, chat.ChatMode, chat.IsGroup); consistent && known {
			if direct {
				r.kind = "dm"
			} else {
				r.kind = "group"
			}
		}
		r.name = strings.TrimSpace(chat.Name)
		if r.kind != "" {
			r.until = now.Add(chatRecordKeep)
		}
	} else if ctx.Err() != nil {
		return chatRecord{} // the page was given up on: nothing learned, nothing kept
	}
	c.recordsMu.Lock()
	if c.chatRecords == nil {
		c.chatRecords = map[string]chatRecord{}
	}
	c.chatRecords[chatID] = r
	c.recordsMu.Unlock()
	return r
}

// ChatTitle returns a best-effort human-readable display name for chatID (an
// exact oc_ chat id), reusing the in-memory chatRecords cache and read-only
// `im chats get`. Excluded chats under private-chat visibility controls return
// ("", nil) without exposing metadata. It never performs writes.
func (c *Connector) ChatTitle(ctx context.Context, chatID string) (string, error) {
	if c == nil || c.runner == nil {
		return "", nil
	}
	chatID = strings.TrimSpace(chatID)
	if !validChatID(chatID) {
		return "", nil
	}
	c.inboxMu.Lock()
	invalid := c.managedInboxVisibilityInvalid
	_, excluded := c.inboxExcludeChats[chatID]
	_, managedExcluded := c.managedInboxExcludeChats[chatID]
	c.inboxMu.Unlock()
	if invalid || excluded || managedExcluded {
		return "", nil
	}
	rec := c.conversationChat(ctx, chatID)
	// Re-acquire inboxMu after conversationChat to close any TOCTOU window if
	// visibility controls changed concurrently, and enforce explicit chatID +
	// direct-chat exclusions before returning either rec.name or inboxThings.
	c.inboxMu.Lock()
	defer c.inboxMu.Unlock()
	chatType := ""
	switch rec.kind {
	case "dm":
		chatType = "p2p"
	case "group":
		chatType = "group"
	}
	if c.replyChatExcludedLocked(chatID, chatType, "") {
		return "", nil
	}
	if rec.name != "" {
		return rec.name, nil
	}
	// A direct chat's own record may have no name; reuse an in-memory collected
	// Inbox thing's title without issuing extra subprocess reads.
	prefix := formats.ConversationKey(chatID, "")
	if thing, ok := c.inboxThings[prefix]; ok && !c.replyThingExcludedLocked(thing) {
		if title := strings.TrimSpace(thing.Title); title != "" && title != chatID {
			return title, nil
		}
	}
	var bestTitle string
	var bestAt time.Time
	var bestThread string
	for thread, thing := range c.inboxThings {
		if !strings.HasPrefix(thread, prefix+":thread:") || c.replyThingExcludedLocked(thing) {
			continue
		}
		title := strings.TrimSpace(thing.Title)
		if title == "" || title == chatID {
			continue
		}
		if bestTitle == "" || thing.At.After(bestAt) || (thing.At.Equal(bestAt) && thread < bestThread) {
			bestTitle, bestAt, bestThread = title, thing.At, thread
		}
	}
	return bestTitle, nil
}

func validChatID(chatID string) bool {
	return formats.ValidChatID(chatID)
}

func conversationIDs(thread string) (string, string, error) {
	return formats.ConversationIDs(thread)
}

func conversationText(raw json.RawMessage) string {
	return formats.ConversationText(raw)
}

// Preserve a failed read's category even when the next auth-status call succeeds.
func conversationError(err error) error {
	code := ""
	switch adapter.KindOf(err) {
	case adapter.KindRateLimited:
		code = "rate_limited"
	case adapter.KindMissingPermission:
		code = "no_permission"
	case adapter.KindExpired, adapter.KindNotLoggedIn:
		code = "not_signed_in"
	}
	if code != "" {
		return &rpc.Error{Code: code, Message: err.Error()}
	}
	return err
}
