package inboxcontext

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type richTestKBSource struct{ name string }

func (s richTestKBSource) Name() string { return s.name }
func (s richTestKBSource) Chats(context.Context, int) ([]kb.SourceChat, error) {
	return nil, nil
}
func (s richTestKBSource) Messages(context.Context, kb.SourceChat, string, int) ([]kb.SourceMessage, string, bool, error) {
	return nil, "", false, nil
}
func (s richTestKBSource) Download(context.Context, string, string) error { return nil }

func TestResolvePersonID(t *testing.T) {
	got := ResolvePersonID("larkx", "", "", []connector.Tag{{Key: connector.TagSender, Value: "ou_123"}})
	if got != kb.PersonID("larkx", "ou_123") {
		t.Fatalf("connector tag personID = %q", got)
	}
	if got := ResolvePersonID("lark", "u_9", "", nil); got != kb.PersonID("lark", "u_9") {
		t.Fatalf("lark personID = %q", got)
	}
	if got := ResolvePersonID("mail", "", "Sam@Example.COM", nil); got != kb.PersonID("mail", "sam@example.com") {
		t.Fatalf("mail personID = %q", got)
	}
	if got := ResolvePersonID("", "", "", nil); got != "" {
		t.Fatalf("empty personID = %q", got)
	}
}

