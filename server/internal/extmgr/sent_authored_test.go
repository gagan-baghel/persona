package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// sentClaimStore is the ledger in memory with the sent_messages claims of the inbox's replies and the ledger's
// message-id lookup (db.HasSentAsUserMessage), as the database has them.
type sentClaimStore struct {
	*sentLedgerStore
	claims *a2SentStore
}

func newSentClaimStore() *sentClaimStore {
	return &sentClaimStore{sentLedgerStore: newSentLedgerStore(), claims: a2NewSentStore()}
}

func (s *sentClaimStore) ClaimSend(ctx context.Context, id, machine, session string) (string, error) {
	return s.claims.ClaimSend(ctx, id, machine, session)
}

func (s *sentClaimStore) SettleSend(ctx context.Context, id, state string) error {
	return s.claims.SettleSend(ctx, id, state)
}

func (s *sentClaimStore) HasSentAsUserMessage(_ context.Context, ref string, since time.Time) (bool, error) {
	for _, r := range s.all() {
		if r.MessageRef == ref && !r.At.Before(since) {
			return true, nil
		}
	}
	return false, nil
}

// refInboxConnector answers a reply with the message id it made, or the error it is given.
type refInboxConnector struct {
	groupingConnector
	mu      sync.Mutex
	replies []connector.InboxReply
	fail    error
}

func (c *refInboxConnector) ReplyRef(_ context.Context, r connector.InboxReply) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil {
		return "", c.fail
	}
	c.replies = append(c.replies, r)
	return "om_reply_" + string(rune('0'+len(c.replies))), nil
}

