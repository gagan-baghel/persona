package inboxcontext

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSanitizeContextTextScrubsInternalIDsToolsSecretsAndPaths(t *testing.T) {
	raw := strings.Join([]string{
		"# Status Summary",
		"",
		"Completed todo_e899f5a0014b9f86 and plan_abc123 for ix_9981 (tc_0123456789abcdef) session_id=sess_42 sess_99",
		"Called mcp__persona__todo_list, kb_search, agent_start, and inbox_suggest",
		"Docs at https://example.com/home/docs/release and https://example.com/users/guide",
		"Bad creds: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig token=secretval123 api_key=sk_test_12345 password=hunter2 ghp_1234567890abcdefghij sk-proj-1234567890abcdefghij",
		"Local paths: /Users/alice/.persona/hub.json /home/bob/work/repo ~/.persona/config.json /var/lib/app/file.go C:\\Users\\alice\\secrets.txt",
		"token=only_secret_line",
	}, "\n")

	got := SanitizeContextText(raw)
	for _, forbidden := range []string{
		"todo_e899f5a0014b9f86",
		"plan_abc123",
		"ix_9981",
		"tc_0123456789abcdef",
		"session_id=sess_42",
		"sess_99",
		"mcp__persona__todo_list",
		"kb_search",
		"agent_start",
		"inbox_suggest",
		"eyJhbGciOiJIUzI1NiJ9",
		"secretval123",
		"sk_test_12345",
		"hunter2",
		"ghp_1234567890abcdefghij",
		"sk-proj-1234567890abcdefghij",
		"/Users/alice",
		"/home/bob",
		"~/.persona",
		"/var/lib/app",
		`C:\Users\alice`,
		"only_secret_line",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("SanitizeContextText leaked %q in:\n%s", forbidden, got)
		}
	}
	for _, kept := range []string{
		"# Status Summary",
		"https://example.com/home/docs/release",
		"https://example.com/users/guide",
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("SanitizeContextText stripped legitimate text %q:\n%s", kept, got)
		}
	}
	if !strings.Contains(got, "# Status Summary\n\nCompleted") {
		t.Errorf("SanitizeContextText lost paragraph break:\n%q", got)
	}
}

