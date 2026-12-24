package ownerstyle

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

type nilKnowledgeHost struct {
	Host
}

func (nilKnowledgeHost) Knowledge() *knowledge.Component { return nil }

func TestPureOwnerSamplesForCalibrationAntiContaminationAndClamp(t *testing.T) {
	ctx := context.Background()
	h, e, ledger := newOwnerStyleHub(t)

	zone := e.Store.Zone()
	now := time.Now().In(zone)
	at := func(daysAgo, hour, minute int) time.Time {
		d := now.AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, zone)
	}

	sc := kb.SourceChat{ID: "f_peer_dm", Name: "Sam", Kind: "dm"}
	src := ownerStyleKBSource{name: "lark"}
	msgs := []kb.SourceMessage{
		{ID: "h_owner_ledger", At: at(2, 10, 0), Text: "got it will check right after lunch", Mine: true},
		{ID: "h_native_1", At: at(2, 11, 0), Text: "looks fine to me ship it", Mine: true},
		{ID: "h_native_2", At: at(1, 9, 0), Text: "merged to main just now", Mine: true},
		{ID: "m_model_1", At: at(1, 10, 0), Text: "Hello Sam, thank you for your message. I have carefully verified the details.", Mine: true},
		{ID: "m_edited_2", At: at(1, 11, 0), Text: "Hello Sam, updated status for your review, please let me know.", Mine: true},
		{ID: "m_bot_3", At: at(1, 12, 0), Text: "Automated bot reply from team channel.", Mine: true},
		{ID: "other_1", At: at(1, 13, 0), SenderID: "u_sam", SenderName: "Sam", Text: "thanks!", Mine: false},
		{ID: "h_pii", At: at(1, 14, 0), Text: "secret token sk-proj-abcdef1234567890abcd", Mine: true},
	}
	if _, err := e.Ingest(ctx, src, sc, msgs); err != nil {
		t.Fatalf("ingest: %v", err)
	}

	ledger.addSent(
		// Pure hand-typed owner send via Persona composer -> MUST BE INCLUDED.
		db.SentAsUser{
			ID:         1,
			At:         at(2, 10, 0),
			Connector:  "lark",
			Target:     json.RawMessage(`{"chat":"f_peer_dm","identity":"user"}`),
			Text:       "got it will check right after lunch",
			MessageRef: "h_owner_ledger",
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginDesktop,
			Authored:   proto.SentAuthoredOwner,
		},
		// Model-authored draft -> MUST BE EXCLUDED.
		db.SentAsUser{
			ID:         2,
			At:         at(1, 10, 0),
			Connector:  "lark",
			Target:     json.RawMessage(`{"chat":"f_peer_dm","identity":"user"}`),
			Text:       "Hello Sam, thank you for your message. I have carefully verified the details.",
			MessageRef: "m_model_1",
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_suggestion","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginInboxAgent,
			Authored:   proto.SentAuthoredModel,
		},
		// Model-edited draft -> MUST BE EXCLUDED.
		db.SentAsUser{
			ID:         3,
			At:         at(1, 11, 0),
			Connector:  "lark",
			Target:     json.RawMessage(`{"chat":"f_peer_dm","identity":"user"}`),
			Text:       "Hello Sam, updated status for your review, please let me know.",
			MessageRef: "m_edited_2",
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_suggestion","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginInboxAgent,
			Authored:   proto.SentAuthoredModelEdited,
		},
		// Bot-identity send -> MUST BE EXCLUDED.
		db.SentAsUser{
			ID:         4,
			At:         at(1, 12, 0),
			Connector:  "larkcli",
			Target:     json.RawMessage(`{"chat":"f_peer_dm","identity":"bot"}`),
			Text:       "Automated bot reply from team channel.",
			MessageRef: "m_bot_3",
			LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"inbox_reply","outcome":"sent"}`),
			OriginKind: connectorwire.SentOriginDesktop,
			Authored:   proto.SentAuthoredOwner,
		},
	)

	target := TargetForIM("lark", "f_peer_dm", "", false)
	got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, target, true, 20)
	if !ok {
		t.Fatal("expected ok=true for pure owner samples")
	}
	want := []string{
		"got it will check right after lunch",
		"looks fine to me ship it",
		"merged to main just now",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("PureOwnerSamplesForCalibration:\n got = %#v\nwant = %#v", got, want)
	}

	// Verify > 20 samples are strictly clamped to 20 (voiceCalibrationMaxSamplesCap).
	many := []kb.SourceMessage{
		{ID: "busy_peer", At: at(0, 7, 55), SenderID: "u_busy", SenderName: "Busy Peer", Text: "hi", Mine: false},
	}
	for i := range 25 {
		many = append(many, kb.SourceMessage{
			ID:   fmt.Sprintf("clamp_%02d", i),
			At:   at(0, 8, i),
			Text: fmt.Sprintf("hand typed message number %02d ok", i),
			Mine: true,
		})
	}
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_many", Name: "Busy Peer", Kind: "dm"}, many); err != nil {
		t.Fatalf("ingest busy: %v", err)
	}
	clamped, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_many", "", false), true, 50)
	if !ok || len(clamped) != 20 {
		t.Fatalf("expected 20 clamped samples, got ok=%v len=%d", ok, len(clamped))
	}
}

func TestPureOwnerSamplesForCalibrationNilSafety(t *testing.T) {
	target := TargetForIM("lark", "f_any", "", false)
	var nilComp *Component
	if got, ok := nilComp.PureOwnerSamplesForCalibration(context.Background(), target, true, 20); ok || len(got) != 0 {
		t.Fatalf("nil component must fail closed: ok=%v got=%v", ok, got)
	}
	if got, ok := (&Component{}).PureOwnerSamplesForCalibration(context.Background(), target, true, 20); ok || len(got) != 0 {
		t.Fatalf("nil host must fail closed: ok=%v got=%v", ok, got)
	}
	if got, ok := New(nilKnowledgeHost{}).PureOwnerSamplesForCalibration(context.Background(), target, true, 20); ok || len(got) != 0 {
		t.Fatalf("nil Knowledge() must fail closed: ok=%v got=%v", ok, got)
	}
	var nilCtx context.Context
	h, _, _ := newOwnerStyleHub(t)
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(nilCtx, target, true, 20); ok || len(got) != 0 {
		t.Fatalf("nil ctx must fail closed: ok=%v got=%v", ok, got)
	}
}

func TestPureOwnerSamplesForCalibrationPrivacyAndSelfChatFailClosed(t *testing.T) {
	ctx := context.Background()
	h, e, ledger := newOwnerStyleHub(t)

	zone := e.Store.Zone()
	now := time.Now().In(zone)
	at := func(hour int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, zone)
	}
	src := ownerStyleKBSource{name: "lark"}
	ingestThree := func(id, name, kind string, withPeer bool) *kb.Chat {
		sc := kb.SourceChat{ID: id, Name: name, Kind: kind}
		msgs := []kb.SourceMessage{
			{ID: id + "_1", At: at(9), Text: "short note one here", Mine: true},
			{ID: id + "_2", At: at(10), Text: "short note two here", Mine: true},
			{ID: id + "_3", At: at(11), Text: "short note three here", Mine: true},
		}
		if withPeer {
			msgs = append(msgs, kb.SourceMessage{ID: id + "_peer", At: at(8), SenderID: "u_" + id, SenderName: name, Text: "hi", Mine: false})
		}
		if _, err := e.Ingest(ctx, src, sc, msgs); err != nil {
			t.Fatalf("ingest %s: %v", id, err)
		}
		ch, ok := e.Store.Chat(kb.ChatID("lark", id))
		if !ok || ch == nil {
			t.Fatalf("chat %s missing", id)
		}
		return ch
	}

	// 1. Visibility-excluded explicit chat -> fail closed.
	ingestThree("f_excluded", "Excluded Chat", "group", true)
	h.setConfig(func(cfg *assistantwire.InboxConfig) {
		cfg.Visibility = &assistantwire.InboxVisibilityConfig{Chats: []string{"f_excluded"}}
	})
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_excluded", "", true), true, 20); ok || len(got) != 0 {
		t.Fatalf("visibility-excluded chat leaked samples: ok=%v got=%v", ok, got)
	}
	h.setConfig(func(cfg *assistantwire.InboxConfig) { cfg.Visibility = nil })

	// 2. DirectChats visibility rule blocks DM target -> fail closed.
	ingestThree("f_dm_blocked", "Blocked DM", "dm", true)
	h.setConfig(func(cfg *assistantwire.InboxConfig) {
		cfg.Visibility = &assistantwire.InboxVisibilityConfig{DirectChats: true}
	})
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_dm_blocked", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("DirectChats rule leaked DM samples: ok=%v got=%v", ok, got)
	}
	h.setConfig(func(cfg *assistantwire.InboxConfig) { cfg.Visibility = nil })

	// 3. Sensitive chat tag -> fail closed.
	sensChat := ingestThree("f_sens", "Clinic Chat", "dm", true)
	sensChat.Tags = []string{"medical"}
	if err := e.Store.PutChat(sensChat); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_sens", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("sensitive chat leaked samples: ok=%v got=%v", ok, got)
	}

	// 4. Direct chat linked to sensitive person -> fail closed.
	dmSensPerson := ingestThree("f_dm_sens_person", "Doctor DM", "dm", false)
	pid := kb.PersonID("lark", "u_doc")
	if err := e.Store.PutPerson(&kb.Person{
		ID: pid, Source: "lark", SourceID: "u_doc", Name: "Doctor",
		Tagging: kb.Tagging{SensitiveCategories: []string{"health"}},
	}); err != nil {
		t.Fatal(err)
	}
	dmSensPerson.People = []string{pid}
	if err := e.Store.PutChat(dmSensPerson); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_dm_sens_person", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("chat with sensitive person leaked samples: ok=%v got=%v", ok, got)
	}

	// 5. Self-chat with Person.Status == "self" -> fail closed.
	selfPersonID := kb.PersonID("lark", "u_self")
	if err := e.Store.PutPerson(&kb.Person{
		ID: selfPersonID, Source: "lark", SourceID: "u_self", Name: "Owner", Status: "self",
	}); err != nil {
		t.Fatal(err)
	}
	selfDM := ingestThree("f_self_dm", "Owner", "dm", false)
	selfDM.People = []string{selfPersonID}
	if err := e.Store.PutChat(selfDM); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_self_dm", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("self-chat (Status=self) leaked samples: ok=%v got=%v", ok, got)
	}

	// 6. Owner-only DM with no external contact (len(People) == 0) -> fail closed.
	ingestThree("f_owner_only_dm", "My Scratch", "dm", false)
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_owner_only_dm", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("owner-only DM without external contact leaked samples: ok=%v got=%v", ok, got)
	}

	// 7. Self-chat titles ("Saved Messages", "File Helper") -> fail closed even with a participant.
	ingestThree("f_saved_msgs", "Saved Messages", "dm", true)
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_saved_msgs", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("Saved Messages chat leaked samples: ok=%v got=%v", ok, got)
	}
	ingestThree("f_file_helper", "File_Helper", "group", true)
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_file_helper", "", true), true, 20); ok || len(got) != 0 {
		t.Fatalf("File Helper chat leaked samples: ok=%v got=%v", ok, got)
	}

	// 8. Self-only group -> fail closed.
	selfGroup := ingestThree("f_self_group", "Personal Scratch Group", "group", false)
	selfGroup.People = []string{selfPersonID}
	if err := e.Store.PutChat(selfGroup); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_self_group", "", true), true, 20); ok || len(got) != 0 {
		t.Fatalf("self-only group leaked samples: ok=%v got=%v", ok, got)
	}

	// 9. Bot chat -> fail closed.
	ingestThree("f_bot", "Alert Bot", "bot", false)
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_bot", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("bot chat leaked samples: ok=%v got=%v", ok, got)
	}

	// 10. Ledger error -> fail closed.
	ingestThree("f_ok_dm", "Normal Peer", "dm", true)
	ledger.mu.Lock()
	ledger.fail = true
	ledger.mu.Unlock()
	if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_ok_dm", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("ledger failure must fail closed: ok=%v got=%v", ok, got)
	}
	ledger.mu.Lock()
	ledger.fail = false
	ledger.mu.Unlock()

	// 11. Store without sent_as_user ledger -> fail closed (no unverified samples).
	hNoLedger, eNoLedger := newInboxHubKB(t)
	if _, err := eNoLedger.Ingest(ctx, src, kb.SourceChat{ID: "f_no_ledger", Name: "Peer", Kind: "dm"}, []kb.SourceMessage{
		{ID: "nl_peer", At: at(8), SenderID: "u_nl", SenderName: "Peer", Text: "hi", Mine: false},
		{ID: "nl_1", At: at(9), Text: "unverified sample one", Mine: true},
		{ID: "nl_2", At: at(10), Text: "unverified sample two", Mine: true},
		{ID: "nl_3", At: at(11), Text: "unverified sample three", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := hNoLedger.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, TargetForIM("lark", "f_no_ledger", "", false), true, 20); ok || len(got) != 0 {
		t.Fatalf("store without sent_as_user ledger must fail closed: ok=%v got=%v", ok, got)
	}
}

func TestPureOwnerSamplesForCalibrationBackfillSafetyAndAccountIsolation(t *testing.T) {
	ctx := context.Background()
	h, e, ledger := newOwnerStyleHub(t)

	zone := e.Store.Zone()
	now := time.Now().In(zone)
	at := func(daysAgo, hour int) time.Time {
		d := now.AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, zone)
	}
	src := ownerStyleKBSource{name: "lark"}

	// Target DM has external peer + only 1 pure sample (< 3 -> eligible for same-bucket DM backfill).
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_target_dm", Name: "New Peer", Kind: "dm"}, []kb.SourceMessage{
		{ID: "t_peer", At: at(0, 9), SenderID: "u_new_peer", SenderName: "New Peer", Text: "hey", Mine: false},
		{ID: "t_1", At: at(0, 10), Text: "target dm sample one", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	// Unsafe backfill candidates that MUST BE SKIPPED:
	// (a) Bot chat
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_bot_bf", Name: "Bot", Kind: "bot"}, []kb.SourceMessage{
		{ID: "b_1", At: at(0, 11), Text: "FORBIDDEN_BOT_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	// (b) Group chat (different audience shape from DM!)
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_grp_bf", Name: "Team Group", Kind: "group"}, []kb.SourceMessage{
		{ID: "g_1", At: at(0, 11), Text: "FORBIDDEN_GROUP_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	// (c) Self-chat with Person.Status == "self"
	selfPID := kb.PersonID("lark", "u_self_bf")
	if err := e.Store.PutPerson(&kb.Person{
		ID: selfPID, Source: "lark", SourceID: "u_self_bf", Name: "Owner", Status: "self",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_self_bf", Name: "Owner Notes", Kind: "dm"}, []kb.SourceMessage{
		{ID: "self_1", At: at(0, 12), Text: "FORBIDDEN_SELF_CHAT_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	selfBFCh, _ := e.Store.Chat(kb.ChatID("lark", "f_self_bf"))
	selfBFCh.People = []string{selfPID}
	_ = e.Store.PutChat(selfBFCh)

	// (d) Owner-only DM without external contact & Saved Messages title
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_saved_bf", Name: "Saved Messages", Kind: "dm"}, []kb.SourceMessage{
		{ID: "sv_peer", At: at(0, 11), SenderID: "u_sv", SenderName: "Helper", Text: "saved", Mine: false},
		{ID: "sv_1", At: at(0, 12), Text: "FORBIDDEN_SAVED_MESSAGES_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}

	// (e) Sensitive DM
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_sens_bf", Name: "Health DM", Kind: "dm"}, []kb.SourceMessage{
		{ID: "s_peer", At: at(0, 11), SenderID: "u_health", SenderName: "Clinic", Text: "hi", Mine: false},
		{ID: "s_1", At: at(0, 12), Text: "FORBIDDEN_SENSITIVE_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	sensCh, _ := e.Store.Chat(kb.ChatID("lark", "f_sens_bf"))
	sensCh.SensitiveCategories = []string{"health"}
	_ = e.Store.PutChat(sensCh)

	// (f) Visibility-excluded DM
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_excl_bf", Name: "Private DM", Kind: "dm"}, []kb.SourceMessage{
		{ID: "e_peer", At: at(0, 11), SenderID: "u_excl", SenderName: "Private", Text: "hi", Mine: false},
		{ID: "e_1", At: at(0, 12), Text: "FORBIDDEN_EXCLUDED_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	h.setConfig(func(cfg *assistantwire.InboxConfig) {
		cfg.Visibility = &assistantwire.InboxVisibilityConfig{Chats: []string{"f_excl_bf"}}
	})

	// (g) Safe recent peer DM with external contact + 2 pure samples + 1 model-authored message (excluded).
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_safe_dm", Name: "Colleague DM", Kind: "dm"}, []kb.SourceMessage{
		{ID: "safe_peer", At: at(1, 9), SenderID: "u_colleague", SenderName: "Colleague", Text: "ready?", Mine: false},
		{ID: "safe_1", At: at(1, 10), Text: "safe backfill sample two", Mine: true},
		{ID: "safe_2", At: at(1, 11), Text: "safe backfill sample three", Mine: true},
		{ID: "safe_model", At: at(1, 12), Text: "FORBIDDEN_MODEL_BACKFILL", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	ledger.addSent(db.SentAsUser{
		ID:         99,
		At:         at(1, 12),
		Connector:  "lark",
		Target:     json.RawMessage(`{"chat":"f_safe_dm","identity":"user"}`),
		Text:       "FORBIDDEN_MODEL_BACKFILL",
		MessageRef: "safe_model",
		Authored:   proto.SentAuthoredModel,
	})

	// 1. allowBackfill=true with empty account backfills ONLY from safe peer DM.
	got, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", "f_target_dm", "", false, true, 20)
	if !ok {
		t.Fatal("expected backfill to succeed")
	}
	want := []string{
		"target dm sample one",
		"safe backfill sample two",
		"safe backfill sample three",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("backfill samples:\n got = %#v\nwant = %#v", got, want)
	}
	for _, s := range got {
		if strings.Contains(s, "FORBIDDEN_") {
			t.Fatalf("unsafe backfill sample leaked: %q", s)
		}
	}

	// 2. allowBackfill=false (e.g. manager_or_exec / external_support / PrivacyPublic) MUST NOT backfill.
	noBF, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", "f_target_dm", "", false, false, 20)
	if !ok || !slices.Equal(noBF, []string{"target dm sample one"}) {
		t.Fatalf("allowBackfill=false leaked other-chat samples: ok=%v got=%#v", ok, noBF)
	}

	// 3. Multi-account isolation (Invariant I6): non-empty account on IM MUST fail closed on cross-chat backfill.
	acctScoped, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", "f_target_dm", "acct-work", false, true, 20)
	if !ok || !slices.Equal(acctScoped, []string{"target dm sample one"}) {
		t.Fatalf("account-scoped IM must not backfill unverified peer chats: ok=%v got=%#v", ok, acctScoped)
	}
}

func TestPureOwnerSamplesForCalibrationLocalizedSelfChatParityAndGroupBackfill(t *testing.T) {
	ctx := context.Background()
	h, e, _ := newOwnerStyleHub(t)

	zone := e.Store.Zone()
	now := time.Now().In(zone)
	at := func(daysAgo, hour, minute int) time.Time {
		d := now.AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, zone)
	}
	src := ownerStyleKBSource{name: "lark"}

	// Target external group with only 1 pure sample (< 3 -> triggers same-bucket group backfill).
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_target_grp", Name: "Release Squad", Kind: "group"}, []kb.SourceMessage{
		{ID: "tg_peer", At: at(0, 8, 0), SenderID: "u_tg_peer", SenderName: "Peer", Text: "status?", Mine: false},
		{ID: "tg_1", At: at(0, 8, 5), Text: "target group sample one", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	// Safe external group providing legitimate group backfill samples.
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_safe_grp", Name: "Infra Squad", Kind: "group"}, []kb.SourceMessage{
		{ID: "sg_peer", At: at(1, 8, 0), SenderID: "u_sg_peer", SenderName: "Ops", Text: "ready?", Mine: false},
		{ID: "sg_1", At: at(1, 8, 10), Text: "safe group backfill sample two", Mine: true},
		{ID: "sg_2", At: at(1, 8, 20), Text: "safe group backfill sample three", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}

	// Regression 1: Group-shaped Chinese self-chat "文件传输助手" with NO resolved self participant
	// (empty People) MUST be rejected during both direct target lookup and cross-chat group backfill.
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_zh_file_helper_empty", Name: "文件传输助手", Kind: "group"}, []kb.SourceMessage{
		{ID: "zfe_1", At: at(0, 11, 0), Text: "FORBIDDEN_ZH_FILEHELPER_EMPTY_1", Mine: true},
		{ID: "zfe_2", At: at(0, 11, 1), Text: "FORBIDDEN_ZH_FILEHELPER_EMPTY_2", Mine: true},
		{ID: "zfe_3", At: at(0, 11, 2), Text: "FORBIDDEN_ZH_FILEHELPER_EMPTY_3", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	if ch, ok := e.Store.Chat(kb.ChatID("lark", "f_zh_file_helper_empty")); ok && ch != nil {
		ch.People = nil
		if err := e.Store.PutChat(ch); err != nil {
			t.Fatal(err)
		}
	}

	// Regression 2: Group-shaped Chinese self-chat "文件传输助手" with a non-self participant
	// MUST ALSO be rejected during both direct target lookup and cross-chat group backfill.
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "f_zh_file_helper_nonself", Name: "文件传输助手", Kind: "group"}, []kb.SourceMessage{
		{ID: "zfn_peer", At: at(0, 10, 50), SenderID: "u_helper_stub", SenderName: "Helper Stub", Text: "note", Mine: false},
		{ID: "zfn_1", At: at(0, 11, 10), Text: "FORBIDDEN_ZH_FILEHELPER_NONSELF_1", Mine: true},
		{ID: "zfn_2", At: at(0, 11, 11), Text: "FORBIDDEN_ZH_FILEHELPER_NONSELF_2", Mine: true},
		{ID: "zfn_3", At: at(0, 11, 12), Text: "FORBIDDEN_ZH_FILEHELPER_NONSELF_3", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}

	// Regression 3: Self-chat identified via SourceID / KB chat ID (e.g. "filehelper" -> ID "lark-filehelper")
	// even when display name is innocuous.
	if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: "filehelper", Name: "Scratch", Kind: "group"}, []kb.SourceMessage{
		{ID: "fh_peer", At: at(0, 10, 40), SenderID: "u_fh_stub", SenderName: "Helper", Text: "ok", Mine: false},
		{ID: "fh_1", At: at(0, 11, 20), Text: "FORBIDDEN_FILEHELPER_ID_1", Mine: true},
		{ID: "fh_2", At: at(0, 11, 21), Text: "FORBIDDEN_FILEHELPER_ID_2", Mine: true},
		{ID: "fh_3", At: at(0, 11, 22), Text: "FORBIDDEN_FILEHELPER_ID_3", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}

	// Direct lookup on each of those self-chats MUST fail closed.
	for _, tc := range []struct {
		name   string
		target Target
	}{
		{"group_file_helper_empty_people", TargetForIM("lark", "f_zh_file_helper_empty", "", true)},
		{"group_file_helper_nonself_people", TargetForIM("lark", "f_zh_file_helper_nonself", "", true)},
		{"source_id_filehelper", TargetForIM("lark", "filehelper", "", true)},
		{"conversation_zh_alias", TargetForIM("lark", "文件传输助手", "", true)},
		{"conversation_prefixed_filehelper", TargetForIM("wechat", "wechat:filehelper", "", false)},
		{"kb_chat_id_filehelper", Target{Source: "lark", KbChat: kb.ChatID("lark", "filehelper"), Chat: assistantwire.ToneChatGroup}},
	} {
		if got, ok := h.Service.ownerstyle().PureOwnerSamplesForCalibration(ctx, tc.target, true, 20); ok || len(got) != 0 {
			t.Fatalf("%s leaked samples: ok=%v got=%#v", tc.name, ok, got)
		}
	}

	// Cross-chat group backfill for f_target_grp MUST skip all localized self-chats (even though their
	// LastAt is newer than f_safe_grp) and collect ONLY from f_safe_grp.
	gotBF, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", "f_target_grp", "", true, true, 20)
	if !ok {
		t.Fatal("expected group backfill to succeed from safe external group")
	}
	wantBF := []string{
		"target group sample one",
		"safe group backfill sample two",
		"safe group backfill sample three",
	}
	if !slices.Equal(gotBF, wantBF) {
		t.Fatalf("group backfill samples:\n got = %#v\nwant = %#v", gotBF, wantBF)
	}
	for _, s := range gotBF {
		if strings.Contains(s, "FORBIDDEN_") {
			t.Fatalf("localized self-chat leaked into group backfill: %q", s)
		}
	}

	// Shared parity check: EVERY canonical localized self-chat alias (plus fullwidth/separator forms)
	// from outboundvoice.CanonicalSelfChatLabels() MUST be rejected as a group-shaped self-chat with
	// a non-self participant during both direct lookup and group backfill.
	aliases := append(outboundvoice.CanonicalSelfChatLabels(), "我（自己）", "Self-Chat", "File_Helper", "Note-to-Self")
	for i, alias := range aliases {
		srcID := fmt.Sprintf("f_parity_self_%02d", i)
		forbidden := fmt.Sprintf("FORBIDDEN_PARITY_%02d", i)
		if _, err := e.Ingest(ctx, src, kb.SourceChat{ID: srcID, Name: alias, Kind: "group"}, []kb.SourceMessage{
			{ID: fmt.Sprintf("pp_%02d", i), At: at(0, 12, i%60), SenderID: fmt.Sprintf("u_pp_%02d", i), SenderName: "Peer", Text: "hi", Mine: false},
			{ID: fmt.Sprintf("pm_%02d_1", i), At: at(0, 13, i%60), Text: forbidden + "_a", Mine: true},
			{ID: fmt.Sprintf("pm_%02d_2", i), At: at(0, 14, i%60), Text: forbidden + "_b", Mine: true},
			{ID: fmt.Sprintf("pm_%02d_3", i), At: at(0, 15, i%60), Text: forbidden + "_c", Mine: true},
		}); err != nil {
			t.Fatalf("ingest alias %q: %v", alias, err)
		}
		if got, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", srcID, "", true, true, 20); ok || len(got) != 0 {
			t.Fatalf("canonical self-chat alias %q leaked on direct lookup: ok=%v got=%#v", alias, ok, got)
		}
	}
	gotParityBF, ok := h.Service.ownerstyle().PureOwnerSamplesForIM(ctx, "lark", "f_target_grp", "", true, true, 20)
	if !ok || !slices.Equal(gotParityBF, wantBF) {
		t.Fatalf("group backfill after ingesting all canonical self-chat aliases: ok=%v got=%#v want=%#v", ok, gotParityBF, wantBF)
	}
}

func BenchmarkPureOwnerSamplesForCalibration(b *testing.B) {
	ctx := b.Context()
	f := newFakeHub()
	f.hello.KB = &assistantwire.KBSettings{}
	f.hello.Owner = "Alex"
	base := platformtest.NewBase(b)
	ledger := &ownerStyleMemLedgerStore{MemStore: base.MemStore()}
	base.SetStore(ledger)
	sh := &styleHost{base: base, f: f, excluded: map[string]bool{}}
	sh.kb = knowledge.New(sh, knowledge.Options{Dir: b.TempDir()})
	comp := New(sh)
	sh.service = &styleService{style: comp, host: sh}
	e, err := sh.kb.Get(ctx)
	if err != nil {
		b.Fatalf("open kb: %v", err)
	}
	b.Cleanup(sh.kb.End)
	zone := e.Store.Zone()
	now := time.Now().In(zone)
	at := func(daysAgo, hour int) time.Time {
		d := now.AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, zone)
	}
	larkSrc := ownerStyleKBSource{name: "lark"}
	mailSrc := ownerStyleKBSource{name: "mail"}

	if _, err := e.Ingest(ctx, larkSrc, kb.SourceChat{ID: "f_bench_target", Name: "Peer Target", Kind: "dm"}, []kb.SourceMessage{
		{ID: "bt_p", At: at(0, 8), SenderID: "u_bt", SenderName: "Peer Target", Text: "hi", Mine: false},
		{ID: "bt_1", At: at(0, 9), Text: "target pure message one", Mine: true},
	}); err != nil {
		b.Fatal(err)
	}
	for i := range 60 {
		if _, err := e.Ingest(ctx, mailSrc, kb.SourceChat{ID: fmt.Sprintf("acct-user%d@example.com", i), Name: "Mail", Kind: "mail"}, []kb.SourceMessage{
			{ID: fmt.Sprintf("m_%d", i), At: at(1, 10), Text: "mail thread message", Mine: true},
		}); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 40 {
		kind := "dm"
		if i%4 == 0 {
			kind = "group"
		}
		if _, err := e.Ingest(ctx, larkSrc, kb.SourceChat{ID: fmt.Sprintf("f_bench_%02d", i), Name: fmt.Sprintf("Peer %d", i), Kind: kind}, []kb.SourceMessage{
			{ID: fmt.Sprintf("bp_%d", i), At: at(2, 8), SenderID: fmt.Sprintf("u_b_%d", i), SenderName: "Peer", Text: "hi", Mine: false},
			{ID: fmt.Sprintf("bm_%d_1", i), At: at(2, 9), Text: fmt.Sprintf("peer reply %d alpha", i), Mine: true},
			{ID: fmt.Sprintf("bm_%d_2", i), At: at(2, 10), Text: fmt.Sprintf("peer reply %d beta", i), Mine: true},
		}); err != nil {
			b.Fatal(err)
		}
	}

	target := TargetForIM("lark", "f_bench_target", "", false)
	// Warm metaCache before timing.
	if samples, ok := comp.PureOwnerSamplesForCalibration(ctx, target, true, 20); !ok || len(samples) < 3 {
		b.Fatalf("warmup failed: ok=%v len=%d", ok, len(samples))
	}

	b.ResetTimer()
	for range b.N {
		if samples, ok := comp.PureOwnerSamplesForCalibration(ctx, target, true, 20); !ok || len(samples) < 3 {
			b.Fatalf("bench iteration failed: ok=%v len=%d", ok, len(samples))
		}
	}
}
