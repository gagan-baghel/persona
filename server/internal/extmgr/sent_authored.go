package extmgr

import (
	"context"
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

var _ sentRefStore = (*db.DB)(nil)

// recordInboxDraft keeps an Inbox reply that sent a model's draft with the default sender (d,
// assistantwire.InboxDraftSent: nil for every other reply, which keeps no row, as before). It runs inside
// sendInboxOnce's claim once the send has an outcome: a send that went out, or may have (in doubt), gets its row; one
// the source refused (nothing went out) none, so its retry writes the only one; and a retry of a send that went out
// never runs it (sendInboxOnce answers already), so a send has at most one row. A lark-cli reply as the bot is not the
// owner's account and keeps none. The row is let through as a direct send from the draft's surface (user_direct,
// inboxDraftSurface), as the assistant's audited sends of a chosen sender are. A row that cannot be written is logged
// and the reply stands.
func (h *Manager) recordInboxDraft(ctx context.Context, d *assistantwire.InboxDraftSent, source, identity, thread string,
	target map[string]string, text, messageRef string, sendErr error) {
	outcome := "sent"
	switch inboxSendOutcome(sendErr) {
	case sendDelivered:
	case sendUnknown:
		outcome = "failed_or_unknown"
	default:
		return
	}
	if d == nil || source == larkfamily.ConnectorCLI && identity != string(connectorwire.OutboundIdentityUser) {
		return
	}
	authored := d.Authored
	if !authored.ByModel() {
		authored = proto.SentAuthoredModel // only a model's draft comes this way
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
	origin := map[string]string{}
	if v := shortValue(string(d.MachineID)); v != "" {
		origin["machine_id"] = v
	}
	if v := shortValue(string(d.SessionID)); v != "" {
		origin["session_id"] = v
	}
	text = cutRunes(cleanText(text), connector.SentTextMost)
	row := db.SentAsUser{At: time.Now(), Connector: source, Action: sentMessageAction, Target: mustJSON(where), Text: text,
		Summary: cutRunes(oneLine(text), sentSummaryMost), Origin: mustJSON(origin),
		LetThrough: mustJSON(map[string]string{"kind": "user_direct", "surface": inboxDraftSurface(d), "outcome": outcome}),
		MessageRef: proto.CleanMessageRef(messageRef), OriginKind: connectorwire.SentOriginInboxAgent, Authored: authored}
	kept := proto.ToneCardRef{ID: d.ToneCard, Version: d.ToneCardVersion}.Kept()
	row.ToneCard, row.ToneCardVersion = kept.ID, kept.Version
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
	row.LetThrough, _ = outboundvoice.EnsureLetThroughEventID(row.LetThrough, "")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := st.RecordSentAsUser(ctx, row); err != nil {
		h.logf("sent ledger: %s: %v", what, err)
	}
}