func TestBuildDraftContextPrivacyIsolationAndUnreadLedgerFailClosed(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 11, 25, 3, 21, 6, 0, time.UTC)
	loc := time.FixedZone("UTC+8", 8*3600)

	chatID := kb.ChatID("chatconn", "chat_1001")
	personID := kb.PersonID("chatconn", "user_1001")
	otherChatID := kb.ChatID("chatconn", "chat_private")

	_ = store.PutProject(&kb.Project{
		Slug: "search-index", Name: "search-index", Status: "active",
		Tagging: kb.Tagging{Importance: "P0", Relevance: 90}, OneLine: "Full export rollout", Updated: now.Add(-time.Hour),
	})
	_ = store.PutProject(&kb.Project{
		Slug: "merged-old", Name: "search-index old", Status: "active", MergedInto: "search-index",
		Tagging: kb.Tagging{Importance: "P0", Relevance: 95}, Updated: now,
	})
	_ = store.PutSummary(kb.KindProject, "search-index", "# search-index\nExport completed. plan_secret1 /home/dev/repo")
	_ = store.AppendLog("search-index", now.Add(-2*time.Hour), "Agent", "Verified export todo_e899f5a0014b9f86 ix_55")
	_ = store.PutSummary(kb.KindProject, "merged-old", "MERGED_PROJECT_SHOULD_NOT_APPEAR")

	_ = store.PutPerson(&kb.Person{
		ID: personID, Source: "chatconn", SourceID: "user_1001", Name: "Jordan",
		Note: "Manager for search-index token=leak_me_1234", Projects: []string{"search-index"},
		Tagging: kb.Tagging{Importance: "P0", Tags: []string{"manager", "weekly"}},
	})
	// Private DM summary must NEVER be read.
	_ = store.PutSummary(kb.KindPerson, personID, "# Jordan\n\n## Private DM\nPRIVATE_DM_SECRET_NEVER_LEAK")

	chat := &kb.Chat{
		ID: chatID, Source: "chatconn", SourceID: "chat_1001", Kind: "dm", Name: "Jordan",
		People: []string{personID}, Projects: []string{"search-index", "merged-old"}, LastAt: now,
	}
	if _, err := eng.Ingest(context.Background(), richTestKBSource{name: "chatconn"}, kb.SourceChat{
		ID: "chat_1001", Name: "Jordan", Kind: "dm",
	}, []kb.SourceMessage{
		{ID: "m_h1", At: now.Add(-48 * time.Hour), Text: "Jordan, sent the search-index PR", Mine: true},
		{ID: "m_agent", At: now.Add(-47 * time.Hour), Text: "Agent sent line with spaces", Mine: true},
		{ID: "m_ai", At: now.Add(-46 * time.Hour), Text: "I am an AI assistant, wait until I see it myself", Mine: true},
		{ID: "m_img", At: now.Add(-45 * time.Hour), Text: "[image] [attachment]", Mine: true},
		{ID: "m_h2", At: now.Add(-24 * time.Hour), Text: "Mostly focused on search-index rollout", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.PutChat(chat)
	_ = store.PutSummary(kb.KindChat, chatID, "# Jordan\nWeekly project sync ~/.persona/hub.json")

	otherChat := &kb.Chat{ID: otherChatID, Source: "chatconn", SourceID: "chat_private", Kind: "dm", Name: "Casey", LastAt: now}
	_ = store.PutChat(otherChat)
	_ = store.PutSummary(kb.KindChat, otherChatID, "OTHER_CHAT_SUMMARY_SECRET")
	_ = store.AppendMessages(otherChat, []kb.Line{
		{At: now.Add(-2 * time.Hour), Sender: "Casey", Text: "OTHER_CHAT_MSG_SECRET search-index"},
	})

	snap := NewItemSnapshot(
		"chatconn:item_1", "chatconn", "dm", "Jordan", "Jordan",
		"What are you working on for search-index?",
		"[11-25 11:21] Jordan: What are you working on for search-index?",
		chatID, personID, "Reply to Jordan", "todo_linked", now,
	)
	tasks := []TaskInput{
		NewTaskInput("todo_linked", "Verify search-index export plan_x1", "", "Run checks via kb_search", "search-index", true, false, false, time.Time{}, now.Add(-time.Hour)),
		NewTaskInput("todo_personal", "Personal search-index reminder", "", "Buy gift", "search-index", true, true, false, time.Time{}, now),
		NewTaskInput("todo_concern", "Concern about search-index peer", "", "Private worry", "search-index", true, false, true, time.Time{}, now),
		NewTaskInput("todo_done", "Benchmark search-index", "", "Passed", "search-index", false, false, false, now.Add(-2*time.Hour), now.Add(-2*time.Hour)),
		NewTaskInput("todo_old_done", "Old search-index task", "", "Stale", "search-index", false, false, false, now.Add(-96*time.Hour), now.Add(-96*time.Hour)),
	}

	// 1. Visibility excluded must return nil.
	if got := BuildDraftContext(eng, snap, tasks, nil, "Alex", "English", "", loc, now, true, true, AgentSends{}); got != nil {
		t.Fatalf("visibilityExcluded=true returned non-nil: %+v", got)
	}

	// 2. Unread sent_as_user ledger fails closed on OwnerStyle while preserving untagged factual ExtraHistory.
	unread := BuildDraftContext(eng, snap, tasks, nil, "Alex", "English", "", loc, now, false, true, NewAgentSends(nil, false))
	if unread == nil {
		t.Fatal("expected non-nil context for unread ledger (other sections still apply)")
	}
	if len(unread.OwnerStyle) != 0 {
		t.Fatalf("unread ledger must omit OwnerStyle, got style=%v", unread.OwnerStyle)
	}
	if !strings.Contains(unread.ExtraHistory, "Jordan, sent the search-index PR") || strings.Contains(unread.ExtraHistory, "[Sent by Persona") {
		t.Fatalf("unread ledger should keep untagged factual ExtraHistory, got %q", unread.ExtraHistory)
	}

	// 3. Normal path with live task enrichment and ID-based Persona attribution/exclusion.
	enrichCalls := 0
	enrich := func(todoID string) (string, string) {
		enrichCalls++
		if todoID == "todo_linked" {
			return "working", "Final check running on todo_hidden99"
		}
		return "", ""
	}
	sent := NewAgentSends([]connectorwire.SentAsUser{{
		ID: 1, At: now.Add(-47 * time.Hour), Connector: "chatconn",
		Text: "Agent  sent   line with spaces", MessageRef: "m_agent",
		OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel,
	}}, true)
	got := BuildDraftContext(eng, snap, tasks, enrich, "Alex", "English", "", loc, now, false, true, sent)
	if got == nil {
		t.Fatal("expected non-nil draft context")
	}
	if enrichCalls != 1 {
		t.Errorf("enrichOpenTask called %d times, want 1 (only selected open task)", enrichCalls)
	}
	if got.Now != "2026-11-25 11:21 (Wed)" {
		t.Errorf("Now = %q, want %q", got.Now, "2026-11-25 11:21 (Wed)")
	}
	if got.ReplyTarget != "Jordan: What are you working on for search-index?" {
		t.Errorf("ReplyTarget = %q", got.ReplyTarget)
	}
	if !strings.Contains(got.PersonInfo, "Manager for search-index") || !strings.Contains(got.PersonInfo, "(P0 · manager / weekly)") {
		t.Errorf("PersonInfo = %q", got.PersonInfo)
	}
	if len(got.Projects) != 1 || got.Projects[0].Name != "search-index" {
		t.Fatalf("Projects = %+v, want only active non-merged search-index", got.Projects)
	}
	if len(got.Tasks) != 2 || got.Tasks[0].State != "working" || !strings.Contains(got.Tasks[0].Detail, "Final check running") {
		t.Fatalf("Tasks = %+v, want linked working task + recent done task", got.Tasks)
	}
	if len(got.OwnerStyle) != 2 || slices.Contains(got.OwnerStyle, "Agent sent line with spaces") {
		t.Fatalf("OwnerStyle = %v, want 2 pure owner samples without Persona send", got.OwnerStyle)
	}
	if !strings.Contains(got.ExtraHistory, "Jordan, sent the search-index PR") {
		t.Errorf("ExtraHistory missing earlier same-chat message: %q", got.ExtraHistory)
	}
	if !strings.Contains(got.ExtraHistory, "[Sent by Persona · inbox_agent · user]: Agent sent line with spaces") {
		t.Errorf("ExtraHistory missing ID-attributed Persona turn: %q", got.ExtraHistory)
	}

	// Verify zero leakage across all fields (and Persona send stays out of OwnerStyle section).
	rendered := prompts.RenderInboxDraftInput(prompts.InboxDraftInput{
		Language:   "English",
		Item:       prompts.InboxItem{Language: "English", Kind: "dm", Context: snap.contextText},
		Background: got,
	})
	if _, styleBlock, ok := strings.Cut(rendered, "## User's own recent replies in this chat"); !ok || strings.Contains(styleBlock, "Agent sent line with spaces") {
		t.Errorf("OwnerStyle section leaked Persona send:\n%s", rendered)
	}
	for _, forbidden := range []string{
		"PRIVATE_DM_SECRET_NEVER_LEAK",
		"OTHER_CHAT_SUMMARY_SECRET",
		"OTHER_CHAT_MSG_SECRET",
		"MERGED_PROJECT_SHOULD_NOT_APPEAR",
		"Personal search-index reminder",
		"Concern about search-index peer",
		"Old search-index task",
		"I am an AI assistant",
		"[image]",
		"plan_secret1",
		"todo_e899f5a0014b9f86",
		"todo_hidden99",
		"ix_55",
		"leak_me_1234",
		"/home/dev/repo",
		"~/.persona/hub.json",
		"kb_search",
	} {
		if strings.Contains(rendered, forbidden) {
			t.Errorf("rendered draft context leaked %q:\n%s", forbidden, rendered)
		}
	}

	// 4. includeOwnerStyle=false omits OwnerStyle cleanly.
	noStyle := BuildDraftContext(eng, snap, tasks, nil, "Alex", "English", "", loc, now, false, false, sent)
	if noStyle == nil || len(noStyle.OwnerStyle) != 0 {
		t.Fatalf("includeOwnerStyle=false should omit OwnerStyle, got %+v", noStyle)
	}
}

func TestBuildDraftContextExplicitUnknownChatIDDoesNotFallbackToSameNameChat(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

	oldChat := &kb.Chat{ID: kb.ChatID("chatconn", "chat_old"), Source: "chatconn", SourceID: "chat_old", Kind: "group", Name: "Design", LastAt: now}
	_ = store.PutChat(oldChat)
	_ = store.PutSummary(kb.KindChat, oldChat.ID, "SECRET_OLD_DESIGN_GROUP")
	_ = store.AppendMessages(oldChat, []kb.Line{{At: now.Add(-time.Hour), Sender: "我", Text: "OLD_DESIGN_STYLE"}})

	// New group has explicit chatID not in KB yet; must NOT fall back to oldChat by name.
	snap := NewItemSnapshot(
		"chatconn:item_new", "chatconn", "group", "Design", "Sam", "Hello",
		"[10:00] Sam: Hello", kb.ChatID("chatconn", "chat_brand_new"), "", "", "", now,
	)
	got := BuildDraftContext(eng, snap, nil, nil, "Alex", "English", "", time.UTC, now, false, true, AgentSends{})
	if got == nil {
		t.Fatal("expected ReplyTarget to remain populated")
	}
	if got.ChatSummary != "" || got.ExtraHistory != "" || len(got.OwnerStyle) != 0 {
		t.Fatalf("unknown explicit chatID pulled in unrelated same-name chat: %+v", got)
	}
}

func TestBuildDraftContextAmbiguousSenderAndIgnoredPerson(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

	p1 := kb.PersonID("chatconn", "u1")
	p2 := kb.PersonID("chatconn", "u2")
	pIgn := kb.PersonID("chatconn", "u_ign")
	_ = store.PutPerson(&kb.Person{ID: p1, Source: "chatconn", SourceID: "u1", Name: "Alex", Note: "Team A"})
	_ = store.PutPerson(&kb.Person{ID: p2, Source: "chatconn", SourceID: "u2", Name: "Alex", Note: "Team B"})
	_ = store.PutPerson(&kb.Person{ID: pIgn, Source: "chatconn", SourceID: "u_ign", Name: "Bot", Status: "ignored", Note: "Ignored", Projects: []string{"secret-proj"}})
	_ = store.PutProject(&kb.Project{Slug: "secret-proj", Name: "Secret", Status: "active", OneLine: "Should not load", Updated: now})

	chatID := kb.ChatID("chatconn", "grp1")
	_ = store.PutChat(&kb.Chat{ID: chatID, Source: "chatconn", SourceID: "grp1", Kind: "group", Name: "Sync", People: []string{p1, p2}})

	// Ambiguous display name without PersonID -> PersonInfo must be empty.
	snapAmb := NewItemSnapshot("chatconn:1", "chatconn", "group", "Sync", "Alex", "Ping", "Alex: Ping", chatID, "", "", "", now)
	if got := BuildDraftContext(eng, snapAmb, nil, nil, "Owner", "English", "", time.UTC, now, false, false, AgentSends{}); got == nil || got.PersonInfo != "" {
		t.Fatalf("ambiguous sender name resolved unexpectedly: %+v", got)
	}

	// Ignored person via explicit PersonID -> neither PersonInfo nor person.Projects may load.
	snapIgn := NewItemSnapshot("chatconn:2", "chatconn", "dm", "Bot", "Bot", "Alert", "Bot: Alert", "", pIgn, "", "", now)
	gotIgn := BuildDraftContext(eng, snapIgn, nil, nil, "Owner", "English", "", time.UTC, now, false, false, AgentSends{})
	if gotIgn == nil || gotIgn.PersonInfo != "" || len(gotIgn.Projects) != 0 {
		t.Fatalf("ignored person leaked info or projects: %+v", gotIgn)
	}
}

func TestBuildDraftContextMixedScriptWordBoundariesAndMultilingualEdgeCases(t *testing.T) {
	// Verify script-transition tokenization and ASCII word-boundary matching.
	tokens := extractQueryTokens("hi ray有推荐的skill吗")
	hasRay, hasSkill := false, false
	for _, tok := range tokens {
		if tok == "ray" {
			hasRay = true
		}
		if tok == "skill" {
			hasSkill = true
		}
	}
	if !hasRay || !hasSkill {
		t.Fatalf("extractQueryTokens failed on mixed CJK+ASCII: %v", tokens)
	}
	if containsTerm("array tray email accepted", "ray") || containsTerm("email", "ai") || containsTerm("accepted", "cp") {
		t.Fatal("containsTerm violated ASCII word boundary")
	}
	if !containsTerm("剩余长尾仓库计划使用ray", "ray") || !containsTerm("rollout-v2", "rollout") {
		t.Fatal("containsTerm missed valid boundary match")
	}

	// Nil KB, nil location, empty messages, missing sender, zero time -> returns nil cleanly.
	minimal := NewItemSnapshot("mail:1", "mail", "mail", "", "", "", "", "", "", "", "", time.Time{})
	if got := BuildDraftContext(nil, minimal, nil, nil, "", "", "", nil, time.Time{}, false, true, AgentSends{}); got != nil {
		t.Fatalf("expected nil for empty minimal item, got %+v", got)
	}

	// Strict rune budget truncation in clipLines (including multibyte runes).
	longText := strings.Repeat("第一行很长的测试内容\n", 40)
	for _, limit := range []int{0, 1, 2, 10, 25, 100} {
		clipped := clipLines(longText, limit)
		if rc := utf8.RuneCountInString(clipped); rc > limit {
			t.Errorf("clipLines(limit=%d) returned %d runes: %q", limit, rc, clipped)
		}
	}

	// Non-ASCII malformed day heading must not panic or produce invalid UTF-8 in ExtraHistory.
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	chatID := kb.ChatID("chatconn", "ja_chat")
	chat := &kb.Chat{ID: chatID, Source: "chatconn", SourceID: "ja_chat", Kind: "dm", Name: "Kenji", LastAt: now}
	_ = store.PutChat(chat)
	_ = store.AppendMessages(chat, []kb.Line{
		{At: now.Add(-24 * time.Hour), Sender: "Kenji", Text: "環境構築の手順を更新しました"},
		{At: now.Add(-23 * time.Hour), Sender: "Alex", Text: "AIアシスタントです。本人が確認してから返信します"},
	})
	snapJA := NewItemSnapshot("chatconn:ja1", "chatconn", "dm", "Kenji", "Kenji", "環境構築 の確認です", "[10:00] Kenji: 環境構築 の確認です", chatID, "", "", "", now)
	gotJA := BuildDraftContext(eng, snapJA, nil, nil, "Alex", "日本語", "", time.FixedZone("JST", 9*3600), now, false, true, AgentSends{})
	if gotJA == nil {
		t.Fatal("expected Japanese draft context")
	}
	if gotJA.Now != "2026-11-25 19:00 (水)" {
		t.Errorf("Japanese Now = %q, want %q", gotJA.Now, "2026-11-25 19:00 (水)")
	}
	if !strings.Contains(gotJA.ExtraHistory, "環境構築の手順を更新しました") {
		t.Errorf("Japanese ExtraHistory missing matched earlier message: %q", gotJA.ExtraHistory)
	}
	if strings.Contains(gotJA.ExtraHistory, "AIアシスタント") {
		t.Errorf("Japanese AI self-intro leaked into ExtraHistory: %q", gotJA.ExtraHistory)
	}
	if !utf8.ValidString(gotJA.ExtraHistory) {
		t.Errorf("ExtraHistory is not valid UTF-8: %q", gotJA.ExtraHistory)
	}
}

func TestBuildDraftContextConcurrentRaceSafety(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	chatID := kb.ChatID("chatconn", "race_chat")
	chat := &kb.Chat{ID: chatID, Source: "chatconn", SourceID: "race_chat", Kind: "dm", Name: "Sam", Projects: []string{"proj-race"}, LastAt: now}
	_ = store.PutChat(chat)
	_ = store.PutProject(&kb.Project{Slug: "proj-race", Name: "proj-race", Status: "active", OneLine: "Concurrency test", Updated: now})
	_ = store.AppendMessages(chat, []kb.Line{
		{At: now.Add(-2 * time.Hour), Sender: "me", Text: "On it, checking proj-race"},
	})
	snap := NewItemSnapshot("chatconn:r1", "chatconn", "dm", "Sam", "Sam", "proj-race status?", "Sam: proj-race status?", chatID, "", "", "", now)
	tasks := []TaskInput{NewTaskInput("todo_r1", "Run proj-race checks", "", "ok", "proj-race", true, false, false, time.Time{}, now)}
	sent := NewAgentSends([]connectorwire.SentAsUser{{
		ID: 1, At: now.Add(-time.Hour), Connector: "chatconn", Text: "Automated reply", MessageRef: "m_auto",
	}}, true)

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, lang := range []string{"", "English", "日本語"} {
				bg := BuildDraftContext(eng, snap, tasks, nil, "Alex", lang, "", time.UTC, now, false, true, sent)
				if bg == nil || len(bg.Projects) != 1 || len(bg.Tasks) != 1 {
					t.Errorf("unexpected concurrent result for lang=%q: %+v", lang, bg)
				}
			}
		}()
	}
	wg.Wait()
}

