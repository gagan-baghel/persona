package topics

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistant/conversationtopics/conversationtopicsadapt"
	"github.com/nwverse/persona/server/internal/assistant/topicsnapshot"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// conversationTopicsContextMaxBytes hard-caps the live <persona-context> topics section in UTF-8 bytes.
	conversationTopicsContextMaxBytes = 1024
	// conversationTopicsRecoveryMaxBytes caps the topics state entry injected only on RecoveryOnly compaction hooks.
	conversationTopicsRecoveryMaxBytes = 512
	// ContextTimeout bounds the fail-open DB read so slow storage never blocks turn feedback.
	ContextTimeout = 500 * time.Millisecond
)

type ContextStore interface {
	LogicalConversation(context.Context, string, string) (*db.LogicalConversation, error)
	AssistantConversationTopics(context.Context, db.AssistantConversationTopicKey) (*db.AssistantConversationTopicSnapshot, error)
}

func (s *Component) ReadPhysicalLogicalConversation(ctx context.Context, st ContextStore, machine, session string) (*db.LogicalConversation, error) {
	return conversationhistory.PhysicalConversation(ctx, st.LogicalConversation, s.host.PhysicalAliases(machine), session)
}

// conversationTopicsForContext loads the current logical conversation's durable topic board strictly within
// (machine, expectedSpace, logicalConversationID). It is read-only, bounded in latency, and fails open on any
// store unavailability or error without fabricating an empty state.
func (s *Component) conversationTopicsForContext(ctx context.Context, machine, session, expectedSpace string) (*db.AssistantConversationTopicSnapshot, string) {
	if machine == "" || !validSessionID(session) || s.host.IsGuest(ctx, machine, session) {
		return nil, ""
	}
	st, ok := s.host.Store().(ContextStore)
	if !ok {
		return nil, ""
	}
	readCtx, cancel := context.WithTimeout(ctx, ContextTimeout)
	defer cancel()

	c, err := s.ReadPhysicalLogicalConversation(readCtx, st, machine, session)
	if err != nil || c == nil {
		return nil, ""
	}
	if space, known := s.host.LogicalConversationSpace(readCtx, c); known && space != expectedSpace {
		return nil, ""
	}
	key, err := conversationtopicsadapt.Key(c.MachineID, expectedSpace, c.SessionID)
	if err != nil {
		return nil, ""
	}
	snap, err := st.AssistantConversationTopics(readCtx, db.AssistantConversationTopicKey{
		MachineID:             key.MachineID,
		Space:                 key.Space,
		LogicalConversationID: key.LogicalConversationID,
	})
	if err != nil {
		s.host.Logf("assistant: conversation topics context unavailable for %s: %v", textfmt.Short(session), err)
		return nil, ""
	}
	if snap == nil {
		return nil, ""
	}
	if snap.Board.LogicalConversationID != c.SessionID || snap.Board.Space != expectedSpace || !s.host.PhysicalSameMachine(snap.Board.MachineID, c.MachineID) {
		return nil, ""
	}
	return snap, c.SessionID
}

// Section renders the current conversation's bounded <persona-context> topics section, or "" when
// the setting is off, no active topics exist or the store is unavailable. Off reads nothing from the topic store.
func (c *Component) Section(ctx context.Context, machine, session, expectedSpace string) string {
	if !c.host.ContextOn(ctx) {
		return ""
	}
	snap, _ := c.conversationTopicsForContext(ctx, machine, session, expectedSpace)
	if snap == nil {
		return ""
	}
	return topicsnapshot.Fit(snap, answerlang.Of(c.host.Hello(ctx).Locale), conversationTopicsContextMaxBytes)
}

// RecoveryEntry renders a compact [state | conversation/<id>/topics] entry for RecoveryOnly
// mid-turn compaction hooks (where no live <persona-context> snapshot accompanies the hook). Normal post-compaction
// turns receive the live topics section directly via Context and omit this entry to avoid duplication.
func (c *Component) RecoveryEntry(ctx context.Context, p assistantwire.ContextParams) (prompts.RecoveryEntry, bool) {
	if !c.host.ContextOn(ctx) || p.MachineID == "" || !validSessionID(p.SessionID) || c.host.IsGuest(ctx, p.MachineID, p.SessionID) || c.host.IsBackgroundSession(ctx, p.SessionID) {
		return prompts.RecoveryEntry{}, false
	}
	expectedSpace, ok := c.host.RecoverySpace(ctx, p)
	if !ok {
		return prompts.RecoveryEntry{}, false
	}
	snap, logicalID := c.conversationTopicsForContext(ctx, p.MachineID, p.SessionID, expectedSpace)
	if snap == nil || logicalID == "" {
		return prompts.RecoveryEntry{}, false
	}
	text := topicsnapshot.Fit(snap, answerlang.Of(c.host.Hello(ctx).Locale), conversationTopicsRecoveryMaxBytes)
	if text == "" {
		return prompts.RecoveryEntry{}, false
	}
	return prompts.RecoveryEntry{
		Source: "conversation/" + logicalID + "/topics",
		Text:   text,
	}, true
}
