package extmgr

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/larkfamily"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

// Two kinds of message a model writes and the hub sends from the owner's own account outside the write gate and the
// assistant's audited sends, kept in the ledger here (#28305; docs/extensions/connectors.md "Sent as the user"): an
// Inbox reply with the default sender that sends a model's draft (a confirmed suggestion, a task's message card, a
// draft POST /draft handed the composer), and a mention channel's answer.

// sentMessageAction is a ledger row's action for a message sent to a chat outside the gate, the one the audited sends
// use (lark-cli recalls only rows of it, with the identity in the row's target).
const sentMessageAction = "message_send"

// inboxDraftSurface is the let_through surface of an Inbox reply sending d, as the assistant's audited sends of a
// chosen sender write it: d's own, a confirmed suggestion when it names none (an older manager) or one this build does
// not know.
func inboxDraftSurface(d *assistantwire.InboxDraftSent) string {
	if d.Surface.Known() {
		return string(d.Surface)
	}
	return string(assistantwire.InboxDraftSuggestion)
}

// sentRefStore says whether the ledger already has a row for a message id (db.HasSentAsUserMessage).
type sentRefStore interface {
	HasSentAsUserMessage(ctx context.Context, messageRef string, since time.Time) (bool, error)
}

type sentIntentStore interface {
	RecordSentAsUserIntent(ctx context.Context, s db.SentAsUser) (int64, bool, error)
}

type sentSettlementSeqStore interface {
	SetSentAsUserSettlementSeq(ctx context.Context, id int64, outcome, messageRef, action string, targetMerge map[string]string) (int64, bool, error)
}

type sentSettlementStore interface {
	SetSentAsUserSettlement(ctx context.Context, id int64, outcome, messageRef, action string, targetMerge map[string]string) error
}

type sentResultStore interface {
	SetSentAsUserResult(ctx context.Context, id int64, outcome, messageRef string) error
}

type sentOutcomeStore interface {
	SetSentAsUserOutcome(ctx context.Context, id int64, outcome string) error
}

var (
	_ sentRefStore           = (*db.DB)(nil)
	_ sentIntentStore        = (*db.DB)(nil)
	_ sentSettlementSeqStore = (*db.DB)(nil)
	_ sentSettlementStore    = (*db.DB)(nil)
	_ sentResultStore        = (*db.DB)(nil)
	_ sentOutcomeStore       = (*db.DB)(nil)
)

type inboxSendIntent struct {
	id   int64
	row  db.SentAsUser
	what string
}

func parseThreadAccountScope(thread string) string {
	// Generic "chat:<account>:<feed>" fallback for migrated multi-account threads.
	rest, ok := strings.CutPrefix(strings.TrimSpace(thread), "chat:")
	if !ok {
		return ""
	}
	acct, feed, hasSecond := strings.Cut(rest, ":")
	if !hasSecond || strings.TrimSpace(acct) == "" || strings.TrimSpace(feed) == "" {
		return ""
	}
	return shortValue(acct)
}