func TestBuildDraftContextPeerLexiconGrounding(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	chatWithHistoryID := kb.ChatID("chatconn", "peer_active")
	chatNoHistoryID := kb.ChatID("chatconn", "peer_absent")

	longChatSummary := strings.Repeat("Consolidated weekly chat overview sentence covering architecture milestones.\n", 24)
	longProjSummary := strings.Repeat("Long-horizon compressed project summary documenting architecture and roadmap.\n", 10)

	_ = store.PutProject(&kb.Project{
		Slug: "edge-sync", Name: "Edge Sync", Status: "active",
		Tagging: kb.Tagging{Importance: "P0", Relevance: 90}, Updated: now,
	})
	_ = store.PutSummary(kb.KindProject, "edge-sync", longProjSummary)

	activeChat := &kb.Chat{
		ID: chatWithHistoryID, Source: "chatconn", SourceID: "peer_active", Kind: "group",
		Name: "Edge Sync Group", Projects: []string{"edge-sync"}, LastAt: now,
	}
	_ = store.PutChat(activeChat)
	_ = store.PutSummary(kb.KindChat, chatWithHistoryID, longChatSummary)
	_ = store.AppendMessages(activeChat, []kb.Line{
		{At: now.Add(-6 * time.Hour), Sender: "Mia", Text: "Quick heads up: canary looks crisp today"},
		{At: now.Add(-5 * time.Hour), Sender: "Leo", Text: "Agreed, let's ship the hotfix right after lunch"},
		{At: now.Add(-4 * time.Hour), Sender: "Mia", Text: "Ping me once the staging smoke turns green"},
		{At: now.Add(-3 * time.Hour), Sender: "Alex", Text: "On it, watching the rollout dashboard now"},
	})

	absentChat := &kb.Chat{
		ID: chatNoHistoryID, Source: "chatconn", SourceID: "peer_absent", Kind: "dm",
		Name: "Quiet DM", Projects: []string{"edge-sync"}, LastAt: now,
	}
	_ = store.PutChat(absentChat)
	_ = store.PutSummary(kb.KindChat, chatNoHistoryID, longChatSummary)

	// (a) Even with >= 4 context lines and zero missing keywords (query repeats earlier token "edge-sync"),
	// recent peer chat turns from store.Since are still captured in ExtraHistory, and KB summary budgets tighten.
	richCtx := strings.Join([]string{
		"[13:50] Mia: Checking edge-sync metrics",
		"[13:52] Leo: edge-sync latency is stable",
		"[13:55] Mia: edge-sync rollout looks ready",
		"[13:58] Leo: Any blocker on edge-sync?",
	}, "\n")
	snapActive := NewItemSnapshot(
		"chatconn:p1", "chatconn", "group", "Edge Sync Group", "Leo",
		"Any blocker on edge-sync?", richCtx, chatWithHistoryID, "", "", "", now,
	)
	gotActive := BuildDraftContext(eng, snapActive, nil, nil, "Alex", "English", "", time.UTC, now, false, false, NewAgentSends(nil, true))
	if gotActive == nil {
		t.Fatal("expected non-nil draft context")
	}
	for _, wantPeer := range []string{
		"canary looks crisp today",
		"ship the hotfix right after lunch",
		"staging smoke turns green",
		"watching the rollout dashboard now",
	} {
		if !strings.Contains(gotActive.ExtraHistory, wantPeer) {
			t.Errorf("ExtraHistory missing recent peer turn %q:\n%s", wantPeer, gotActive.ExtraHistory)
		}
	}
	if rc := utf8.RuneCountInString(gotActive.ChatSummary); rc > draftChatSummaryLimitPeerActive {
		t.Errorf("ChatSummary with active peer chat = %d runes, want <= %d", rc, draftChatSummaryLimitPeerActive)
	}
	if len(gotActive.Projects) != 1 {
		t.Fatalf("expected 1 project, got %+v", gotActive.Projects)
	}
	if rc := utf8.RuneCountInString(gotActive.Projects[0].Summary); rc > draftProjectSummaryFocusPeer {
		t.Errorf("Project Summary with active peer chat = %d runes, want <= %d", rc, draftProjectSummaryFocusPeer)
	}

	// (b) When live peer chat history is absent (no store.Since messages and < 4 context lines),
	// full KB budgets (1600 / 500) are preserved as fallback.
	snapAbsent := NewItemSnapshot(
		"chatconn:p2", "chatconn", "dm", "Quiet DM", "Sam",
		"Any blocker on edge-sync?", "[13:58] Sam: Any blocker on edge-sync?",
		chatNoHistoryID, "", "", "", now,
	)
	gotAbsent := BuildDraftContext(eng, snapAbsent, nil, nil, "Alex", "English", "", time.UTC, now, false, false, NewAgentSends(nil, true))
	if gotAbsent == nil {
		t.Fatal("expected non-nil fallback draft context")
	}
	if gotAbsent.ExtraHistory != "" {
		t.Fatalf("expected empty ExtraHistory when chat has no history, got %q", gotAbsent.ExtraHistory)
	}
	if rc := utf8.RuneCountInString(gotAbsent.ChatSummary); rc <= draftChatSummaryLimitPeerActive || rc > draftChatSummaryLimit {
		t.Errorf("fallback ChatSummary = %d runes, want (%d, %d]", rc, draftChatSummaryLimitPeerActive, draftChatSummaryLimit)
	}
	if len(gotAbsent.Projects) != 1 {
		t.Fatalf("expected 1 fallback project, got %+v", gotAbsent.Projects)
	}
	if rc := utf8.RuneCountInString(gotAbsent.Projects[0].Summary); rc <= draftProjectSummaryFocusPeer || rc > draftProjectSummaryFocus {
		t.Errorf("fallback Project Summary = %d runes, want (%d, %d]", rc, draftProjectSummaryFocusPeer, draftProjectSummaryFocus)
	}

	// (c) Trivial acks ("ok", "收到") or unreadable sent-as-user ledger (agentSent.unread) MUST NOT
	// tighten KB summaries, and short acks already in itemContext must not be duplicated into ExtraHistory.
	trivialChatID := kb.ChatID("chatconn", "peer_trivial")
	trivialChat := &kb.Chat{
		ID: trivialChatID, Source: "chatconn", SourceID: "peer_trivial", Kind: "dm",
		Name: "Trivial Ack DM", Projects: []string{"edge-sync"}, LastAt: now,
	}
	_ = store.PutChat(trivialChat)
	_ = store.PutSummary(kb.KindChat, trivialChatID, longChatSummary)
	_ = store.AppendMessages(trivialChat, []kb.Line{
		{At: now.Add(-2 * time.Hour), Sender: "Sam", Text: "收到"},
		{At: now.Add(-1 * time.Hour), Sender: "Sam", Text: "ok"},
	})
	snapTrivial := NewItemSnapshot(
		"chatconn:p3", "chatconn", "dm", "Trivial Ack DM", "Sam",
		"edge-sync status?", "[13:55] Sam: ok\n[13:58] Sam: edge-sync status?",
		trivialChatID, "", "", "", now,
	)
	gotTrivial := BuildDraftContext(eng, snapTrivial, nil, nil, "Alex", "English", "", time.UTC, now, false, false, NewAgentSends(nil, true))
	if gotTrivial == nil || len(gotTrivial.Projects) != 1 {
		t.Fatalf("expected trivial ack draft context, got %+v", gotTrivial)
	}
	if strings.Contains(gotTrivial.ExtraHistory, "] Sam: ok") {
		t.Errorf("short message \"ok\" already in itemContext must be deduplicated from ExtraHistory:\n%s", gotTrivial.ExtraHistory)
	}
	if rc := utf8.RuneCountInString(gotTrivial.ChatSummary); rc <= draftChatSummaryLimitPeerActive || rc > draftChatSummaryLimit {
		t.Errorf("trivial ack ChatSummary must keep full budget, got %d runes", rc)
	}
	if rc := utf8.RuneCountInString(gotTrivial.Projects[0].Summary); rc <= draftProjectSummaryFocusPeer || rc > draftProjectSummaryFocus {
		t.Errorf("trivial ack Project Summary must keep full budget, got %d runes", rc)
	}

	// agentSent.unread == true must fail closed and keep full KB budgets even with 4+ context lines.
	gotUnread := BuildDraftContext(eng, snapActive, nil, nil, "Alex", "English", "", time.UTC, now, false, false, NewAgentSends(nil, false))
	if gotUnread == nil || len(gotUnread.Projects) != 1 {
		t.Fatalf("expected unread-ledger draft context, got %+v", gotUnread)
	}
	if rc := utf8.RuneCountInString(gotUnread.ChatSummary); rc <= draftChatSummaryLimitPeerActive || rc > draftChatSummaryLimit {
		t.Errorf("unread-ledger ChatSummary must keep full budget, got %d runes", rc)
	}
	if rc := utf8.RuneCountInString(gotUnread.Projects[0].Summary); rc <= draftProjectSummaryFocusPeer || rc > draftProjectSummaryFocus {
		t.Errorf("unread-ledger Project Summary must keep full budget, got %d runes", rc)
	}

	// (d) Rune budget priority: 6 long old keyword-matched lines + 4 newest peer turns must reserve
	// rune budget for all 4 newest peer turns FIRST, then include older keyword lines in remaining budget,
	// and output everything in chronological order within draftExtraHistoryLimit.
	budgetChatID := kb.ChatID("chatconn", "peer_budget")
	budgetChat := &kb.Chat{
		ID: budgetChatID, Source: "chatconn", SourceID: "peer_budget", Kind: "group",
		Name: "Budget Group", Projects: []string{"edge-sync"}, LastAt: now,
	}
	_ = store.PutChat(budgetChat)
	pad := strings.Repeat("detailed rollout investigation note ", 5) // ~180 runes
	_ = store.AppendMessages(budgetChat, []kb.Line{
		{At: now.Add(-12 * time.Hour), Sender: "Sam", Text: "Old kw-1 fluxgate " + pad},
		{At: now.Add(-11 * time.Hour), Sender: "Sam", Text: "Old kw-2 fluxgate " + pad},
		{At: now.Add(-10 * time.Hour), Sender: "Sam", Text: "Old kw-3 fluxgate " + pad},
		{At: now.Add(-9 * time.Hour), Sender: "Sam", Text: "Old kw-4 fluxgate " + pad},
		{At: now.Add(-8 * time.Hour), Sender: "Sam", Text: "Old kw-5 fluxgate " + pad},
		{At: now.Add(-7 * time.Hour), Sender: "Sam", Text: "Old kw-6 fluxgate " + pad},
		{At: now.Add(-4 * time.Hour), Sender: "Mia", Text: "Newest peer turn 1: canary traffic shifted cleanly over here."},
		{At: now.Add(-3 * time.Hour), Sender: "Leo", Text: "Newest peer turn 2: error budget looks flat since noon."},
		{At: now.Add(-2 * time.Hour), Sender: "Mia", Text: "Newest peer turn 3: let's hold the batch migration until five."},
		{At: now.Add(-1 * time.Hour), Sender: "Alex", Text: "Newest peer turn 4: sounds right, I will keep an eye on alerts."},
	})
	snapBudget := NewItemSnapshot(
		"chatconn:p4", "chatconn", "group", "Budget Group", "Mia",
		"Can we revisit fluxgate?", strings.Join([]string{
			"[13:50] Mia: checking live dashboards",
			"[13:52] Leo: latency p99 stays calm",
			"[13:55] Mia: rollout guardrails green",
			"[13:58] Mia: Can we revisit fluxgate?",
		}, "\n"),
		budgetChatID, "", "", "", now,
	)
	gotBudget := BuildDraftContext(eng, snapBudget, nil, nil, "Alex", "English", "", time.UTC, now, false, false, NewAgentSends(nil, true))
	if gotBudget == nil {
		t.Fatal("expected non-nil budget draft context")
	}
	if rc := utf8.RuneCountInString(gotBudget.ExtraHistory); rc > draftExtraHistoryLimit {
		t.Errorf("ExtraHistory exceeded rune cap: %d > %d", rc, draftExtraHistoryLimit)
	}
	lastPos := -1
	for _, want := range []string{
		"Old kw-6 fluxgate",
		"Newest peer turn 1:",
		"Newest peer turn 2:",
		"Newest peer turn 3:",
		"Newest peer turn 4:",
	} {
		idx := strings.Index(gotBudget.ExtraHistory, want)
		if idx < 0 {
			t.Fatalf("ExtraHistory dropped %q:\n%s", want, gotBudget.ExtraHistory)
		}
		if idx <= lastPos {
			t.Fatalf("ExtraHistory is not in chronological order around %q:\n%s", want, gotBudget.ExtraHistory)
		}
		lastPos = idx
	}
}

