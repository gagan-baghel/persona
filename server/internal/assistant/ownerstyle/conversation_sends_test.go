package ownerstyle

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

type convSendsStore struct {
	*platformtest.MemStore
	rows []db.SentAsUser
	err  error
}

func (s *convSendsStore) SentAsUsersForArchive(_ context.Context, conn string, since, until time.Time) ([]db.SentAsUser, error) {
	if s.err != nil {
		return nil, s.err
	}
	var out []db.SentAsUser
	for _, r := range s.rows {
		if r.Connector == conn && !r.At.Before(since) && r.At.Before(until) {
			out = append(out, r)
		}
	}
	return out, nil
}

type convSendsHub struct {
	*platformtest.FakeBase
	kb       *knowledge.Component
	st       platform.Store
	repoConf string
}

func (h *convSendsHub) Store() platform.Store                                     { return h.st }
func (h *convSendsHub) HandleFallback(string, http.HandlerFunc)                   {}
func (h *convSendsHub) Connected() bool                                           { return true }
func (h *convSendsHub) EventPublisher() knowledge.EventPublisher                  { return nil }
func (h *convSendsHub) Owner(context.Context) string                              { return "Alex" }
func (h *convSendsHub) OwnerLanguage() i18n.Lang                                  { return i18n.Default }
func (h *convSendsHub) SavedZone(context.Context) (*time.Location, bool)          { return time.UTC, true }
func (h *convSendsHub) SavedOwnerAliases(context.Context) ([]string, bool)        { return nil, true }
func (h *convSendsHub) TopicsNow() bool                                           { return false }
func (h *convSendsHub) ModuleSwitch() moduleswitch.Set                            { return moduleswitch.Set{} }
func (h *convSendsHub) PurposeModel(string) *ai.Client                            { return ai.New(ai.Config{}) }
func (h *convSendsHub) ExtensionGrant(context.Context, string) knowledge.DocGrant { return nil }
func (h *convSendsHub) OpenTodoProjects(context.Context) ([]string, error)        { return nil, nil }
func (h *convSendsHub) InboxOfKBChat(context.Context, *kb.Chat) []knowledge.ChatInboxItem {
	return nil
}
func (h *convSendsHub) AttendResume(*kb.Engine) {}
func (h *convSendsHub) DaySent(context.Context, *kb.Engine, assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
	return assistantwire.KBDayResult{}, nil
}
func (h *convSendsHub) EveningClock() (int, int)                                             { return 21, 0 }
func (h *convSendsHub) FinalPasses(context.Context)                                          {}
func (h *convSendsHub) HubSweep(*kb.Engine)                                                  {}
func (h *convSendsHub) MeetingRoomsSweep(context.Context, *kb.Engine)                        {}
func (h *convSendsHub) MinutesDaysNow() int                                                  { return 0 }
func (h *convSendsHub) RecordingAudioDaysNow() int                                           { return 0 }
func (h *convSendsHub) RecordingHook(*kb.Engine)                                             {}
func (h *convSendsHub) RecordingOn() bool                                                    { return false }
func (h *convSendsHub) RecordingRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine)  {}
func (h *convSendsHub) RecordingTextDaysNow() int                                            { return 0 }
func (h *convSendsHub) RecordingWait(time.Duration)                                          {}
func (h *convSendsHub) TranscriptionReadyCached() bool                                       { return false }
func (h *convSendsHub) TaskLessonRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine) {}
func (h *convSendsHub) HistoryNotice(context.Context, string, string)                        {}
func (h *convSendsHub) OutageNotice(context.Context, string, string, string) error           { return nil }
func (h *convSendsHub) ConversationVisibilityExcluded(context.Context, Target, []*kb.Chat, map[string]bool, *assistantwire.InboxVisibilityConfig) bool {
	return false
}
func (h *convSendsHub) InboxConfigFresh(context.Context) (assistantwire.InboxConfig, error) {
	return assistantwire.InboxConfig{}, nil
}
func (h *convSendsHub) Knowledge() *knowledge.Component { return h.kb }
func (h *convSendsHub) Models() *models.Component       { return nil }
func (h *convSendsHub) RepositoryConfig() string        { return h.repoConf }
func (h *convSendsHub) VisibilityProviderAllowed(*assistantwire.InboxVisibilityConfig, string) bool {
	return true
}