func (h *Manager) buildInboxSendRow(d *assistantwire.InboxDraftSent, source, identity, thread, accountScope string,
	targetKind connectorwire.TargetKind, replyTo string, replyInThread bool, sendID, inboxItemID string,
	eventID connectorwire.OutboundEventID, target map[string]string, text, outcome string) db.SentAsUser {
	authored := proto.SentAuthoredOwner
	originKind := connectorwire.SentOriginDesktop
	surface := "inbox_reply"
	if d != nil {
		authored = d.Authored
		if !authored.ByModel() {
			authored = proto.SentAuthoredModel
		}
		originKind = connectorwire.SentOriginInboxAgent
		surface = inboxDraftSurface(d)
	}
	where := map[string]string{}
	for k, v := range target {
		if v = shortValue(v); v != "" {
			where[k] = v
		}
	}
	if v := shortValue(thread); v != "" {
		where["thread"] = v
		if chat := larkfamily.Chat(v); chat != "" {
			where["chat"] = chat
		}
	}
	if v := shortValue(identity); v != "" {
		where["identity"] = v
	}
	acct := shortValue(accountScope)
	if acct == "" {
		acct = where["account_id"]
	}
	if acct == "" {
		acct = parseThreadAccountScope(thread)
	}
	if acct == "" {
		acct = "default"
	}
	where["account_scope"] = acct
	if targetKind.Valid() {
		where["target_kind"] = string(targetKind)
	}
	if v := shortValue(replyTo); v != "" {
		where["reply_to"] = v
	}
	if replyInThread {
		where["reply_in_thread"] = "true"
		if v := shortValue(replyTo); v != "" {
			where["thread_id"] = v
		}
	}
	origin := map[string]string{}
	if d != nil {
		machine := shortValue(string(d.MachineID))
		session := shortValue(string(d.SessionID))
		if machine != "" {
			origin["machine_id"] = machine
		}
		if session != "" {
			origin["session_id"] = session
		}
		if machine != "" && session != "" {
			origin["logical_conversation"] = machine + "/" + session
		} else if session != "" {
			origin["logical_conversation"] = session
		}
	}
	normEventID := outboundvoice.NormalizeOutboundEventID(string(eventID))
	if normEventID == "" {
		normEventID = outboundvoice.NewOutboundEventID()
	}
	through := map[string]any{
		"kind":              "user_direct",
		"surface":           surface,
		"outcome":           outcome,
		"outbound_event_id": normEventID,
		"boot_epoch":        outboundvoice.ProcessBootEpoch(),
	}
	if v := shortValue(sendID); v != "" {
		through["claim_key"] = "inbox:" + v
	}
	if v := shortValue(inboxItemID); v != "" {
		through["inbox_item_id"] = v
	}
	clean := cutRunes(cleanText(text), connector.SentTextMost)
	row := db.SentAsUser{
		At:              time.Now(),
		Connector:       source,
		Action:          sentMessageAction,
		Target:          mustJSON(where),
		Text:            clean,
		Summary:         cutRunes(oneLine(clean), sentSummaryMost),
		Origin:          mustJSON(origin),
		LetThrough:      mustJSON(through),
		OriginKind:      originKind,
		Authored:        authored,
		OutboundEventID: connectorwire.OutboundEventID(normEventID),
	}
	isBot := outboundvoice.IsBotIdentity(identity, &row)
	if d != nil && !isBot {
		kept := proto.ToneCardRef{ID: d.ToneCard, Version: d.ToneCardVersion}.Kept()
		row.ToneCard, row.ToneCardVersion = kept.ID, kept.Version
	}
	if isBot {
		row.ToneCard, row.ToneCardVersion = "", 0
	}
	nodeID := ""
	if d != nil {
		nodeID = string(d.MachineID)
	}
	prefixes, autolinks := connectorVisibleMeta(h, nil, "", source)
	outboundvoice.StampSentVoiceMetaWithMeta(&row, identity, originKind, nodeID, "", nil, "", prefixes, autolinks)
	if !isBot && row.Authored != proto.SentAuthoredOwner && row.LintHits != nil && len(row.LintHits.Observations) > 0 {
		h.logf("visiblewrite: %s", formatObservationsLog("sent_authored", row.Connector, row.Action, row.LintHits.Observations))
	}
	return row
}

