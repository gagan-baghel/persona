package tonecards_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/ownerstyle"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

// styleHub is the Host of the knowledge base and of owner style in these tests: the platform's fake with a knowledge
// base in a temporary directory, in UTC, no recording module, no Inbox visibility rules and an empty sent-as-user
// ledger, so every line the owner typed counts.
type styleHub struct {
	*platformtest.FakeBase
	kb *knowledge.Component
}

func (h *styleHub) HandleFallback(string, http.HandlerFunc)                           {}
func (h *styleHub) Connected() bool                                                   { return true }
func (h *styleHub) EventPublisher() knowledge.EventPublisher                          { return nil }
func (h *styleHub) Owner(context.Context) string                                      { return "Sam" }
func (h *styleHub) OwnerLanguage() i18n.Lang                                          { return i18n.Default }
func (h *styleHub) SavedZone(context.Context) (*time.Location, bool)                  { return time.UTC, true }
func (h *styleHub) SavedOwnerAliases(context.Context) ([]string, bool)                { return nil, true }
func (h *styleHub) TopicsNow() bool                                                   { return false }
func (h *styleHub) ModuleSwitch() moduleswitch.Set                                    { return moduleswitch.Set{} }
func (h *styleHub) PurposeModel(string) *ai.Client                                    { return ai.New(ai.Config{}) }
func (h *styleHub) ExtensionGrant(context.Context, string) knowledge.DocGrant         { return nil }
func (h *styleHub) OpenTodoProjects(context.Context) ([]string, error)                { return nil, nil }
func (h *styleHub) InboxOfKBChat(context.Context, *kb.Chat) []knowledge.ChatInboxItem { return nil }
func (h *styleHub) AttendResume(*kb.Engine)                                           {}
func (h *styleHub) DaySent(context.Context, *kb.Engine, assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
	return assistantwire.KBDayResult{}, nil
}
func (h *styleHub) EveningClock() (int, int)                                             { return 21, 0 }
func (h *styleHub) FinalPasses(context.Context)                                          {}
func (h *styleHub) HubSweep(*kb.Engine)                                                  {}
func (h *styleHub) MeetingRoomsSweep(context.Context, *kb.Engine)                        {}
func (h *styleHub) MinutesDaysNow() int                                                  { return 0 }
func (h *styleHub) RecordingAudioDaysNow() int                                           { return 0 }
func (h *styleHub) RecordingHook(*kb.Engine)                                             {}
func (h *styleHub) RecordingOn() bool                                                    { return false }
func (h *styleHub) RecordingRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine)  {}
func (h *styleHub) RecordingTextDaysNow() int                                            { return 0 }
func (h *styleHub) RecordingWait(time.Duration)                                          {}
func (h *styleHub) TranscriptionReadyCached() bool                                       { return false }
func (h *styleHub) TaskLessonRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine) {}
func (h *styleHub) HistoryNotice(context.Context, string, string)                        {}
func (h *styleHub) OutageNotice(context.Context, string, string, string) error           { return nil }

func (h *styleHub) ConversationVisibilityExcluded(context.Context, ownerstyle.Target, []*kb.Chat, map[string]bool, *assistantwire.InboxVisibilityConfig) bool {
	return false
}
func (h *styleHub) InboxConfigFresh(context.Context) (assistantwire.InboxConfig, error) {
	return assistantwire.InboxConfig{}, nil
}
func (h *styleHub) Knowledge() *knowledge.Component { return h.kb }
func (h *styleHub) Models() *models.Component       { return nil }
func (h *styleHub) RepositoryConfig() string        { return "" }
func (h *styleHub) VisibilityProviderAllowed(*assistantwire.InboxVisibilityConfig, string) bool {
	return true
}

// sentLedger is the assistant's store with an empty sent-as-user ledger: nothing was sent in the owner's name.
type sentLedger struct{ *platformtest.MemStore }

func (sentLedger) SentAsUsersForArchive(context.Context, string, time.Time, time.Time) ([]db.SentAsUser, error) {
	return nil, nil
}