func TestBuildDraftContextProvenanceIDFirstFallbackStyleAndPeerLexiconGuard(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)

	longChatSummary := strings.Repeat("Consolidated weekly chat overview sentence covering architecture milestones.\n", 24)
	if _, err := eng.Ingest(context.Background(), richTestKBSource{name: "lark"}, kb.SourceChat{
		ID: "f_style", Name: "Jordan", Kind: "dm",
	}, []kb.SourceMessage{
		// Persona sent message whose archived text drifted from ledger text (same MessageRef).
		{ID: "om_drift", At: now.Add(-20 * time.Minute), Text: "好的，这边已经同步了最新排期详情（附链接）", Mine: true},
		// Substantial Persona bot reply (must NOT shrink chat summary budget via hasSubstantialPeerLexicon).
		{ID: "om_bot_long", At: now.Add(-15 * time.Minute), SenderID: "u_bot", SenderName: "PersonaBot", Text: "Detailed automated rollout summary and deployment verification checklist completed cleanly.", Mine: false},
		// Persona sent "收到", human sent "收到" 1 minute later with distinct same-namespace ID.
		{ID: "om_persona_ack", At: now.Add(-11 * time.Minute), Text: "收到", Mine: true},
		{ID: "om_human_ack", At: now.Add(-10 * time.Minute), Text: "收到", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	chatID := kb.ChatID("lark", "f_style")
	_ = store.PutSummary(kb.KindChat, chatID, longChatSummary)

	sends := NewAgentSends([]connectorwire.SentAsUser{
		{ID: 1, At: now.Add(-11 * time.Minute), Connector: "lark", MessageRef: "om_persona_ack", OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel, Text: "收到"},
		{ID: 2, At: now.Add(-20 * time.Minute), Connector: "lark", MessageRef: "om_drift", OriginKind: connectorwire.SentOriginMain, Authored: proto.SentAuthoredModel, Text: "好的，这边已经同步了最新排期详情"},
		{ID: 3, At: now.Add(-15 * time.Minute), Connector: "larkcli", MessageRef: "om_bot_long", OriginKind: connectorwire.SentOriginLeader, Target: json.RawMessage(`{"identity":"bot"}`), Text: "Detailed automated rollout summary and deployment verification checklist completed cleanly."},
		{ID: 4, At: now.Add(-5 * time.Minute), Connector: "lark", MessageRef: "om_unarch_1", OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel, Text: "Third unarchived automated Persona follow-up with plenty of words for lexicon guard testing."},
	}, true)

	snap := NewItemSnapshot(
		"lark:f_style:1", "lark", "dm", "Jordan", "Jordan",
		"进展如何？", "[14:00] Jordan：进展如何？", chatID, "", "", "", now,
	)
	got := BuildDraftContext(eng, snap, nil, nil, "Alex", "", "", time.UTC, now, false, true, sends)
	if got == nil {
		t.Fatal("expected non-nil draft context")
	}

	// Consumer B: fallback OwnerStyle retains ONLY human "收到" (distinct ID), excludes drifted Persona message + Persona ack + Persona long turns!
	if !slices.Equal(got.OwnerStyle, []string{"收到"}) {
		t.Fatalf("fallback OwnerStyle = %v, want only human [\"收到\"]", got.OwnerStyle)
	}

	// Consumer A: ExtraHistory keeps all turns with explicit provenance tags, zero duplicates.
	for _, want := range []string{
		"[Sent by Persona · inbox_agent · user]：收到",
		"我：收到",
		"[Sent by Persona · main · user]：好的，这边已经同步了最新排期详情（附链接）",
		"[Sent by Persona · leader · bot]：Detailed automated rollout summary",
		"[Sent by Persona · inbox_agent · user]：Third unarchived automated Persona follow-up",
	} {
		if !strings.Contains(got.ExtraHistory, want) {
			t.Errorf("ExtraHistory missing %q:\n%s", want, got.ExtraHistory)
		}
	}
	if strings.Count(got.ExtraHistory, "好的，这边已经同步了最新排期详情") != 1 {
		t.Errorf("drifted Persona message was duplicated in ExtraHistory:\n%s", got.ExtraHistory)
	}

	// Rule A4: Persona-tagged turns do NOT trigger hasSubstantialPeerLexicon -> full chat summary budget kept!
	if rc := utf8.RuneCountInString(got.ChatSummary); rc <= draftChatSummaryLimitPeerActive || rc > draftChatSummaryLimit {
		t.Errorf("Persona-only ExtraHistory shrank ChatSummary budget: got %d runes, want (%d, %d]",
			rc, draftChatSummaryLimitPeerActive, draftChatSummaryLimit)
	}

	// P1-1: unarchived Persona send made >2 min after snap.UpdatedAt (but <= now) MUST appear in Draft ExtraHistory.
	snapOlder := NewItemSnapshot(
		"lark:f_style:2", "lark", "dm", "Jordan", "Jordan",
		"进展如何？", "[13:50] Jordan：进展如何？", chatID, "", "", "", now.Add(-10*time.Minute),
	)
	lateSends := NewAgentSends([]connectorwire.SentAsUser{{
		ID: 88, At: now.Add(-2 * time.Minute), Connector: "lark", MessageRef: "om_draft_after_updated_at",
		OriginKind: connectorwire.SentOriginInboxAgent, Authored: proto.SentAuthoredModel,
		Text: "Draft follow-up sent 8 minutes after incoming item arrived",
	}}, true)
	gotLate := BuildDraftContext(eng, snapOlder, nil, nil, "Alex", "English", "", time.UTC, now, false, true, lateSends)
	if gotLate == nil || !strings.Contains(gotLate.ExtraHistory, "Draft follow-up sent 8 minutes after incoming item arrived") {
		t.Fatalf("BuildDraftContext dropped unarchived Persona send made >2m after snap.UpdatedAt: %+v", gotLate)
	}

	// P2-5: retention floor & styleSafe=false enforce fail-closed fallback OwnerStyle without hiding ExtraHistory.
	gotUnsafe := BuildDraftContext(eng, snap, nil, nil, "Alex", "", "", time.UTC, now, false, true, NewAgentSendsWithPolicy(nil, true, time.Time{}, false))
	if gotUnsafe == nil || len(gotUnsafe.OwnerStyle) != 0 || gotUnsafe.ExtraHistory == "" {
		t.Fatalf("styleSafe=false must omit fallback OwnerStyle while retaining ExtraHistory: %+v", gotUnsafe)
	}
}