// beginInboxSendFact records a write-ahead pending intent before an Inbox reply transport runs,
// unless the caller already recorded the attempt (preRecorded, e.g. automatic audited sends or
// watch auto-replies) or the operation is a document status-only move.
func (h *Manager) beginInboxSendFact(ctx context.Context, preRecorded bool, d *assistantwire.InboxDraftSent, source, identity, thread, accountScope string,
	targetKind connectorwire.TargetKind, replyTo string, replyInThread bool, sendID, inboxItemID string,
	eventID connectorwire.OutboundEventID, target map[string]string, text string) (inboxSendIntent, func()) {
	if preRecorded {
		return inboxSendIntent{}, func() {}
	}
	st, _ := h.store.(sentStore)
	if st == nil {
		return inboxSendIntent{}, func() {}
	}
	row := h.buildInboxSendRow(d, source, identity, thread, accountScope, targetKind, replyTo, replyInThread, sendID, inboxItemID, eventID, target, text, string(connectorwire.SendFactOutcomePending))
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var (
		id       int64
		existing bool
		err      error
	)
	if is, ok := h.store.(sentIntentStore); ok {
		id, existing, err = is.RecordSentAsUserIntent(writeCtx, row)
	} else {
		id, err = st.RecordSentAsUser(writeCtx, row)
	}
	if err != nil {
		h.logf("sent ledger: inbox reply through %s: %v", source, err)
		return inboxSendIntent{}, func() {}
	}
	if existing {
		// Already recorded by an upstream caller under the same outbound_event_id:
		// do not re-settle or double-notify from this layer.
		return inboxSendIntent{}, func() {}
	}
	row.ID = id
	return inboxSendIntent{id: id, row: row, what: "inbox reply through " + source}, outboundvoice.TrackInFlightSend(id)
}

// finishInboxSendFact settles a previously recorded write-ahead inbox send intent and emits an
// async non-blocking send fact notification once settled.
func (h *Manager) finishInboxSendFact(ctx context.Context, intent inboxSendIntent, release func(), messageRef string, sendErr error) {
	if intent.id <= 0 {
		if release != nil {
			release()
		}
		return
	}
	outcome := string(connectorwire.SendFactOutcomeSent)
	ref := proto.CleanMessageRef(messageRef)
	switch inboxSendOutcome(sendErr) {
	case sendDelivered:
	case sendUnknown:
		outcome = string(connectorwire.SendFactOutcomeOutcomeUnknown)
		ref = ""
	default:
		outcome = string(connectorwire.SendFactOutcomeRefused)
		ref = ""
	}
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var (
		settledSeq   int64
		transitioned = true
		saveErr      error
	)
	switch {
	case h.store == nil:
		saveErr = nil
	default:
		if ss, ok := h.store.(sentSettlementSeqStore); ok {
			settledSeq, transitioned, saveErr = ss.SetSentAsUserSettlementSeq(settleCtx, intent.id, outcome, ref, "", nil)
		} else if ss, ok := h.store.(sentSettlementStore); ok {
			saveErr = ss.SetSentAsUserSettlement(settleCtx, intent.id, outcome, ref, "", nil)
			settledSeq = intent.id
		} else if rs, ok := h.store.(sentResultStore); ok {
			saveErr = rs.SetSentAsUserResult(settleCtx, intent.id, outcome, ref)
			settledSeq = intent.id
		} else if os, ok := h.store.(sentOutcomeStore); ok {
			saveErr = os.SetSentAsUserOutcome(settleCtx, intent.id, outcome)
			settledSeq = intent.id
		}
	}
	if release != nil {
		release()
	}
	if saveErr != nil {
		h.logf("sent ledger: settle %s (%d): %v", intent.what, intent.id, saveErr)
		return
	}
	if !transitioned {
		return
	}
	row := intent.row
	row.MessageRef = ref
	row.SettledSeq = settledSeq
	row.LetThrough = updateLetThroughOutcome(row.LetThrough, outcome)
	h.notifySendFact(row, settledSeq)
}

func updateLetThroughOutcome(raw json.RawMessage, outcome string) json.RawMessage {
	m := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
		if m == nil {
			m = map[string]any{}
		}
	}
	m["outcome"] = outcome
	return mustJSON(m)
}

// recordInboxDraft records an already-attempted Inbox reply directly in tests or legacy callers.
func (h *Manager) recordInboxDraft(ctx context.Context, d *assistantwire.InboxDraftSent, source, identity, thread string,
	target map[string]string, text, messageRef string, sendErr error) {
	outcome := string(connectorwire.SendFactOutcomeSent)
	ref := proto.CleanMessageRef(messageRef)
	switch inboxSendOutcome(sendErr) {
	case sendDelivered:
	case sendUnknown:
		outcome = string(connectorwire.SendFactOutcomeOutcomeUnknown)
		ref = ""
	default:
		outcome = string(connectorwire.SendFactOutcomeRefused)
		ref = ""
	}
	row := h.buildInboxSendRow(d, source, identity, thread, "", "", "", false, "", "", "", target, text, outcome)
	row.MessageRef = ref
	h.writeSentRow(ctx, row, "inbox reply through "+source)
}