// connectorSource files a connector's chats under its own id, as the knowledge base archives a connector's batches.
type connectorSource struct{ id string }

func (s connectorSource) Name() string                                      { return s.id }
func (s connectorSource) ConnectorID() string                               { return s.id }
func (connectorSource) Chats(context.Context, int) ([]kb.SourceChat, error) { return nil, nil }
func (connectorSource) Download(context.Context, string, string) error      { return nil }
func (connectorSource) Messages(context.Context, kb.SourceChat, string, int) ([]kb.SourceMessage, string, bool, error) {
	return nil, "", false, nil
}

// styleChats is the root's tonecardsHost as the component's Chats: the owner's internal sources, and owner style's
// count of the days the owner wrote in a chat.
type styleChats struct {
	internal []string
	style    *ownerstyle.Component
}

func (c styleChats) InternalSources(context.Context) []string { return c.internal }
func (c styleChats) OwnerDays(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int {
	return c.style.ChatDays(ctx, sources, chat, shape)
}

// A larkx mention carries the chat id of Lark's web client, the id space the Lark gateway archives its chats under
// (lark-<chat id>), whose open-platform twin the user sync archives as larksync-oc_… and the crosswalk pairs with it;
// larkx's own archive keeps larkx-<chat id>. The owner's days are read from all of them through owner style's real
// lookup, so with lark and larksync marked internal a private chat or small group the owner wrote in on 3 of the last
// 30 days takes the casual card (familiar), fewer days or a chat the knowledge base does not keep the formal one
// (large_group), as does a large group, and a chat of unknown shape public_professional.
func TestMentionBlockCountsTheOwnersDaysInTheKnowledgeBase(t *testing.T) {
	ctx := context.Background()
	base := platformtest.NewBase(t)
	base.SetHello(assistantwire.Hello{KB: &assistantwire.KBSettings{}})
	base.SetStore(sentLedger{base.MemStore()})
	hub := &styleHub{FakeBase: base}
	hub.kb = knowledge.New(hub, knowledge.Options{Dir: t.TempDir()})
	t.Cleanup(hub.kb.End)
	e, err := hub.kb.Get(ctx)
	if err != nil {
		t.Fatalf("the knowledge base did not open: %v", err)
	}
	const (
		often, rare, team, own, unknown = "7600000000000000101", "7600000000000000102", "7600000000000000103",
			"7600000000000000104", "7600000000000000199"
	)
	today := time.Now().UTC()
	archive := func(source string, chat kb.SourceChat, daysAgo ...int) {
		t.Helper()
		var msgs []kb.SourceMessage
		for _, d := range daysAgo {
			at := time.Date(today.Year(), today.Month(), today.Day()-d, 10, 17, 0, 0, time.UTC)
			msgs = append(msgs, kb.SourceMessage{ID: chat.ID + "-other-" + at.Format("0102"), At: at.Add(-time.Hour), SenderID: "u_robin",
				SenderName: "Robin", Text: "Can you look at the release notes?"},
				kb.SourceMessage{ID: chat.ID + "-mine-" + at.Format("0102"), At: at, Text: "Sure, I will check them after lunch", Mine: true})
		}
		if _, err := e.Ingest(ctx, connectorSource{source}, chat, msgs); err != nil {
			t.Fatalf("archive %s %s: %v", source, chat.ID, err)
		}
	}
	archive("lark", kb.SourceChat{ID: often, Name: "Robin", Kind: "dm"}, 1, 3, 5, 8)
	archive("lark", kb.SourceChat{ID: rare, Name: "Kim", Kind: "dm"}, 2, 9)
	archive("lark", kb.SourceChat{ID: team, Name: "Release team", Kind: "group"}, 2, 4)
	archive("larksync", kb.SourceChat{ID: "oc_team", Name: "Release team", Kind: "group"}, 6, 7)
	archive("larkx", kb.SourceChat{ID: own, Name: "Lee", Kind: "dm"}, 1, 2, 3)
	walk := filepath.Join(e.Store.Dir, kb.KindChat, ".crosswalk.json")
	if err := os.WriteFile(walk, []byte(`{"larksync-oc_team":"lark-`+team+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	chats := styleChats{internal: []string{"lark", "larksync"}, style: ownerstyle.New(hub)}

	card := func(id, rules string) assistantwire.ToneCard {
		return assistantwire.ToneCard{ID: assistantwire.ToneCardID(id), Version: 1, Name: id, Rules: rules, Source: assistantwire.ToneCardSourceHandWritten}
	}
	// The owner's bindings: familiar to the casual card, the large group and public or professional settings to the
	// formal one; and one card per setting, so the card names the setting the place derived.
	const casual, formal = "CASUAL-SENTINEL", "FORMAL-SENTINEL"
	owners := assistantwire.ToneSet{Revision: 1, Cards: []assistantwire.ToneCard{card("tc_00000000000000c1", casual), card("tc_00000000000000c2", formal)},
		Bindings: []assistantwire.ToneBinding{{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000c1"},
			{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000c2"},
			{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000c2"}}}
	perSetting := assistantwire.ToneSet{Revision: 1, Cards: []assistantwire.ToneCard{card("tc_00000000000000a1", "familiar"),
		card("tc_00000000000000a2", "large"), card("tc_00000000000000a3", "public")},
		Bindings: []assistantwire.ToneBinding{{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000a1"},
			{Setting: assistantwire.ToneSettingLargeGroup, Card: "tc_00000000000000a2"},
			{Setting: assistantwire.ToneSettingPublicProfessional, Card: "tc_00000000000000a3"}}}
	settingOf := map[proto.ToneCardID]assistantwire.ToneSetting{"tc_00000000000000a1": assistantwire.ToneSettingFamiliar,
		"tc_00000000000000a2": assistantwire.ToneSettingLargeGroup, "tc_00000000000000a3": assistantwire.ToneSettingPublicProfessional}
	for _, tc := range []struct {
		name       string
		kind, chat string
		members    int
		setting    assistantwire.ToneSetting
		rules      string
	}{
		{"private chat the owner wrote in on 4 days", "direct", often, 0, assistantwire.ToneSettingFamiliar, casual},
		{"small group with the owner's days split between the gateway's chat and its larksync pair", "group", team, 6,
			assistantwire.ToneSettingFamiliar, casual},
		{"private chat larkx's own archive keeps", "direct", own, 0, assistantwire.ToneSettingFamiliar, casual},
		{"private chat the owner wrote in on 2 days", "direct", rare, 0, assistantwire.ToneSettingLargeGroup, formal},
		{"private chat the knowledge base does not keep", "direct", unknown, 0, assistantwire.ToneSettingLargeGroup, formal},
		{"large group", "group", team, 40, assistantwire.ToneSettingLargeGroup, formal},
		{"chat of unknown shape", "", often, 0, assistantwire.ToneSettingPublicProfessional, formal},
	} {
		got, ref := tonecards.New(sessionHost{&sessionSets{set: owners}}).SetChats(chats).MentionBlock(ctx, true, "larkx", tc.kind, tc.chat, tc.members)
		want := map[string]proto.ToneCardID{casual: "tc_00000000000000c1", formal: "tc_00000000000000c2"}[tc.rules]
		if !strings.Contains(got, tc.rules) || ref != (proto.ToneCardRef{ID: want, Version: 1}) {
			t.Errorf("%s: card %+v, want the card with %q", tc.name, ref, tc.rules)
		}
		_, ref = tonecards.New(sessionHost{&sessionSets{set: perSetting}}).SetChats(chats).MentionBlock(ctx, true, "larkx", tc.kind, tc.chat, tc.members)
		if settingOf[ref.ID] != tc.setting {
			t.Errorf("%s: setting %q, want %q", tc.name, settingOf[ref.ID], tc.setting)
		}
	}
}