func TestBuildRichContextPrivacyAndEnrichment(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("kb.Open: %v", err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC)
	loc := time.FixedZone("UTC+8", 8*3600)

	chat := &kb.Chat{
		ID:       kb.ChatID("lark", "chat_release"),
		Source:   "lark",
		SourceID: "chat_release",
		Kind:     "group",
		Name:     "Release Room",
		People:   []string{kb.PersonID("lark", "u_sam")},
		Projects: []string{"rollout-v2", "ignored-proj"},
	}
	otherChat := &kb.Chat{
		ID:       kb.ChatID("lark", "chat_private"),
		Source:   "lark",
		SourceID: "chat_private",
		Kind:     "dm",
		Name:     "Private DM",
	}
	if err := store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	if err := store.PutChat(otherChat); err != nil {
		t.Fatal(err)
	}

	person := &kb.Person{
		ID:       kb.PersonID("lark", "u_sam"),
		Source:   "lark",
		SourceID: "u_sam",
		Name:     "Sam",
		Note:     "Release PM (Platform team) todo_secret999",
		Status:   "active",
	}
	if err := store.PutPerson(person); err != nil {
		t.Fatal(err)
	}
	// Write a private DM summary for Sam: BuildRichContext must NEVER read people/*/summary.md.
	if err := store.PutSummary(kb.KindPerson, person.ID, "PRIVATE_DM_SECRET: salary discussion with Sam"); err != nil {
		t.Fatal(err)
	}

	proj := &kb.Project{
		Slug:   "rollout-v2",
		Name:   "Rollout v2",
		Status: "active",
	}
	ignoredProj := &kb.Project{
		Slug:   "ignored-proj",
		Name:   "Old Noise",
		Status: "ignored",
	}
	if err := store.PutProject(proj); err != nil {
		t.Fatal(err)
	}
	if err := store.PutProject(ignoredProj); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSummary(kb.KindProject, proj.Slug, "Already rendered summary"); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendLog(proj.Slug, now.Add(-2*time.Hour), "chat", "Canary passed for todo_abc123 session_id=sess_9"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Ingest(context.Background(), richTestKBSource{name: "lark"}, kb.SourceChat{
		ID: "chat_release", Name: "Release Room", Kind: "group",
	}, []kb.SourceMessage{
		{ID: "m_early", At: now.Add(-24 * time.Hour), SenderID: "u_sam", SenderName: "Sam", Text: "Earlier rollout v2 canary check passed"},
		{ID: "m_intro", At: now.Add(-23 * time.Hour), SenderID: "u_alex", SenderName: "Alex", Text: "我是AI助手，等我本人看到再说", Mine: true},
		{ID: "m_img", At: now.Add(-22 * time.Hour), SenderID: "u_sam", SenderName: "Sam", Text: "[图片]"},
		{ID: "m_bot", At: now.Add(-21 * time.Hour), SenderID: "u_bot", SenderName: "PersonaBot", Text: "Bot sent line"},
		{ID: "m_curr", At: now.Add(-1 * time.Hour), SenderID: "u_sam", SenderName: "Sam", Text: "Current incoming line"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendMessages(otherChat, []kb.Line{
		{At: now.Add(-2 * time.Hour), Sender: "Pat", Text: "OTHER_CHAT_SECRET rollout v2 confidential"},
	}); err != nil {
		t.Fatal(err)
	}

	snap := NewItemSnapshot(
		"lark:chat_release:5", "lark", "group",
		"Rollout v2 status", "Sam", "Can you share the rollout v2 update?",
		"10:30 Sam: Current incoming line",
		chat.ID, person.ID, "Release Room", "todo_already_linked", now,
	)
	existingKB := &prompts.KBContext{
		ChatID:   chat.ID,
		ChatName: chat.Name,
		Projects: []prompts.KBProject{{Name: "Rollout v2", Summary: "Already rendered summary"}},
	}
	tasks := []TaskInput{
		NewTaskInput("todo_already_linked", "Already linked task", "in progress", "skip duplicate", "rollout-v2", true, false, false, time.Time{}, now),
		NewTaskInput("todo_rel_1", "Publish rollout v2 metrics todo_leak1", "waiting", "Updated sheet with ix_9981", "rollout-v2", true, false, false, time.Time{}, now.Add(-time.Hour)),
		NewTaskInput("todo_done_recent", "Verify rollout v2 staging", "", "Passed smoke suite", "rollout-v2", false, false, false, now.Add(-12*time.Hour), now.Add(-12*time.Hour)),
		NewTaskInput("todo_done_old", "Old rollout v2 doc", "", "Too old", "rollout-v2", false, false, false, now.Add(-96*time.Hour), now.Add(-96*time.Hour)),
		NewTaskInput("todo_personal", "Rollout v2 personal reminder", "", "Private", "rollout-v2", true, true, false, time.Time{}, now),
		NewTaskInput("todo_unrelated", "Buy office snacks", "", "Unrelated", "other", true, false, false, time.Time{}, now),
	}

	// Visibility excluded must fail closed (nil).
	if got := BuildRichContext(eng, snap, existingKB, tasks, "Alex", "English", loc, now, true, AgentSends{}); got != nil {
		t.Fatalf("visibilityExcluded=true returned non-nil: %+v", got)
	}

	// Unread ledger keeps factual KB ExtraHistory available (untagged, no unarchived rows).
	if got := BuildRichContext(eng, snap, existingKB, tasks, "Alex", "English", loc, now, false, NewAgentSends(nil, false)); got == nil ||
		!strings.Contains(got.ExtraHistory, "Earlier rollout v2 canary check passed") ||
		strings.Contains(got.ExtraHistory, "[Sent by Persona") {
		t.Fatalf("unread ledger must keep untagged factual history without Persona tags: %+v", got)
	}
	got := BuildRichContext(eng, snap, existingKB, tasks, "Alex", "English", loc, now, false, NewAgentSends([]connectorwire.SentAsUser{{
		ID: 1, At: now.Add(-21 * time.Hour), Connector: "lark",
		Target: json.RawMessage(`{"chat":"chat_release","identity":"bot"}`), Text: "Bot sent line",
		MessageRef: "m_bot", OriginKind: connectorwire.SentOriginMain,
	}}, true))
	if got == nil {
		t.Fatal("expected non-nil RichContext")
	}
	if !strings.Contains(got.Now, "2026-12-11 18:30") {
		t.Errorf("Now = %q, expected UTC+8 anchor", got.Now)
	}
	if got.PersonName != "Sam" || !strings.Contains(got.PersonInfo, "Release PM") {
		t.Errorf("PersonInfo = %q (name=%q)", got.PersonInfo, got.PersonName)
	}
	if strings.Contains(got.PersonInfo, "PRIVATE_DM_SECRET") || strings.Contains(got.PersonInfo, "todo_secret999") {
		t.Errorf("PersonInfo leaked private summary or internal ID: %q", got.PersonInfo)
	}
	if len(got.Projects) != 1 || got.Projects[0].Name != "Rollout v2" {
		t.Fatalf("Projects = %+v, want only Rollout v2", got.Projects)
	}
	if got.Projects[0].Summary != "" {
		t.Errorf("expected Summary omitted when already in KBContext.Projects, got %q", got.Projects[0].Summary)
	}
	if len(got.Projects[0].Recent) != 1 || strings.Contains(got.Projects[0].Recent[0], "todo_abc123") || strings.Contains(got.Projects[0].Recent[0], "session_id=") {
		t.Errorf("Project Recent logs not sanitized properly: %+v", got.Projects[0].Recent)
	}
	if len(got.Tasks) != 2 {
		t.Fatalf("Tasks = %+v, want 2 (1 active + 1 recently completed)", got.Tasks)
	}
	for _, tk := range got.Tasks {
		if strings.Contains(tk.Title, "todo_") || strings.Contains(tk.Detail, "ix_") {
			t.Errorf("internal ID leaked in task: %+v", tk)
		}
		if tk.Title == "Already linked task" || tk.Title == "Old rollout v2 doc" || tk.Title == "Rollout v2 personal reminder" || tk.Title == "Buy office snacks" {
			t.Errorf("unexpected task included: %+v", tk)
		}
	}
	if !strings.Contains(got.ExtraHistory, "Earlier rollout v2 canary check passed") {
		t.Errorf("ExtraHistory missing earlier same-chat message: %q", got.ExtraHistory)
	}
	if !strings.Contains(got.ExtraHistory, "[Sent by Persona · main · bot]: Bot sent line") {
		t.Errorf("ExtraHistory missing ID-attributed Persona bot turn: %q", got.ExtraHistory)
	}
	if strings.Count(got.ExtraHistory, "Bot sent line") != 1 {
		t.Errorf("ExtraHistory duplicated re-ingested Persona turn: %q", got.ExtraHistory)
	}
	for _, forbidden := range []string{"OTHER_CHAT_SECRET", "AI助手", "[图片]", "Current incoming line"} {
		if strings.Contains(got.ExtraHistory, forbidden) {
			t.Errorf("ExtraHistory leaked/duplicated %q: %q", forbidden, got.ExtraHistory)
		}
	}
}

func TestBuildRichContextReturnsNilWhenEmpty(t *testing.T) {
	snap := NewItemSnapshot("mail:1", "mail", "mail", "Hello", "Sam", "Hi there", "Hi there", "", "", "", "", time.Now())
	if got := BuildRichContext(nil, snap, nil, nil, "Alex", "", time.UTC, time.Now(), false, AgentSends{}); got != nil {
		t.Fatalf("expected nil when no enrichment exists, got %+v", got)
	}
}

func TestBuildRichContextPeerLexiconGrounding(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)

	longProjSummary := strings.Repeat("Detailed compressed project summary line for peer lexicon grounding test.\n", 8)
	_ = store.PutProject(&kb.Project{
		Slug: "sync-core", Name: "Sync Core", Status: "active",
	})
	_ = store.PutSummary(kb.KindProject, "sync-core", longProjSummary)

	activeChat := &kb.Chat{
		ID: kb.ChatID("chatconn", "rich_active"), Source: "chatconn", SourceID: "rich_active",
		Kind: "group", Name: "Sync Core Room", Projects: []string{"sync-core"},
	}
	absentChat := &kb.Chat{
		ID: kb.ChatID("chatconn", "rich_absent"), Source: "chatconn", SourceID: "rich_absent",
		Kind: "dm", Name: "Quiet Peer", Projects: []string{"sync-core"},
	}
	_ = store.PutChat(activeChat)
	_ = store.PutChat(absentChat)
	_ = store.AppendMessages(activeChat, []kb.Line{
		{At: now.Add(-12 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 1"},
		{At: now.Add(-11 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 2"},
		{At: now.Add(-10 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 3"},
		{At: now.Add(-9 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 4"},
		{At: now.Add(-8 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 5"},
		{At: now.Add(-7 * time.Hour), Sender: "Sam", Text: "Old sync-core keyword match line 6"},
		{At: now.Add(-4 * time.Hour), Sender: "Mia", Text: "Recent casual peer wording one"},
		{At: now.Add(-3 * time.Hour), Sender: "Leo", Text: "Recent casual peer wording two"},
		{At: now.Add(-2 * time.Hour), Sender: "Mia", Text: "Recent casual peer wording three"},
		{At: now.Add(-1 * time.Hour), Sender: "Alex", Text: "Recent casual owner wording four"},
	})

	// Active peer chat: newest 4 peer turns are always retained alongside keyword matches (up to 10 lines),
	// and KB Project summary budget tightens from 450 to 280 runes.
	snapActive := NewItemSnapshot(
		"chatconn:ra1", "chatconn", "group", "Sync Core Room", "Mia",
		"sync-core check?", "14:55 Mia: sync-core check?", activeChat.ID, "", "", "", now,
	)
	gotActive := BuildRichContext(eng, snapActive, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, true))
	if gotActive == nil {
		t.Fatal("expected non-nil active rich context")
	}
	for _, want := range []string{
		"Recent casual peer wording one",
		"Recent casual peer wording two",
		"Recent casual peer wording three",
		"Recent casual owner wording four",
		"Old sync-core keyword match line 6",
	} {
		if !strings.Contains(gotActive.ExtraHistory, want) {
			t.Errorf("RichContext ExtraHistory missing %q:\n%s", want, gotActive.ExtraHistory)
		}
	}
	if len(gotActive.Projects) != 1 {
		t.Fatalf("expected 1 project, got %+v", gotActive.Projects)
	}
	if rc := utf8.RuneCountInString(gotActive.Projects[0].Summary); rc > richProjectSummaryLimitPeer {
		t.Errorf("active rich Project Summary = %d runes, want <= %d", rc, richProjectSummaryLimitPeer)
	}

	// Absent peer chat: full 450-rune project summary budget preserved as fallback.
	snapAbsent := NewItemSnapshot(
		"chatconn:ra2", "chatconn", "dm", "Quiet Peer", "Sam",
		"sync-core check?", "14:55 Sam: sync-core check?", absentChat.ID, "", "", "", now,
	)
	gotAbsent := BuildRichContext(eng, snapAbsent, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, true))
	if gotAbsent == nil || len(gotAbsent.Projects) != 1 {
		t.Fatalf("expected 1 fallback project, got %+v", gotAbsent)
	}
	if rc := utf8.RuneCountInString(gotAbsent.Projects[0].Summary); rc <= richProjectSummaryLimitPeer || rc > richProjectSummaryLimit {
		t.Errorf("fallback rich Project Summary = %d runes, want (%d, %d]", rc, richProjectSummaryLimitPeer, richProjectSummaryLimit)
	}

	// Trivial acks ("ok", "收到") or unreadable sent-as-user ledger (agentSent.unread) MUST NOT
	// tighten rich project summaries, and short acks already in itemContext are deduplicated.
	trivialChat := &kb.Chat{
		ID: kb.ChatID("chatconn", "rich_trivial"), Source: "chatconn", SourceID: "rich_trivial",
		Kind: "dm", Name: "Trivial Peer", Projects: []string{"sync-core"},
	}
	_ = store.PutChat(trivialChat)
	_ = store.AppendMessages(trivialChat, []kb.Line{
		{At: now.Add(-2 * time.Hour), Sender: "Sam", Text: "收到"},
		{At: now.Add(-1 * time.Hour), Sender: "Sam", Text: "ok"},
	})
	snapTrivial := NewItemSnapshot(
		"chatconn:ra3", "chatconn", "dm", "Trivial Peer", "Sam",
		"sync-core check?", "14:50 Sam: ok\n14:55 Sam: sync-core check?", trivialChat.ID, "", "", "", now,
	)
	gotTrivial := BuildRichContext(eng, snapTrivial, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, true))
	if gotTrivial == nil || len(gotTrivial.Projects) != 1 {
		t.Fatalf("expected trivial rich context, got %+v", gotTrivial)
	}
	if strings.Contains(gotTrivial.ExtraHistory, "Sam: ok") {
		t.Errorf("short \"ok\" already in itemContext must be deduplicated from ExtraHistory:\n%s", gotTrivial.ExtraHistory)
	}
	if rc := utf8.RuneCountInString(gotTrivial.Projects[0].Summary); rc <= richProjectSummaryLimitPeer || rc > richProjectSummaryLimit {
		t.Errorf("trivial ack rich Project Summary must keep full budget, got %d runes", rc)
	}
	gotUnread := BuildRichContext(eng, snapActive, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, false))
	if gotUnread == nil || len(gotUnread.Projects) != 1 {
		t.Fatalf("expected unread-ledger rich context, got %+v", gotUnread)
	}
	if rc := utf8.RuneCountInString(gotUnread.Projects[0].Summary); rc <= richProjectSummaryLimitPeer || rc > richProjectSummaryLimit {
		t.Errorf("unread-ledger rich Project Summary must keep full budget, got %d runes", rc)
	}

	// Rune budget priority: 6 long old keyword-matched lines + 4 newest peer turns must preserve
	// all 4 newest peer turns in chronological order within richExtraHistoryLimit.
	budgetChat := &kb.Chat{
		ID: kb.ChatID("chatconn", "rich_budget"), Source: "chatconn", SourceID: "rich_budget",
		Kind: "group", Name: "Rich Budget Room", Projects: []string{"sync-core"},
	}
	_ = store.PutChat(budgetChat)
	longPad := strings.Repeat("detailed sync-core benchmark trace ", 5) // ~175 runes
	_ = store.AppendMessages(budgetChat, []kb.Line{
		{At: now.Add(-12 * time.Hour), Sender: "Sam", Text: "Old rich-kw-1 " + longPad},
		{At: now.Add(-11 * time.Hour), Sender: "Sam", Text: "Old rich-kw-2 " + longPad},
		{At: now.Add(-10 * time.Hour), Sender: "Sam", Text: "Old rich-kw-3 " + longPad},
		{At: now.Add(-9 * time.Hour), Sender: "Sam", Text: "Old rich-kw-4 " + longPad},
		{At: now.Add(-8 * time.Hour), Sender: "Sam", Text: "Old rich-kw-5 " + longPad},
		{At: now.Add(-7 * time.Hour), Sender: "Sam", Text: "Old rich-kw-6 " + longPad},
		{At: now.Add(-4 * time.Hour), Sender: "Mia", Text: "Latest rich peer turn 1: canary is looking green now."},
		{At: now.Add(-3 * time.Hour), Sender: "Leo", Text: "Latest rich peer turn 2: queue depth dropped back to baseline."},
		{At: now.Add(-2 * time.Hour), Sender: "Mia", Text: "Latest rich peer turn 3: ready to cut the release tag."},
		{At: now.Add(-1 * time.Hour), Sender: "Alex", Text: "Latest rich peer turn 4: tagging right after smoke passes."},
	})
	snapBudget := NewItemSnapshot(
		"chatconn:ra4", "chatconn", "group", "Rich Budget Room", "Mia",
		"sync-core benchmark?", "14:55 Mia: sync-core benchmark?", budgetChat.ID, "", "", "", now,
	)
	gotBudget := BuildRichContext(eng, snapBudget, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, true))
	if gotBudget == nil {
		t.Fatal("expected non-nil rich budget context")
	}
	if rc := utf8.RuneCountInString(gotBudget.ExtraHistory); rc > richExtraHistoryLimit {
		t.Errorf("Rich ExtraHistory exceeded rune cap: %d > %d", rc, richExtraHistoryLimit)
	}
	lastPos := -1
	for _, want := range []string{
		"Old rich-kw-6",
		"Latest rich peer turn 1:",
		"Latest rich peer turn 2:",
		"Latest rich peer turn 3:",
		"Latest rich peer turn 4:",
	} {
		idx := strings.Index(gotBudget.ExtraHistory, want)
		if idx < 0 {
			t.Fatalf("Rich ExtraHistory dropped %q:\n%s", want, gotBudget.ExtraHistory)
		}
		if idx <= lastPos {
			t.Fatalf("Rich ExtraHistory is not in chronological order around %q:\n%s", want, gotBudget.ExtraHistory)
		}
		lastPos = idx
	}
}

func TestBuildRichContextProvenanceDecouplingAndPeerLexiconGuard(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)

	longProjSummary := strings.Repeat("Detailed compressed project summary line for provenance lexicon test.\n", 8)
	_ = store.PutProject(&kb.Project{Slug: "alpha-ops", Name: "Alpha Ops", Status: "active"})
	_ = store.PutSummary(kb.KindProject, "alpha-ops", longProjSummary)

	if _, err := eng.Ingest(context.Background(), richTestKBSource{name: "lark"}, kb.SourceChat{
		ID: "f_ops", Name: "Alpha Ops Room", Kind: "group",
	}, []kb.SourceMessage{
		{ID: "om_p1", At: now.Add(-40 * time.Minute), Text: "First detailed Persona automated rollout status update for alpha-ops.", Mine: true},
		{ID: "om_p2", At: now.Add(-30 * time.Minute), Text: "Second detailed Persona automated telemetry summary for alpha-ops.", Mine: true},
		{ID: "om_p3", At: now.Add(-20 * time.Minute), SenderID: "u_bot", SenderName: "PersonaBot", Text: "Third detailed Persona bot alert digest covering alpha-ops.", Mine: false},
		{ID: "om_p4", At: now.Add(-11 * time.Minute), Text: "收到", Mine: true},
		{ID: "om_h1", At: now.Add(-10 * time.Minute), Text: "收到", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	chatID := kb.ChatID("lark", "f_ops")
	chat, _ := store.Chat(chatID)
	chat.Projects = []string{"alpha-ops"}
	_ = store.PutChat(chat)

	sends := NewAgentSends([]connectorwire.SentAsUser{
		{ID: 1, At: now.Add(-40 * time.Minute), Connector: "lark", MessageRef: "om_p1", OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel, Text: "First detailed Persona automated rollout status update for alpha-ops."},
		{ID: 2, At: now.Add(-30 * time.Minute), Connector: "lark", MessageRef: "om_p2", OriginKind: connectorwire.SentOriginMain, Authored: proto.SentAuthoredModel, Text: "Second detailed Persona automated telemetry summary for alpha-ops."},
		{ID: 3, At: now.Add(-20 * time.Minute), Connector: "larkcli", MessageRef: "om_p3", OriginKind: connectorwire.SentOriginLeader, Target: json.RawMessage(`{"identity":"bot"}`), Text: "Third detailed Persona bot alert digest covering alpha-ops."},
		{ID: 4, At: now.Add(-11 * time.Minute), Connector: "lark", MessageRef: "om_p4", OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel, Text: "收到"},
		{ID: 5, At: now.Add(-5 * time.Minute), Connector: "lark", MessageRef: "om_unarch", OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel, Text: "Fourth unarchived Persona follow-up on alpha-ops."},
		{ID: 6, At: now.Add(-4 * time.Minute), Connector: "lark", MessageRef: "om_pending", OriginKind: connectorwire.SentOriginInboxAgent, LetThrough: json.RawMessage(`{"outcome":"pending"}`), Text: "Pending unconfirmed reply"},
		{ID: 7, At: now.Add(-3 * time.Minute), Connector: "lark", MessageRef: "om_owner", OriginKind: connectorwire.SentOriginDesktop, Authored: proto.SentAuthoredOwner, LetThrough: json.RawMessage(`{"kind":"user_direct","surface":"composer"}`), Text: "Owner typed composer send"},
	}, true)

	snap := NewItemSnapshot(
		"lark:f_ops:1", "lark", "group", "Alpha Ops Room", "Sam",
		"alpha-ops?", "15:00 Sam: alpha-ops?", chatID, "", "", "", now,
	)
	got := BuildRichContext(eng, snap, nil, nil, "Alex", "English", time.UTC, now, false, sends)
	if got == nil {
		t.Fatal("expected non-nil RichContext")
	}
	for _, want := range []string{
		"[Sent by Persona · inbox_agent · user]: First detailed Persona automated rollout status update",
		"[Sent by Persona · leader · bot]: Third detailed Persona bot alert digest",
		"[Sent by Persona · inbox_agent · user]: 收到",
		"我: 收到",
		"[Sent by Persona · inbox_agent · user]: Fourth unarchived Persona follow-up on alpha-ops.",
	} {
		if !strings.Contains(got.ExtraHistory, want) {
			t.Errorf("ExtraHistory missing %q:\n%s", want, got.ExtraHistory)
		}
	}
	for _, forbidden := range []string{"Pending unconfirmed reply", "Owner typed composer send"} {
		if strings.Contains(got.ExtraHistory, forbidden) {
			t.Errorf("ExtraHistory unexpectedly injected %q:\n%s", forbidden, got.ExtraHistory)
		}
	}
	// Rule A4: Persona-tagged lines MUST NOT trigger hasSubstantialPeerLexicon -> full 450-rune project budget preserved!
	if len(got.Projects) != 1 {
		t.Fatalf("expected 1 project, got %+v", got.Projects)
	}
	if rc := utf8.RuneCountInString(got.Projects[0].Summary); rc <= richProjectSummaryLimitPeer || rc > richProjectSummaryLimit {
		t.Errorf("Persona-only ExtraHistory must not shrink project summary budget: got %d runes, want (%d, %d]",
			rc, richProjectSummaryLimitPeer, richProjectSummaryLimit)
	}

	// P1-1: unarchived Persona send made >2 min after snap.UpdatedAt (but <= now) MUST appear in ExtraHistory.
	snapOlder := NewItemSnapshot(
		"lark:f_ops:2", "lark", "group", "Alpha Ops Room", "Sam",
		"alpha-ops?", "14:50 Sam: alpha-ops?", chatID, "", "", "", now.Add(-10*time.Minute),
	)
	lateSends := NewAgentSends([]connectorwire.SentAsUser{{
		ID: 99, At: now.Add(-2 * time.Minute), Connector: "lark", MessageRef: "om_after_updated_at",
		OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel,
		Text: "Persona replied 8 minutes after incoming item arrived",
	}}, true)
	gotLate := BuildRichContext(eng, snapOlder, nil, nil, "Alex", "English", time.UTC, now, false, lateSends)
	if gotLate == nil || !strings.Contains(gotLate.ExtraHistory, "Persona replied 8 minutes after incoming item arrived") {
		t.Fatalf("BuildRichContext dropped unarchived Persona send made >2m after snap.UpdatedAt: %+v", gotLate)
	}

	// P3-1: human peer quoting "[Sent by Persona" in body MUST still count as peer lexicon (shrinks budget).
	quoteChat := &kb.Chat{
		ID: kb.ChatID("chatconn", "rich_quote"), Source: "chatconn", SourceID: "rich_quote",
		Kind: "group", Name: "Quote Room", Projects: []string{"alpha-ops"},
	}
	_ = store.PutChat(quoteChat)
	_ = store.AppendMessages(quoteChat, []kb.Line{
		{At: now.Add(-30 * time.Minute), Sender: "Sam", Text: "Peer turn 1 discussing [Sent by Persona · main · user] tag semantics in detail."},
		{At: now.Add(-20 * time.Minute), Sender: "Mia", Text: "Peer turn 2 explaining why [Sent by Persona should stay visible in history."},
		{At: now.Add(-10 * time.Minute), Sender: "Leo", Text: "Peer turn 3 confirming [Sent by Persona · leader · bot] renders cleanly."},
	})
	snapQuote := NewItemSnapshot(
		"chatconn:q1", "chatconn", "group", "Quote Room", "Sam",
		"alpha-ops?", "15:00 Sam: alpha-ops?", quoteChat.ID, "", "", "", now,
	)
	gotQuote := BuildRichContext(eng, snapQuote, nil, nil, "Alex", "English", time.UTC, now, false, NewAgentSends(nil, true))
	if gotQuote == nil || len(gotQuote.Projects) != 1 {
		t.Fatalf("expected quote rich context, got %+v", gotQuote)
	}
	if rc := utf8.RuneCountInString(gotQuote.Projects[0].Summary); rc > richProjectSummaryLimitPeer {
		t.Errorf("human peer turns quoting [Sent by Persona must still tighten project summary budget: got %d runes, want <= %d",
			rc, richProjectSummaryLimitPeer)
	}
}