// Every Inbox reply with the default sender writes a durable send-fact row (write-ahead pending,
// settled post-transport) for both model drafts and manual owner-typed replies; document status-only
// moves and pre-recorded audited sends never double-write.
func TestInboxDraftReplyIsKeptInTheLedger(t *testing.T) {
	h := newTestManager(t)
	ctx := context.Background()
	st := newSentClaimStore()
	h.store = st
	var (
		notifiedMu sync.Mutex
		notified   []connectorwire.SentAsUser
	)
	notifiedCh := make(chan connectorwire.SentAsUser, 32)
	h.opts.OnSendFact = func(row connectorwire.SentAsUser, seq int64) {
		notifiedMu.Lock()
		row.SettledSeq = seq
		notified = append(notified, row)
		notifiedMu.Unlock()
		notifiedCh <- row
	}
	h.connectors = connector.NewRegistry(nil)
	c := &refInboxConnector{}
	_ = h.addConnector(c)
	m := &inboxMail{inboxOnlyMail: inboxOnlyMail{testMail(t)}, full: map[uint32]*mailwire.MailMessage{9: {MailSummary: mailwire.MailSummary{Subject: "Plans",
		MessageID: "<m9@example.com>", From: mailwire.Address{Name: "Example A", Email: "a@example.com"}, Date: "2026-12-01T03:00:00Z"}, Text: "When?"}}}
	h.mail = m
	inbox := func(method string, params any) (json.RawMessage, error) {
		raw, _ := json.Marshal(params)
		out, handled, err := h.AppCall(ctx, assistantwire.AppCall{AppID: assistantwire.AppInbox, Method: method, Params: raw})
		if !handled {
			t.Fatalf("%s is not the manager's", method)
		}
		return out, err
	}
	draft := &assistantwire.InboxDraftSent{Authored: proto.SentAuthoredModelEdited, ToneCard: "warm-brief", ToneCardVersion: 5, MachineID: "mac-1", SessionID: "s-1"}
	reply := func(sendID string, d *assistantwire.InboxDraftSent) (json.RawMessage, error) {
		return inbox(assistantwire.InboxReply, map[string]any{"source": "examplechat", "send_id": sendID, "draft": d,
			"reply": connector.InboxReply{Thread: "chat:feed-1", ItemID: "item-1", Text: "See you at four."}})
	}
	for range 2 {
		if _, err := reply("send-1", draft); err != nil {
			t.Fatal(err)
		}
	}
	rows := st.all()
	if len(rows) != 1 || len(c.replies) != 1 {
		t.Fatalf("one send, one row: %d rows, %d replies", len(rows), len(c.replies))
	}
	row := rows[0]
	if row.Connector != "examplechat" || row.Action != "message_send" || row.Text != "See you at four." || row.MessageRef != "om_reply_1" ||
		row.Authored != proto.SentAuthoredModelEdited || row.ToneCard != "warm-brief" || row.ToneCardVersion != 5 || row.OriginKind != connectorwire.SentOriginInboxAgent ||
		row.SettledSeq <= 0 || !row.OutboundEventID.Valid() {
		t.Fatalf("row %+v", row)
	}
	if o := objectOf(t, row.Origin); o["machine_id"] != "mac-1" || o["session_id"] != "s-1" || o["logical_conversation"] != "mac-1/s-1" {
		t.Errorf("origin %s", row.Origin)
	}
	if target := objectOf(t, row.Target); target["thread"] != "chat:feed-1" || target["chat"] != "feed-1" {
		t.Errorf("target %s", row.Target)
	}
	if lt := objectOf(t, row.LetThrough); lt["kind"] != "user_direct" || lt["surface"] != "inbox_suggestion" || lt["outcome"] != "sent" || lt["inbox_item_id"] != "item-1" {
		t.Errorf("let through %s", row.LetThrough)
	}

	// Manual owner-typed reply (no draft) is now recorded as owner-authored (SentAuthoredOwner, surface=inbox_reply).
	if _, err := reply("send-2", nil); err != nil || len(st.all()) != 2 {
		t.Fatalf("manual owner reply: %v, %d rows", err, len(st.all()))
	}
	ownerRow := st.all()[1]
	if ownerRow.Authored != proto.SentAuthoredOwner || ownerRow.OriginKind != connectorwire.SentOriginDesktop || ownerRow.SettledSeq <= row.SettledSeq {
		t.Fatalf("manual owner row: %+v", ownerRow)
	}
	if lt := objectOf(t, ownerRow.LetThrough); lt["kind"] != "user_direct" || lt["surface"] != "inbox_reply" || lt["outcome"] != "sent" {
		t.Errorf("manual owner let through %s", ownerRow.LetThrough)
	}

	// Pre-recorded audited sends (e.g. automatic connectorReply or watch_ack) MUST NOT double-write.
	if _, err := inbox(assistantwire.InboxReply, map[string]any{
		"source":            "examplechat",
		"send_id":           "send-pre-recorded",
		"pre_recorded":      true,
		"outbound_event_id": "obe_00000000000000000000000000000099",
		"reply":             connector.InboxReply{Thread: "chat:feed-1", Text: "Already recorded upstream."},
	}); err != nil || len(st.all()) != 2 {
		t.Fatalf("pre-recorded reply double-wrote: err=%v rows=%d", err, len(st.all()))
	}

	// Document status-only moves (empty text + Changes) MUST NOT write a send fact row.
	if _, err := inbox(assistantwire.InboxReply, map[string]any{
		"source":  "examplechat",
		"send_id": "send-doc-status",
		"reply":   connector.InboxReply{Thread: "doc:1", Changes: []connector.StatusChange{{Ref: "row1", Field: "status", Value: "done"}}},
	}); err != nil || len(st.all()) != 2 {
		t.Fatalf("doc status-only move wrote a row: err=%v rows=%d", err, len(st.all()))
	}

	// A refusal settles as outcome=refused (non-delivered), and its retry writes a new delivered row.
	c.fail = connector.ErrCannotReply
	if _, err := reply("send-3", draft); err == nil || len(st.all()) != 3 {
		t.Fatalf("a refused reply: %v, %d rows", err, len(st.all()))
	}
	if lt := objectOf(t, st.all()[2].LetThrough); lt["outcome"] != "refused" {
		t.Fatalf("refused reply outcome = %v, want refused", lt["outcome"])
	}
	c.fail = nil
	if _, err := reply("send-3", draft); err != nil || len(st.all()) != 4 {
		t.Fatalf("its retry: %v, %d rows", err, len(st.all()))
	}
	if lt := objectOf(t, st.all()[3].LetThrough); lt["outcome"] != "sent" {
		t.Fatalf("retry outcome = %v, want sent", lt["outcome"])
	}

	// One that may have gone out is settled as outcome_unknown.
	c.fail = context.DeadlineExceeded
	if _, err := reply("send-4", draft); err == nil {
		t.Fatal("an in-doubt reply reports its doubt")
	}
	if rows := st.all(); len(rows) != 5 || objectOf(t, rows[4].LetThrough)["outcome"] != "outcome_unknown" {
		t.Fatalf("an in-doubt reply: %+v", rows)
	}
	c.fail = nil

	// Both model-draft and manual owner-typed mail replies are recorded with account scope & outbound_event_id.
	mailEventID := outboundvoice.NewOutboundEventID()
	if _, err := inbox(assistantwire.InboxReplyMail, map[string]any{"account_id": "acc1", "uid": 9, "mailbox": "INBOX",
		"text": "Thursday works.", "send_id": "send-5", "draft": draft, "outbound_event_id": mailEventID, "inbox_item_id": "mail-item-5"}); err != nil {
		t.Fatal(err)
	}
	rows = st.all()
	if len(rows) != 6 || rows[5].Connector != "mail" || rows[5].Text != "Thursday works." || rows[5].Authored != proto.SentAuthoredModelEdited || string(rows[5].OutboundEventID) != mailEventID {
		t.Fatalf("a mail reply: %+v", rows)
	}
	if target := objectOf(t, rows[5].Target); target["account_id"] != "acc1" || target["account_scope"] != "acc1" || target["mailbox"] != "INBOX" || target["uid"] != "9" {
		t.Errorf("mail target %s", rows[5].Target)
	}
	if _, err := inbox(assistantwire.InboxReplyMail, map[string]any{"account_id": "acc2", "uid": 9, "mailbox": "INBOX",
		"text": "Owner manual mail reply.", "send_id": "send-5-owner", "chat": "mail_chat_9", "thread": "mail_thread_9"}); err != nil {
		t.Fatal(err)
	}
	rows = st.all()
	if len(rows) != 7 || rows[6].Connector != "mail" || rows[6].Authored != proto.SentAuthoredOwner || !rows[6].OutboundEventID.Valid() {
		t.Fatalf("manual owner mail reply: %+v", rows[6])
	}
	if target := objectOf(t, rows[6].Target); target["account_id"] != "acc2" || target["account_scope"] != "acc2" || target["mailbox"] != "INBOX" || target["uid"] != "9" ||
		target["chat"] != "mail_chat_9" || target["thread"] != "mail_thread_9" {
		t.Errorf("manual mail target %s", rows[6].Target)
	}

	// Default-sender reply with "chat:2:feed-99" fallback extracts account_scope="2" and stamps target_kind + thread_id.
	if _, err := inbox(assistantwire.InboxReply, map[string]any{
		"source":          "examplechat",
		"send_id":         "send-multi-acct",
		"target_kind":     connectorwire.TargetKindGroup,
		"reply_to":        "msg_root_7",
		"reply_in_thread": true,
		"reply":           connector.InboxReply{Thread: "chat:2:feed-99", ItemID: "item-99", Text: "Multi-account thread reply."},
	}); err != nil {
		t.Fatal(err)
	}
	rows = st.all()
	if target := objectOf(t, rows[len(rows)-1].Target); target["account_scope"] != "2" || target["target_kind"] != "group" ||
		target["reply_to"] != "msg_root_7" || target["reply_in_thread"] != "true" || target["thread_id"] != "msg_root_7" {
		t.Fatalf("multi-account default-sender target = %s", rows[len(rows)-1].Target)
	}

	// A task's message card and a draft POST /draft handed the composer are kept with their own surface; one this build
	// does not know is kept as a suggestion's.
	base := len(rows)
	for i, tc := range []struct{ surface, want string }{{"task_draft", "task_draft"}, {"inbox_draft", "inbox_draft"}, {"later_surface", "inbox_suggestion"}} {
		d := &assistantwire.InboxDraftSent{Authored: proto.SentAuthoredModel, Surface: assistantwire.InboxDraftSurface(tc.surface)}
		if _, err := reply("send-surface-"+tc.surface, d); err != nil {
			t.Fatal(err)
		}
		if rows = st.all(); len(rows) != base+1+i || objectOf(t, rows[base+i].LetThrough)["surface"] != tc.want || rows[base+i].Authored != proto.SentAuthoredModel {
			t.Fatalf("a %s draft: %+v", tc.surface, rows[len(rows)-1])
		}
	}

	// Async OnSendFact notifications were emitted post-settlement.
	select {
	case ev := <-notifiedCh:
		if ev.SettledSeq <= 0 {
			t.Fatalf("notified event missing settled_seq: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async OnSendFact notification")
	}
}

// lark-cli's reply as the bot IS recorded as a send fact with identity=bot while strictly keeping
// ALL im_bot voice/style/tone-card columns cleared via StampSentVoiceMetaWithMeta.
func TestInboxReplyAsLarkCLIBotIsRecordedWithVoiceIsolation(t *testing.T) {
	h := newTestManager(t)
	st := newSentClaimStore()
	h.store = st
	d := &assistantwire.InboxDraftSent{Authored: proto.SentAuthoredModel, ToneCard: "warm-brief", ToneCardVersion: 3}
	h.recordInboxDraft(context.Background(), d, "larkcli", "bot", "larkcli:chat:oc_abc", nil, "Hello from bot.", "om_bot_1", nil)
	rows := st.all()
	if len(rows) != 1 {
		t.Fatalf("bot reply not recorded: %+v", rows)
	}
	botRow := rows[0]
	if target := objectOf(t, botRow.Target); target["chat"] != "oc_abc" || target["identity"] != "bot" {
		t.Errorf("bot target %s", botRow.Target)
	}
	if botRow.VoiceTier != "" || botRow.PipelineVersion != "" || botRow.LintHits != nil || botRow.EditReason != "" || botRow.ToneCard != "" || botRow.ToneCardVersion != 0 {
		t.Fatalf("bot row leaked user-voice columns: tier=%q ver=%q lint=%+v edit=%q card=%q/%d",
			botRow.VoiceTier, botRow.PipelineVersion, botRow.LintHits, botRow.EditReason, botRow.ToneCard, botRow.ToneCardVersion)
	}

	// As the owner (user identity), voice pipeline version and tone card are preserved.
	dOwner := &assistantwire.InboxDraftSent{Authored: proto.SentAuthoredOwner, ToneCard: "warm-brief", ToneCardVersion: 3}
	h.recordInboxDraft(context.Background(), dOwner, "larkcli", "user", "larkcli:chat:oc_abc", nil, "Hello as user.", "om_user_1", nil)
	rows = st.all()
	if len(rows) != 2 || rows[1].Authored != proto.SentAuthoredModel || rows[1].ToneCard != "warm-brief" || rows[1].ToneCardVersion != 3 || rows[1].PipelineVersion == "" {
		t.Fatalf("user row %+v", rows[1])
	}
	if target := objectOf(t, rows[1].Target); target["chat"] != "oc_abc" || target["identity"] != "user" {
		t.Errorf("user target %s", rows[1].Target)
	}

	// Refused sends are recorded with outcome=refused (non-delivered).
	h.recordInboxDraft(context.Background(), dOwner, "larkcli", "user", "larkcli:chat:oc_abc", nil, "Refused.", "", errors.New("refused"))
	rows = st.all()
	if len(rows) != 3 || objectOf(t, rows[2].LetThrough)["outcome"] != "refused" {
		t.Fatalf("refused row %+v", rows)
	}
}

// A mention channel answers in someone else's chat as the owner: each answer it sent is a row of the model's, once,
// whatever the program is asked again, with the tone card the assistant says it was written with (#28985); its notes, a
// plain IM channel's answers and a failed send are not.
func TestMentionChannelAnswersAreKeptInTheLedger(t *testing.T) {
	root := shortTempDir(t)
	h := New(Options{Dir: root, Config: &Config{dir: root}})
	st := newSentClaimStore()
	h.store = st
	h.extensions = newExtensions(root, nil, func(string, ...any) {})
	manifest := &extension.Manifest{ManifestVersion: 1, ID: "example-mention", Name: "Example mention", Version: "1.0.0",
		Contributes: map[string]json.RawMessage{"channel": json.RawMessage(`[
			{"id":"example-agent","name":"Agent","kind":"mention","connector":"lark"},
			{"id":"example-im","name":"IM","kind":"im"}]`)}}
	if err := h.extensions.reg.AddHubJSON(manifest, nil, true); err != nil {
		t.Fatal(err)
	}
	var fail error
	h.channels.call = func(_ context.Context, _, method string, params, out any) error {
		if method != channel.MSend {
			return nil
		}
		if fail != nil {
			return fail
		}
		p := params.(channel.SendParams)
		*(out.(*channel.SendResult)) = channel.SendResult{MessageID: "om_" + strings.TrimPrefix(p.Ref, "r")}
		return nil
	}
	card := proto.ToneCardRef{ID: "tc_00000000000000d1", Version: 2}
	send := func(id, ref, kind string) { // as the assistant sends it (channels.send), with the card the answer was written with
		t.Helper()
		params, _ := json.Marshal(map[string]any{"channel": id, "ref": ref, "text": "Answered: " + ref, "kind": kind, "reply_to": "om_ask", "tone_card": card})
		_, _ = h.channelsCall(context.Background(), assistantwire.ChannelsSend, params)
	}
	send("example-agent", "r1", channel.OutAnswer)
	send("example-agent", "r1", channel.OutAnswer) // asked again: the same message
	send("example-agent", "r2", channel.OutNote)
	send("example-im", "r3", channel.OutAnswer)
	fail = errCannotSend
	send("example-agent", "r4", channel.OutAnswer)
	rows := st.all()
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	row := rows[0]
	if row.Connector != "lark" || row.Action != "channel.send" || row.Text != "Answered: r1" || row.MessageRef != "om_1" ||
		row.Authored != proto.SentAuthoredModel || row.ToneCard != "tc_00000000000000d1" || row.ToneCardVersion != 2 {
		t.Fatalf("row %+v", row)
	}
	if target := objectOf(t, row.Target); target["reply_to"] != "om_ask" || target["contribution"] != "example-agent" || target["channel"] != nil {
		t.Errorf("target %s", row.Target)
	}
	if lt := objectOf(t, row.LetThrough); lt["kind"] != "mention" || lt["channel"] != "example-agent" {
		t.Errorf("let through %s", row.LetThrough)
	}
	if o := objectOf(t, row.Origin); o["extension"] != "example-mention" {
		t.Errorf("origin %s", row.Origin)
	}
	fail, card = nil, proto.ToneCardRef{} // a mention whose message carried no card: none, version 0
	send("example-agent", "r5", channel.OutAnswer)
	if rows := st.all(); len(rows) != 2 || rows[1].MessageRef != "om_5" || rows[1].ToneCard != "" || rows[1].ToneCardVersion != 0 {
		t.Fatalf("no card: rows %+v", rows)
	}
}

// Every other writer says who wrote the text: a gated call and a node's gate the model (model_edited when the card
// the owner allowed it on was edited), an extension's sent.record its own word (model when it says nothing), refused
// when it is not one of the closed set or the tone card cannot be kept.
func TestSentRowsSayWhoWroteThem(t *testing.T) {
	if row := sentRow(connector.Sent{Connector: "github", Action: "github_comment", Text: "LGTM", Through: connector.LetThrough{Kind: connector.ThroughRule}}, nil); row.Authored != proto.SentAuthoredModel {
		t.Errorf("a gated call: %q", row.Authored)
	}

	h, st := larkSentManager(t)
	for _, s := range []proto.LarkSent{
		{Method: "POST", Path: "/conversations/oc_1/messages", Text: "Edited.", LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughCard, InteractionID: "ix_1", EditedFrom: "Draft."}},
		{Method: "POST", Path: "/conversations/oc_1/messages", Text: "Same.", LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughCard, InteractionID: "ix_2", EditedFrom: "Same."}},
		{Method: "POST", Path: "/conversations/oc_1/messages", Text: "By a rule.", LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughRule,
			Rule: &proto.LarkRule{Method: "POST", Path: "/conversations/*/messages", Action: connector.Allow}}},
	} {
		if _, err := h.RecordNodeSent(context.Background(), "box", larkSentParams(t, s, nil)); err != nil {
			t.Fatal(err)
		}
	}
	got := []proto.SentAuthored{}
	for _, r := range st.all() {
		got = append(got, r.Authored)
	}
	if want := []proto.SentAuthored{"model_edited", "model", "model"}; len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("a node's gate: %v, want %v", got, want)
	}

	h = newTestManager(t)
	led := newSentLedgerStore()
	h.store = led
	spec := sentExtensionSpec(t, h, "example-chat", `[{"id":"authorchat","name":"Author Chat","capabilities":["status"],"sends_as_user":true}]`)
	for _, params := range []string{
		`{"contribution":"authorchat","target":{"chat":"c1"},"text":"x"}`,
		`{"contribution":"authorchat","target":{"chat":"c1"},"text":"x","authored":"owner"}`,
		`{"contribution":"authorchat","target":{"chat":"c1"},"text":"x","authored":"model_edited","tone_card":"warm-brief"}`,
		`{"contribution":"authorchat","target":{"chat":"c1"},"text":"x","tone_card":"warm-brief","tone_card_version":4}`,
	} {
		if err := sentRecord(spec, params); err != nil {
			t.Fatal(err)
		}
	}
	rows := led.all()
	if len(rows) != 4 || rows[0].Authored != "model" || rows[1].Authored != "owner" || rows[2].Authored != "model_edited" ||
		rows[2].ToneCard != "warm-brief" || rows[2].ToneCardVersion != 0 || rows[0].ToneCard != "" || rows[3].ToneCard != "warm-brief" || rows[3].ToneCardVersion != 4 {
		t.Fatalf("sent.record: %+v", rows)
	}
	for what, params := range map[string]string{
		"an authorship outside the set": `{"contribution":"authorchat","target":{},"text":"x","authored":"assistant"}`,
		"an empty tone card":            `{"contribution":"authorchat","target":{},"text":"x","tone_card":" "}`,
		"a tone card too long":          `{"contribution":"authorchat","target":{},"text":"x","tone_card":"` + strings.Repeat("x", proto.ToneCardIDMost+1) + `"}`,
		"a version without its card":    `{"contribution":"authorchat","target":{},"text":"x","tone_card_version":2}`,
		"a version of 0":                `{"contribution":"authorchat","target":{},"text":"x","tone_card":"warm-brief","tone_card_version":0}`,
		"a version too high":            `{"contribution":"authorchat","target":{},"text":"x","tone_card":"warm-brief","tone_card_version":9007199254740992}`,
		"a version that is no integer":  `{"contribution":"authorchat","target":{},"text":"x","tone_card":"warm-brief","tone_card_version":1.5}`,
	} {
		wantRPCCode(t, what, sentRecord(spec, params), "invalid_params")
	}
	if len(led.all()) != 4 {
		t.Fatalf("refused, yet written: %+v", led.all())
	}
}
