package outboundvoice

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAuthoredBy(t *testing.T) {
	const (
		model  = proto.SentAuthoredModel
		edited = proto.SentAuthoredModelEdited
		owner  = proto.SentAuthoredOwner
	)
	for _, c := range []struct {
		name, kind, surface, draft, sent string
		want                             proto.SentAuthored
	}{
		{"the composer", "user_direct", SurfaceComposer, "", "typed", owner},
		{"the Inbox reply box", "user_direct", SurfaceInboxReply, "", "typed", owner},
		{"a suggestion confirmed as it was", "user_direct", "inbox_suggestion", "See you at 3.", "See you at 3.\r\n", model},
		{"a suggestion the owner changed", "user_direct", "inbox_suggestion", "See you at 3.", "See you at 4.", edited},
		{"a message card", "user_direct", "task_draft", "", "From the card.", model},
		{"a card allowed as it was", "card", "", "", "Approved.", model},
		{"a card edited before it was allowed", "card", "", "Draft one.", "Draft two.", edited},
		{"a standing authorization", "standing_authorization", "", "", "Automatic.", model},
		{"a composer surface on another kind", "card", SurfaceComposer, "", "Approved.", model},
	} {
		if got := AuthoredBy(c.kind, c.surface, c.draft, c.sent); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if DraftEdited("  \n", "anything") || !DraftEdited("a", "b") || DraftEdited("a\r\nb", "a\nb ") {
		t.Fatal("DraftEdited")
	}
}

// A row written before authored existed is read by how it was let through; a row's own word wins, a newer peer's
// value included (it is not the model's to this side).
func TestLedgerAuthored(t *testing.T) {
	row := func(through string, text string, authored proto.SentAuthored) connectorwire.SentAsUser {
		return connectorwire.SentAsUser{LetThrough: json.RawMessage(through), Text: text, Authored: authored}
	}
	for _, c := range []struct {
		name string
		row  connectorwire.SentAsUser
		want proto.SentAuthored
	}{
		{"a composer row", row(`{"kind":"user_direct","surface":"composer","outcome":"sent"}`, "hi", ""), proto.SentAuthoredOwner},
		{"an Inbox reply row", row(`{"kind":"user_direct","surface":"inbox_reply"}`, "hi", ""), proto.SentAuthoredOwner},
		{"a suggestion row", row(`{"kind":"user_direct","surface":"inbox_suggestion"}`, "hi", ""), proto.SentAuthoredModel},
		{"an edited card row", row(`{"kind":"card","edited_from":"draft"}`, "final", ""), proto.SentAuthoredModelEdited},
		{"a gated rule row", row(`{"kind":"rule"}`, "hi", ""), proto.SentAuthoredModel},
		{"a row with no let_through", row(``, "hi", ""), proto.SentAuthoredModel},
		{"the row's own word", row(`{"kind":"user_direct","surface":"composer"}`, "hi", proto.SentAuthoredModel), proto.SentAuthoredModel},
		{"a newer peer's word", row(`{"kind":"rule"}`, "hi", "someone_new"), "someone_new"},
	} {
		if got := LedgerAuthored(c.row); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStampSentAuthorshipAndInboxDraft(t *testing.T) {
	if HandedDraftSent("", "typed", "typed") != "" || HandedDraftSent("Draft.", "Draft.", "Draft, audited.") != "Draft, audited." ||
		HandedDraftSent("Draft.", "Draft, edited.", "x") != "Draft." {
		t.Fatal("HandedDraftSent")
	}
	var r connectorwire.SentAsUser
	StampSentAuthorship(&r, "user", "card", "", "final", proto.ToneCardRef{ID: "warm-brief", Version: 2}, "", "draft")
	if r.Authored != proto.SentAuthoredModelEdited || r.ToneCard != "warm-brief" || r.ToneCardVersion != 2 {
		t.Fatalf("the owner's account: %+v", r)
	}
	bot := connectorwire.SentAsUser{Connector: "larkcli", Target: json.RawMessage(`{"identity":"bot"}`)}
	StampSentAuthorship(&bot, "bot", "standing_authorization", "", "auto", proto.ToneCardRef{ID: "warm-brief", Version: 2})
	if bot.Authored != proto.SentAuthoredModel || bot.ToneCard != "" || bot.ToneCardVersion != 0 {
		t.Fatalf("a bot's send keeps who wrote it but no tone card: %+v", bot)
	}
	StampSentAuthorship(&r, "user", "card", "", "final", proto.ToneCardRef{ID: " not kept", Version: 2})
	if r.Authored != proto.SentAuthoredModel || r.ToneCard != "" || r.ToneCardVersion != 0 {
		t.Fatalf("an id the ledger cannot keep is dropped, with its version: %+v", r)
	}
	StampSentAuthorship(nil, "user", "card", "", "", proto.ToneCardRef{})

	d := InboxDraftSent(assistantwire.InboxDraftSuggestion, "See you at 3.", "See you at 4.", proto.ToneCardRef{ID: "warm-brief", Version: 4}, &assistantwire.SessionRef{MachineID: "mac-1", SessionID: "s-1"})
	if d.Authored != proto.SentAuthoredModelEdited || d.ToneCard != "warm-brief" || d.ToneCardVersion != 4 || d.MachineID != "mac-1" || d.SessionID != "s-1" {
		t.Fatalf("an edited draft: %+v", d)
	}
	if d := InboxDraftSent(assistantwire.InboxDraftTaskCard, "Same.", "Same.", proto.ToneCardRef{}, nil); d.Authored != proto.SentAuthoredModel || d.Surface != assistantwire.InboxDraftTaskCard || d.ToneCard != "" || d.ToneCardVersion != 0 || d.MachineID != "" {
		t.Fatalf("a draft sent as it was: %+v", d)
	}
	if EditedDraft("Draft.", "Draft.\n") != "" || EditedDraft("Draft.", "Changed.") != "Draft." || EditedDraft("", "Typed.") != "" {
		t.Fatal("EditedDraft")
	}
}

// A draft POST /draft handed the composer is the model's when the owner sends it as it was or edited and kept at least
// half of it, and the owner's when they wrote their own instead, or something too short to tell; the item keeps the
// last few, once each (#28305).
func TestHandedDrafts(t *testing.T) {
	drafts := HandDraft(nil, "  Thanks, I will send the report by Friday.  ")
	drafts = HandDraft(drafts, "Sounds good, see you on Monday.")
	drafts = HandDraft(drafts, "Thanks, I will send the report by Friday.") // again: now the latest, kept once
	drafts = HandDraft(HandDraft(drafts, "One."), "Two.")
	if len(drafts) != HandedDraftsMost || drafts[0] != "Thanks, I will send the report by Friday." || drafts[2] != "Two." || len(HandDraft(drafts, " ")) != HandedDraftsMost {
		t.Fatalf("kept %q", drafts)
	}
	for _, c := range []struct {
		sent, want string
		ok         bool
	}{
		{"Thanks, I will send the report by Friday.\n", "Thanks, I will send the report by Friday.", true},
		{"Thanks! I'll send the report by Friday morning.", "Thanks, I will send the report by Friday.", true},
		{"Can we talk about this tomorrow instead?", "", false},
		{"Two.", "", false}, // the draft as it was, but too short to tell from the owner's own
		{"", "", false},
	} {
		if got := MadeFrom(ReplyBoxDrafts("", nil, proto.ToneCardRef{}, drafts, nil), c.sent); got.Text() != c.want || (got.surface == assistantwire.InboxDraftOnDemand) != c.ok {
			t.Errorf("%q: got %+v, want %q %v", c.sent, got, c.want, c.ok)
		}
	}
	if got := MadeFrom(nil, "anything"); got != (ModelDraft{}) {
		t.Errorf("a draft found with none handed: %+v", got)
	}
	// On a surface the owner types on, a handed draft makes the send the model's; without one it is the owner's.
	if AuthoredBy("user_direct", SurfaceInboxReply, "", "Typed.") != proto.SentAuthoredOwner ||
		AuthoredBy("user_direct", SurfaceInboxReply, "Draft.", "Draft.") != proto.SentAuthoredModel ||
		AuthoredBy("user_direct", SurfaceInboxReply, "Draft.", "Draft, edited.") != proto.SentAuthoredModelEdited {
		t.Fatal("AuthoredBy with a handed draft")
	}
	box := ReplyBoxDrafts("", nil, proto.ToneCardRef{}, drafts, nil)
	if d := ReplyDraft(true, "From the card.", nil, "From the card, edited."); d.Sent() == nil || d.Sent().Surface != assistantwire.InboxDraftTaskCard ||
		d.Sent().Authored != proto.SentAuthoredModelEdited || d.Text() != "From the card." ||
		ReplyDraft(true, " ", box, "Two.") != nil || ReplyDraft(false, "", box, "Something else entirely.") != nil {
		t.Fatal("ReplyDraft: a card's")
	}
	if d := ReplyDraft(false, "", box, "Thanks, I will send the report by Friday."); d.Sent() == nil || d.Sent().Surface != assistantwire.InboxDraftOnDemand || d.Sent().Authored != proto.SentAuthoredModel {
		t.Fatalf("ReplyDraft: a handed one: %+v", d.Sent())
	}
	var none *SentDraft
	if none.Sent() != nil || none.Text() != "" {
		t.Fatal("a nil SentDraft is none")
	}
	var r connectorwire.SentAsUser
	if StampSentAuthorship(&r, "user", "user_direct", SurfaceInboxReply, "Draft.", proto.ToneCardRef{}, "", "Draft."); r.Authored != proto.SentAuthoredModel {
		t.Fatalf("the first draft given counts: %+v", r)
	}
}

// The item's reply suggestion is a draft the reply box was handed, as POST /draft's are (#28305): a plain reply that
// sends one as it was, or edited keeping half of it, is the model's (the suggestion's by the conversation that wrote
// it); a draft sent as it was is that one, before a newer draft it only resembles; anything else is the owner's.
func TestReplyBoxDrafts(t *testing.T) {
	author := &assistantwire.SessionRef{MachineID: "mac", SessionID: "inbox-1"}
	suggestion := "Thanks for the report, I will send the updated invoice tomorrow morning."
	box := ReplyBoxDrafts(suggestion, author, proto.ToneCardRef{}, []string{"Thanks for the report, I will send the updated invoice tomorrow.", "Sounds good, see you at the Monday meeting."}, nil)
	if len(box) != 3 || box[0].surface != assistantwire.InboxDraftSuggestion || box[2].surface != assistantwire.InboxDraftOnDemand ||
		len(ReplyBoxDrafts(" ", author, proto.ToneCardRef{}, nil, nil)) != 0 {
		t.Fatalf("box %+v", box)
	}
	for _, c := range []struct {
		sent     string
		surface  assistantwire.InboxDraftSurface
		authored proto.SentAuthored
	}{
		{suggestion, assistantwire.InboxDraftSuggestion, proto.SentAuthoredModel},
		{"Sounds good, see you at the Monday meeting.\n", assistantwire.InboxDraftOnDemand, proto.SentAuthoredModel},
		{"Sounds good! See you at Monday's meeting.", assistantwire.InboxDraftOnDemand, proto.SentAuthoredModelEdited},
		{"I'll look at it after lunch.", "", ""},
	} {
		d := ReplyDraft(false, "", box, c.sent)
		if got := d.Sent(); c.surface == "" && got != nil || c.surface != "" && (got == nil || got.Surface != c.surface || got.Authored != c.authored) {
			t.Errorf("%q: %+v", c.sent, got)
		}
	}
	// An edited suggestion with no draft beside it is the suggestion's, by its author.
	d := ReplyDraft(false, "", box[:1], "Thanks for the report! I'll send the updated invoice tomorrow.")
	if got := d.Sent(); got == nil || got.Surface != assistantwire.InboxDraftSuggestion || got.Authored != proto.SentAuthoredModelEdited ||
		got.SessionID != "inbox-1" || d.Text() != suggestion {
		t.Fatalf("an edited suggestion: %+v", got)
	}
}

// Text alone never makes the owner's own words the model's (#28305): a short reply, a repeated acknowledgement or an
// answer that only shares a quoted message with a draft is the owner's, even sent as the draft was, since a line taken
// for the model's is left out of the owner's words. A long draft, as it was or edited, still is the model's, quoted or
// not.
func TestMadeFromNeedsEvidence(t *testing.T) {
	quote := "> On Friday the invoice for the November work was sent to the old address, and the date on it was wrong.\n> Could you check?\n\n"
	// The history a mail app writes under a reply without ">": after an attribution line (one the app wrapped onto two
	// lines too), or under an Outlook-style header block, in English and in Chinese.
	original := "The invoice for the November work was sent to the old address, and the date on it was wrong. Could you check it and send it again?"
	wrote := "\n\nOn Mon, Dec 7, 2026 at 9:00 AM Billing <billing@example.com> wrote:\n" + original
	wrapped := "\n\nOn Mon, Dec 7, 2026 at 9:00 AM Billing <\nbilling@example.com> wrote:\n" + original
	outlook := "\n\nFrom: Billing <billing@example.com>\nSent: Monday, December 7, 2026 9:00 AM\nTo: Owner <me@example.com>\nSubject: November invoice\n\n" + original
	// i18n-ignore: a Chinese mail app's header block and the message under it
	chinese := "\n\n发件人：财务部 <billing@example.com>\n发送时间：2026年12月7日 9:00\n收件人：me@example.com\n主题：十一月发票\n\n十一月的发票寄到了旧地址，上面的日期也写错了。请核对一下再重新寄一次，谢谢。"
	answer, other := "I will send the invoice and confirm the date tomorrow.", "Please wait for my approval before sending anything; Friday is better."
	// i18n-ignore: two different answers in Chinese
	answerZH, otherZH := "我明天上午把更新后的发票发给你，并确认一下日期。", "先别寄任何东西，等我批准；周五更合适。"
	for _, c := range []struct{ suggestion, sent string }{
		{"OK", "Okay"},
		{"OK", "OK"},
		{"好的", "好的呀"}, // i18n-ignore: an owner's short reply
		{"收到", "收到啦"}, // i18n-ignore: an owner's short reply
		{"Thanks", "Thank you"},
		{"Thanks, will do.", "Thanks, will do."},
		{"哈哈哈", "哈哈"},      // i18n-ignore: an owner's laugh
		{"谢谢谢谢谢谢", "谢谢谢谢"}, // i18n-ignore: a repeated thanks
		{"Got it, thanks a lot!", "Thanks a lot, got it!"},
		{quote + "I will send the invoice and confirm the date tomorrow.", quote + "Please wait for my approval before sending anything; Friday is better."},
		{"I will send the invoice and confirm the date tomorrow.\n\n---------- Forwarded message ----------\nFrom: billing@example.com\nThe invoice for November is attached; the total is due on the 15th of December.",
			"Do not pay it yet.\n\n---------- Forwarded message ----------\nFrom: billing@example.com\nThe invoice for November is attached; the total is due on the 15th of December."},
		{answer + wrote, other + wrote},
		{answer + wrapped, other + wrapped},
		{answer + outlook, other + outlook},
		{answerZH + chinese, otherZH + chinese},
		{answer + outlook, outlook[2:] + "\n\n" + other}, // the owner's answer under the history is cut with it: a miss, never a mark
	} {
		if d := ReplyDraft(false, "", ReplyBoxDrafts(c.suggestion, nil, proto.ToneCardRef{}, nil, nil), c.sent); d != nil {
			t.Errorf("%q sent for the suggestion %q was taken for the model's: %+v", c.sent, c.suggestion, d.Sent())
		}
	}
	for _, c := range []struct {
		suggestion, sent string
		authored         proto.SentAuthored
	}{
		{"I will send the invoice and confirm the date tomorrow.", "I will send the invoice and confirm the date tomorrow.", proto.SentAuthoredModel},
		{"I will send the invoice and confirm the date tomorrow.", "I'll send the invoice and confirm the date tomorrow morning.", proto.SentAuthoredModelEdited},
		{quote + "I will send the invoice and confirm the date tomorrow.", quote + "I will send the invoice and confirm the date on Monday.", proto.SentAuthoredModelEdited},
		{"我明天上午把更新后的发票发给你，并确认一下日期。", "我明天上午把更新后的发票发给你，再确认日期。", proto.SentAuthoredModelEdited}, // i18n-ignore: an edited draft
		{answer + wrote, answer + wrote, proto.SentAuthoredModel},
		{answer + wrote, "I'll send the invoice and confirm the date tomorrow morning." + wrote, proto.SentAuthoredModelEdited},
		{answer + wrapped, "I'll send the invoice and confirm the date tomorrow morning." + wrapped, proto.SentAuthoredModelEdited},
		{answer + outlook, "I'll send the invoice and confirm the date tomorrow morning." + outlook, proto.SentAuthoredModelEdited},
		{answerZH + chinese, "我明天上午把更新后的发票发给你，再确认日期。" + chinese, proto.SentAuthoredModelEdited}, // i18n-ignore: an edited draft
	} {
		d := ReplyDraft(false, "", ReplyBoxDrafts(c.suggestion, nil, proto.ToneCardRef{}, nil, nil), c.sent)
		if got := d.Sent(); got == nil || got.Surface != assistantwire.InboxDraftSuggestion || got.Authored != c.authored {
			t.Errorf("%q sent for the suggestion %q: %+v, want %s", c.sent, c.suggestion, got, c.authored)
		}
	}
	for in, want := range map[string]string{
		"Yes, please.\r\n\r\nOn Mon, Dec 7, 2026 at 9:00 AM Billing <billing@example.com> wrote:\r\n> The invoice is attached.": "Yes, please.",
		"Yes, please." + wrote:   "Yes, please.",
		"Yes, please." + wrapped: "Yes, please.",
		"Yes, please." + outlook: "Yes, please.",
		"好的。" + chinese:          "好的。", // i18n-ignore: an owner's reply over a Chinese header block
		// A From line that opens no header block is the owner's own words.
		"From: the team's side, this is fine.\nTo be safe, send it on Friday.": "From: the team's side, this is fine.\nTo be safe, send it on Friday.",
		"From: me\n\nThanks, that works.":                                      "From: me\n\nThanks, that works.",
	} {
		if got := ownWords(in); got != want {
			t.Errorf("ownWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// The ledger keeps every tone card the core makes (#28422): a card's id as tonecards makes one, the longest id the
// extension schema's StyleCardID allows, and a version up to the bound of the core's revisions.
func TestLedgerKeepsCoreToneCards(t *testing.T) {
	core := proto.ToneCardRef{ID: proto.ToneCardID(assistantwire.ToneCardID("tc_0123456789abcdef")),
		Version: proto.ToneCardVersion(assistantwire.ToneCardVersion(assistantwire.ToneRevisionMost))}
	if core.Kept() != core || proto.ToneCardIDMost != 64 || !proto.ToneCardID(strings.Repeat("c", 64)).Valid() ||
		proto.ToneCardVersionMost != assistantwire.ToneRevisionMost {
		t.Fatalf("a core tone card is not kept as it is: %+v", core.Kept())
	}
}

// A model's draft carries the tone card it was written with to the ledger (#28985): the reply suggestion's, each handed
// draft's by its text, a message card's when it is still the suggestion's text, and none for a draft written with none
// or the owner's own words. A card is kept as the ledger keeps it, and a resolution with no block names none.
func TestDraftsCarryTheirToneCards(t *testing.T) {
	sug := proto.ToneCardRef{ID: "tc_00000000000000b1", Version: 4}
	first, second := proto.ToneCardRef{ID: "tc_00000000000000b2", Version: 1}, proto.ToneCardRef{ID: "tc_00000000000000b3"}
	report, monday := "Thanks for the report, I will send the updated invoice tomorrow.", "Sounds good, see you at the Monday meeting."
	drafts, cards := HandDraftWith(nil, nil, report, first)
	drafts, cards = HandDraftWith(drafts, cards, "Thanks, will do.", proto.ToneCardRef{})
	drafts, cards = HandDraftWith(drafts, cards, " "+monday+" ", second)
	if len(drafts) != 3 || len(cards) != 2 || cards.of(report) != first || cards.of(monday) != second || cards.of("Thanks, will do.") != (proto.ToneCardRef{}) {
		t.Fatalf("handed %q %+v", drafts, cards)
	}
	// Handed again with another card: the latest's card; pushed out: its card goes with it; an empty text changes nothing.
	drafts, cards = HandDraftWith(drafts, cards, report, second)
	drafts, cards = HandDraftWith(drafts, cards, "One more.", proto.ToneCardRef{ID: " padded"}) // one the ledger cannot keep
	drafts, cards = HandDraftWith(drafts, cards, "Last one.", proto.ToneCardRef{})              // monday's goes
	if cards.of(report) != second || cards.of(monday) != (proto.ToneCardRef{}) || len(cards) != 1 {
		t.Fatalf("again and pushed out: %q %+v", drafts, cards)
	}
	if d, c := HandDraftWith(drafts, cards, " ", sug); len(d) != 3 || len(c) != 1 {
		t.Fatalf("an empty text: %q %+v", d, c)
	}
	// A list an older manager changed (it keeps no cards) never pairs a card with another draft.
	if (HandedCards{{Sum: draftSum(report), Card: first}}).of(monday) != (proto.ToneCardRef{}) {
		t.Fatal("a card paired with another draft")
	}

	box := ReplyBoxDrafts("Thanks for the report, I will send the corrected invoice on Monday morning.", nil, sug, drafts, cards)
	for _, c := range []struct {
		sent string
		want proto.ToneCardRef
	}{
		{"Thanks for the report, I will send the corrected invoice on Monday morning.", sug},
		{"Thanks for the report! I'll send the updated invoice tomorrow, promise.", second},
		{"I'll look at it after lunch, then decide.", proto.ToneCardRef{}},
	} {
		got := ReplyDraft(false, "", box, c.sent)
		if got.Card() != c.want || got.Sent() != nil && (got.Sent().ToneCard != c.want.ID || got.Sent().ToneCardVersion != c.want.Version) {
			t.Errorf("%q: card %+v, sent %+v", c.sent, got.Card(), got.Sent())
		}
	}
	// A message card's draft is the suggestion as the twin wrote it: its card while the text is the same, none after.
	if d := ReplyDraft(true, " Thanks for the report, I will send the corrected invoice on Monday morning.", box, "Edited."); d.Card() != sug || d.Sent().ToneCard != sug.ID || d.Sent().ToneCardVersion != sug.Version {
		t.Fatalf("a message card's: %+v", d.Sent())
	}
	if d := ReplyDraft(true, "Another draft altogether, from an older suggestion.", box, "Sent."); d.Card() != (proto.ToneCardRef{}) || d.Sent().ToneCard != "" || d.Sent().ToneCardVersion != 0 {
		t.Fatalf("a message card's that is no longer the suggestion: %+v", d.Sent())
	}
	if ToneCardOf(assistantwire.ToneResolution{Card: &assistantwire.ToneCard{ID: "tc_00000000000000b1", Version: 4}, Block: "<tone-card>"}) != sug ||
		ToneCardOf(assistantwire.ToneResolution{Card: &assistantwire.ToneCard{ID: "tc_00000000000000b1"}}) != (proto.ToneCardRef{}) ||
		ToneCardOf(assistantwire.ToneResolution{Block: "x"}) != (proto.ToneCardRef{}) {
		t.Fatal("ToneCardOf")
	}
}

// StampSentAuthorship attaches anonymous entity-ID observations when a user_direct + inbox_reply send turns out to
// have been made from a handed model draft (so StampSentVoiceMeta ran while LedgerAuthored still saw owner), keeps
// owner-typed and bot-identity sends isolated, and is idempotent when observations are already present (#31751).
func TestStampSentAuthorshipEntityObservations(t *testing.T) {
	t.Run("user_direct_inbox_reply_handed_model_draft_attaches_observations", func(t *testing.T) {
		draft := "Please check ticket 501410382 and MR 256 before rollout."
		row := connectorwire.SentAsUser{
			Connector:  "extim",
			Text:       draft,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply"}`),
		}
		// Simulate StampSentVoiceMeta running first before authorship knows about the handed model draft.
		StampSentVoiceMeta(&row, "user", connectorwire.SentOriginDesktop, "node-1", connectorwire.VoiceTierA, nil, "")
		if row.LintHits != nil {
			t.Fatalf("expected nil LintHits while LedgerAuthored still reports owner, got %+v", row.LintHits)
		}

		// Now StampSentAuthorship flips Authored to model and attaches entity observations.
		StampSentAuthorship(&row, "user", "user_direct", SurfaceInboxReply, draft, proto.ToneCardRef{}, draft)
		if row.Authored != proto.SentAuthoredModel {
			t.Fatalf("Authored = %q, want model", row.Authored)
		}
		if row.LintHits == nil || len(row.LintHits.Observations) != 2 {
			t.Fatalf("expected 2 observation codes attached, got %+v", row.LintHits)
		}
		if row.LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			row.LintHits.Observations[1].Code != proto.VoiceLintObservationCodeBAREMRREF {
			t.Fatalf("unexpected observations: %+v", row.LintHits.Observations)
		}
	})

	t.Run("user_direct_inbox_reply_edited_model_draft_preserves_existing_lint_meta", func(t *testing.T) {
		draft := "Original draft without IDs."
		sent := "Updated: check ticket 501410382 now."
		row := connectorwire.SentAsUser{
			Connector:  "extim",
			Text:       sent,
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply"}`),
			LintHits: &proto.VoiceLintReport{
				Lang:      proto.VoiceLintLangEn,
				SoftHints: []proto.VoiceLintSoftHint{{Code: "SOFT_TEST"}},
			},
		}
		StampSentAuthorship(&row, "user", "user_direct", SurfaceInboxReply, sent, proto.ToneCardRef{}, draft)
		if row.Authored != proto.SentAuthoredModelEdited {
			t.Fatalf("Authored = %q, want model_edited", row.Authored)
		}
		if row.LintHits == nil || len(row.LintHits.SoftHints) != 1 || len(row.LintHits.Observations) != 1 ||
			row.LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("expected preserved SoftHints + attached observation, got %+v", row.LintHits)
		}
	})

	t.Run("user_direct_inbox_reply_clean_model_draft_keeps_lint_hits_nil", func(t *testing.T) {
		draft := "Sounds good, I will review the release notes shortly."
		row := connectorwire.SentAsUser{Connector: "extim", Text: draft}
		StampSentAuthorship(&row, "user", "user_direct", SurfaceInboxReply, draft, proto.ToneCardRef{}, draft)
		if row.Authored != proto.SentAuthoredModel || row.LintHits != nil {
			t.Fatalf("clean model draft must leave LintHits nil: authored=%q hits=%+v", row.Authored, row.LintHits)
		}
	})

	t.Run("owner_direct_send_clears_stale_observations_and_never_attaches", func(t *testing.T) {
		row := connectorwire.SentAsUser{
			Connector: "extim",
			Text:      "Checking ticket 501410382 myself.",
			LintHits: &proto.VoiceLintReport{
				Lang: proto.VoiceLintLangEn,
				Observations: []proto.VoiceLintObservation{
					{Code: proto.VoiceLintObservationCodeBARELABELEDENTITYID, Count: 1},
				},
			},
		}
		StampSentAuthorship(&row, "user", "user_direct", SurfaceInboxReply, row.Text, proto.ToneCardRef{})
		if row.Authored != proto.SentAuthoredOwner || row.LintHits != nil {
			t.Fatalf("owner send must clear observations and collapse empty LintHits to nil: authored=%q hits=%+v", row.Authored, row.LintHits)
		}
	})

	t.Run("bot_identity_send_never_attaches_observations", func(t *testing.T) {
		text := "Checking ticket 501410382 and MR 256."
		row := connectorwire.SentAsUser{
			Connector: "larkcli",
			Target:    json.RawMessage(`{"identity":"bot"}`),
			Text:      text,
		}
		StampSentAuthorship(&row, "bot", "standing_authorization", "", text, proto.ToneCardRef{})
		if row.Authored != proto.SentAuthoredModel || row.LintHits != nil {
			t.Fatalf("bot identity must never attach observations: authored=%q hits=%+v", row.Authored, row.LintHits)
		}
	})

	t.Run("empty_sent_falls_back_to_row_text_and_idempotent_with_stamp_sent_voice_meta", func(t *testing.T) {
		row := connectorwire.SentAsUser{
			Connector: "github",
			Text:      "Follow up on PR #42 and ticket 501410382.",
		}
		StampSentVoiceMeta(&row, "user", connectorwire.SentOriginMain, "node-1", connectorwire.VoiceTierA, nil, "")
		if row.LintHits == nil || len(row.LintHits.Observations) != 1 ||
			row.LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("StampSentVoiceMeta should exempt PR #42 on github and flag ticket 501410382: %+v", row.LintHits)
		}
		// Subsequent StampSentAuthorship is idempotent and does not clobber existing observations.
		StampSentAuthorship(&row, "user", "card", "", "", proto.ToneCardRef{})
		if row.LintHits == nil || len(row.LintHits.Observations) != 1 ||
			row.LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("expected idempotent observations after StampSentAuthorship, got %+v", row.LintHits)
		}

		// Fallback to row.Text when sent is empty and LintHits starts nil.
		row2 := connectorwire.SentAsUser{
			Connector: "extim",
			Text:      "Check ticket 501410382.",
		}
		StampSentAuthorship(&row2, "user", "card", "", "", proto.ToneCardRef{})
		if row2.LintHits == nil || len(row2.LintHits.Observations) != 1 ||
			row2.LintHits.Observations[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("expected row.Text fallback observation, got %+v", row2.LintHits)
		}
	})
}