// recordMentionSent keeps what a mention channel sent (channel.KindMention: asked in someone else's chat, it answers
// as the owner, docs/extensions/channels.md): the assistant's answers only (channel.OutAnswer; the hub's own lines and
// notes are not a model's), once each. A piece the program sent again under the same ref answers the same message id,
// which the ledger then has already; a program that names no id gets a row for each send it reports.
func (h *Manager) recordMentionSent(ctx context.Context, pc extensionChannel, p channel.SendParams, out channel.SendResult, card proto.ToneCardRef) {
	if pc.item.Kind != channel.KindMention || p.Kind != channel.OutAnswer || strings.TrimSpace(p.Text) == "" {
		return
	}
	ref := proto.CleanMessageRef(out.MessageID)
	if refs, ok := h.store.(sentRefStore); ok && ref != "" {
		if seen, err := refs.HasSentAsUserMessage(ctx, ref, time.Now().Add(-time.Hour)); err != nil || seen {
			return
		}
	}
	source := pc.item.Connector
	if source == "" {
		source = pc.item.ID
	}
	where := map[string]string{
		"contribution": pc.item.ID,
		"identity":     string(connectorwire.OutboundIdentityUser),
	}
	if v := shortValue(p.ReplyTo); v != "" {
		where["reply_to"] = v
	}
	origin := map[string]string{}
	if pc.extension != nil {
		origin["extension"] = pc.extension.Record.ID
	}
	text := cutRunes(cleanText(p.Text), connector.SentTextMost)
	row := db.SentAsUser{At: time.Now(), Connector: source, Action: channel.InPlugin(channel.MSend), Target: mustJSON(where),
		Text: text, Summary: cutRunes(oneLine(text), sentSummaryMost), Origin: mustJSON(origin),
		LetThrough: mustJSON(map[string]string{"kind": string(channel.KindMention), "channel": pc.item.ID}),
		MessageRef: ref, OriginKind: connectorwire.SentOriginAPI, Authored: proto.SentAuthoredModel}
	kept := card.Kept() // the card the mention's message carried (#28985)
	row.ToneCard, row.ToneCardVersion = kept.ID, kept.Version
	h.writeSentRow(ctx, row, "mention channel "+pc.item.ID)
}

// writeSentRow writes row (its language detected from its text) and logs a failure, never the text: the send it
// records has happened and stands.
func (h *Manager) writeSentRow(ctx context.Context, row db.SentAsUser, what string) {
	st, _ := h.store.(sentStore)
	if st == nil {
		return
	}
	if strings.TrimSpace(row.Text) != "" {
		row.Lang = voicelint.DetectLanguage(row.Text)
		if row.Authored != proto.SentAuthoredOwner && !outboundvoice.IsBotIdentitySend(row) {
			prefixes, autolinks := connectorVisibleMeta(h, nil, "", row.Connector)
			row.LintHits = outboundvoice.AttachObservationsWithMeta(row.LintHits, row.Text, row.Connector, prefixes, autolinks)
			if row.LintHits != nil && len(row.LintHits.Observations) > 0 {
				h.logf("visiblewrite: %s", formatObservationsLog("sent_authored", row.Connector, row.Action, row.LintHits.Observations))
			}
		}
	}
	var eventID string
	row.LetThrough, eventID = outboundvoice.EnsureLetThroughEventID(row.LetThrough, string(row.OutboundEventID))
	row.OutboundEventID = connectorwire.OutboundEventID(eventID)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	id, err := st.RecordSentAsUser(ctx, row)
	if err != nil {
		h.logf("sent ledger: %s: %v", what, err)
		return
	}
	row.ID = id
	row.SettledSeq = id
	h.notifySendFact(row, id)
}