func TestConversationSendsReturnsStructuredProvenanceAcrossCrosswalk(t *testing.T) {
	ctx := context.Background()
	kbDir := t.TempDir()
	base := platformtest.NewBase(t)
	base.SetHello(assistantwire.Hello{Owner: "Alex", KB: &assistantwire.KBSettings{}})

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	recalledAt := now.Add(-2 * time.Minute)
	st := &convSendsStore{
		MemStore: base.MemStore(),
		rows: []db.SentAsUser{
			{
				ID: 101, At: now.Add(-10 * time.Minute), Connector: "lark", Action: "message_send",
				Target: json.RawMessage(`{"chat":"feed_1"}`), Text: "Gateway user send",
				OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel,
				LetThrough: json.RawMessage(`{"outcome":"sent"}`), MessageRef: "gw_m1",
			},
			{
				ID: 102, At: now.Add(-5 * time.Minute), Connector: "larkcli", Action: "message_send",
				Target: json.RawMessage(`{"chat":"oc_1","identity":"bot"}`), Text: "Crosswalk bot send",
				OriginKind: connectorwire.SentOriginMain, Authored: proto.SentAuthoredModelEdited,
				LetThrough: json.RawMessage(`{"outcome":"already_delivered"}`), MessageRef: "om_m2",
				RecalledAt: &recalledAt,
			},
			{
				ID: 103, At: now.Add(-3 * time.Minute), Connector: "larkcli", Action: "message_send",
				Target: json.RawMessage(`{"chat":"oc_other_chat"}`), Text: "Other chat secret",
				MessageRef: "om_other",
			},
		},
	}

	hub := &convSendsHub{FakeBase: base, st: st}
	hub.kb = knowledge.New(hub, knowledge.Options{Dir: kbDir})
	t.Cleanup(hub.kb.End)

	e, err := hub.kb.Get(ctx)
	if err != nil {
		t.Fatalf("knowledge.Get: %v", err)
	}
	gwChat := &kb.Chat{ID: kb.ChatID("lark", "feed_1"), Source: "lark", SourceID: "feed_1", Kind: "group", Name: "Ops"}
	openChat := &kb.Chat{ID: kb.ChatID("larksync", "oc_1"), Source: "larksync", SourceID: "oc_1", Kind: "group", Name: "Ops"}
	if err := e.Store.PutChat(gwChat); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutChat(openChat); err != nil {
		t.Fatal(err)
	}
	cwPath := filepath.Join(kbDir, "chats", ".crosswalk.json")
	if err := os.WriteFile(cwPath, []byte(`{"`+gwChat.ID+`":"`+openChat.ID+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	c := New(hub)
	target := Target{Source: "lark", Conversation: "feed_1", KbChat: gwChat.ID}
	got, ok, styleFloor, styleSafe := c.ConversationSends(ctx, target, now.Add(-time.Hour), now)
	if !ok || !styleSafe {
		t.Fatalf("ConversationSends returned ok=%v styleSafe=%v, want true/true", ok, styleSafe)
	}
	wantFloor := now.UTC().AddDate(0, 0, -(ownerStyleDefaultLedgerDays - 1))
	if !styleFloor.Equal(wantFloor) {
		t.Errorf("default styleFloor = %v, want %v", styleFloor, wantFloor)
	}
	if len(got) != 2 {
		t.Fatalf("ConversationSends len = %d, want 2: %+v", len(got), got)
	}
	byID := map[int64]connectorwire.SentAsUser{}
	for _, r := range got {
		byID[r.ID] = r
	}
	r1, ok1 := byID[101]
	r2, ok2 := byID[102]
	if !ok1 || !ok2 {
		t.Fatalf("expected rows 101 and 102, got %+v", got)
	}
	if r1.MessageRef != "gw_m1" || r1.OriginKind != connectorwire.SentOriginInboxAgent || r1.Authored != proto.SentAuthoredModel {
		t.Errorf("row 101 lost provenance fields: %+v", r1)
	}
	if r2.MessageRef != "om_m2" || r2.OriginKind != connectorwire.SentOriginMain || r2.Authored != proto.SentAuthoredModelEdited || r2.RecalledAt == nil {
		t.Errorf("row 102 lost provenance fields: %+v", r2)
	}

	// Custom sent_ledger_days=7 sets styleFloor to now - 6 days (sent_ledger_days - 1).
	cfgPath := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(cfgPath, []byte(`{"sent_ledger_days":7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.repoConf = cfgPath
	if _, ok, floor, safe := c.ConversationSends(ctx, target, now.Add(-time.Hour), now); !ok || !safe || !floor.Equal(now.UTC().AddDate(0, 0, -6)) {
		t.Fatalf("sent_ledger_days=7: ok=%v safe=%v floor=%v, want true/true/%v", ok, safe, floor, now.UTC().AddDate(0, 0, -6))
	}

	// Pruning disabled (sent_ledger_days < 0) clears styleFloor while keeping styleSafe=true.
	if err := os.WriteFile(cfgPath, []byte(`{"sent_ledger_days":-1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, floor, safe := c.ConversationSends(ctx, target, now.Add(-time.Hour), now); !ok || !safe || !floor.IsZero() {
		t.Fatalf("sent_ledger_days=-1: ok=%v safe=%v floor=%v, want true/true/zero", ok, safe, floor)
	}

	// Malformed manager.json fails closed on styleSafe while keeping ok=true for factual ExtraHistory.
	if err := os.WriteFile(cfgPath, []byte(`{malformed`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rows, ok, floor, safe := c.ConversationSends(ctx, target, now.Add(-time.Hour), now); !ok || len(rows) != 2 || safe || !floor.IsZero() {
		t.Fatalf("malformed manager.json: len=%d ok=%v safe=%v floor=%v, want 2/true/false/zero", len(rows), ok, safe, floor)
	}
	hub.repoConf = ""

	// Mixed-case mail account_id matches lowercased KB mail chat SourceID.
	mailChat := &kb.Chat{ID: kb.ChatID("mail", "acct1-alice@example.com"), Source: "mail", SourceID: "acct1-alice@example.com", Kind: "dm", Name: "Alice"}
	if err := e.Store.PutChat(mailChat); err != nil {
		t.Fatal(err)
	}
	st.rows = append(st.rows, db.SentAsUser{
		ID: 201, At: now.Add(-4 * time.Minute), Connector: "mail",
		Target: json.RawMessage(`{"account_id":"Acct1","to":["Alice@Example.com"],"subject":"Hi"}`),
		Text:   "Mixed-case mail row", MessageRef: "<m201@example.com>",
	})
	mailGot, mailOK, _, mailSafe := c.ConversationSends(ctx, Target{Source: "mail", Conversation: "acct1-alice@example.com", KbChat: mailChat.ID}, now.Add(-time.Hour), now)
	if !mailOK || !mailSafe || len(mailGot) != 1 || mailGot[0].ID != 201 {
		t.Fatalf("mixed-case mail ConversationSends = (%+v, %v, %v), want row 201", mailGot, mailOK, mailSafe)
	}

	// Ledger failure returns ok=false and styleSafe=false (fail-closed signal).
	st.err = errors.New("db unavailable")
	if rows, ok, _, safe := c.ConversationSends(ctx, target, now.Add(-time.Hour), now); ok || safe || len(rows) != 0 {
		t.Fatalf("ledger failure = (%v, %v, %v), want (nil, false, false)", rows, ok, safe)
	}

	// Store without ledger returns (nil, true, zero, true).
	noLedgerHub := &convSendsHub{FakeBase: base, kb: hub.kb, st: base.MemStore()}
	noLedger := New(noLedgerHub)
	if rows, ok, floor, safe := noLedger.ConversationSends(ctx, target, now.Add(-time.Hour), now); !ok || !safe || !floor.IsZero() || len(rows) != 0 {
		t.Fatalf("no-ledger store = (%v, %v, %v, %v), want (nil, true, zero, true)", rows, ok, floor, safe)
	}
}
