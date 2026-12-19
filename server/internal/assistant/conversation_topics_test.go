//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/topics"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

var conversationTopicTestAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func conversationTopicRow(id, title, status string) db.AssistantConversationTopicRow {
	return db.AssistantConversationTopicRow{LogicalConversationID: "conversation-a", ID: id, Title: title, Status: status,
		SourceItemID: "item-1", UpdatedAt: conversationTopicTestAt}
}

func TestConversationTopicsPreviouslyVerifiedHandoffSurvivesLinkChanges(t *testing.T) {
	old := conversationTopicRow("topic-a", "Hand off the release", "handed_off")
	old.TodoID = "todo-missing-now"
	old.SourceItemID = "item-old"
	current := &db.AssistantConversationTopicSnapshot{Topics: []db.AssistantConversationTopicRow{old}}
	proof := (withKnowledge(&Service{})).topics().ProofFromItems(t.Context(), topics.ConversationTopicResolved{}, current, old, nil)
	if proof != "todo" {
		t.Fatalf("an already verified to-do handoff was rejudged by its later deletion: %q", proof)
	}
	old.TodoID = ""
	old.TargetConversationID = "conversation-b"
	current.Topics[0] = old
	proof = (withKnowledge(&Service{})).topics().ProofFromItems(t.Context(), topics.ConversationTopicResolved{}, current, old, nil)
	if proof != "delivered" {
		t.Fatalf("an already verified conversation handoff left the incremental page: %q", proof)
	}
}

func TestConversationTopicsPagedHistoryBudgetRewindsCoverage(t *testing.T) {
	s, _, _, runtime, _ := conversationTopicIntegrationFixture(t)
	after := 0
	items := make([]proto.Item, logicalPageLimit(historyParams{After: &after})+1)
	for i := range items {
		items[i] = proto.Item{ID: fmt.Sprintf("item-%d", i+1), Seq: i + 1, Role: "user", Kind: proto.KindText,
			Text: strings.Repeat("x", topics.ItemRunes)}
	}
	runtime.items = items
	resolved, err := s.topics().ResolveTopics(t.Context(), "server", "side-chat")
	if err != nil {
		t.Fatal(err)
	}
	history, err := s.topics().ReadHistory(t.Context(), resolved, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, truncated, budgetCutoff := topics.TopicMaterials(items)
	if !truncated || budgetCutoff == 0 {
		t.Fatalf("test input did not exceed the rune budget: cutoff=%d", budgetCutoff)
	}
	if history.ThroughSeq >= budgetCutoff || history.ThroughSeq != budgetCutoff-1 {
		t.Fatalf("coverage = (%q, %d), budget cutoff = %d", history.ThroughID, history.ThroughSeq, budgetCutoff)
	}
	runtime.mu.Lock()
	reads := runtime.reads
	runtime.mu.Unlock()
	if reads < 2 {
		t.Fatalf("test input used %d page(s), want a paginated read", reads)
	}
}

func TestConversationTopicsHistoryNotReadyClassification(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		ctx := i18n.With(t.Context(), lang)
		if !isConversationTopicHistoryNotReady(ctx, logicalRefusal(ctx, "missing_generation")) {
			t.Fatalf("missing_generation (%s) not classified as transient history-not-ready", lang)
		}
		// Even a plain rpc.Error carrying the localized message or raw code is recognized.
		if !isConversationTopicHistoryNotReady(ctx, &rpc.Error{Code: CodeBadRequest, Message: i18n.T(lang, "assistant-conversation_segments.missing_generation")}) {
			t.Fatalf("localized rpc missing_generation (%s) not classified", lang)
		}
	}
	for _, err := range []error{
		errHistoryGenerationUnavailable,
		fmt.Errorf("wrapped: %w", errHistoryGenerationUnavailable),
		db.ErrConversationHistoryChanged,
		db.ErrConversationSwitchBusy,
		&rpc.Error{Code: "missing_generation", Message: "history not ready"},
	} {
		if !isConversationTopicHistoryNotReady(t.Context(), err) {
			t.Fatalf("expected transient history-not-ready for %v", err)
		}
	}
	for _, err := range []error{
		nil,
		errors.New("machine offline"),
		logicalRefusal(t.Context(), "unavailable"),
		db.ErrConversationDeleted,
		&rpc.Error{Code: codeSessionNotFound, Message: "session not found"},
	} {
		if isConversationTopicHistoryNotReady(t.Context(), err) {
			t.Fatalf("non-transient error %v misclassified as history-not-ready", err)
		}
	}
}

func TestConversationTopicsInvalidationIsConversationContent(t *testing.T) {
	if !conversationContentEvent(string(assistantwire.ConversationTopicsChanged)) {
		t.Fatal("a deleted conversation could replay its review invalidation")
	}
}

type fakeTopicContextStore struct {
	Store
	logicals   map[[2]string]*db.LogicalConversation
	boards     map[db.AssistantConversationTopicKey]*db.AssistantConversationTopicSnapshot
	logicalErr error
	topicsErr  error
}

func (f *fakeTopicContextStore) LogicalConversation(_ context.Context, machine, session string) (*db.LogicalConversation, error) {
	if f.logicalErr != nil {
		return nil, f.logicalErr
	}
	return f.logicals[[2]string{machine, session}], nil
}

func (f *fakeTopicContextStore) AssistantConversationTopics(_ context.Context, key db.AssistantConversationTopicKey) (*db.AssistantConversationTopicSnapshot, error) {
	if f.topicsErr != nil {
		return nil, f.topicsErr
	}
	return f.boards[key], nil
}

func topicContextFixture(t *testing.T, locale string) (*Service, *fakeHub, *fakeTopicContextStore) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.hello.Locale = locale
	f.settings = &Settings{
		MachineID:                     "server",
		Main:                          "main-chat",
		Leaders:                       []string{"lead-chat"},
		BackgroundSupervisor:          "bg-chat",
		BackgroundSupervisorMachineID: "server",
		ConversationTopicsContext:     new(true), // these tests cover the opt-in behaviour (#24589)
	}
	f.setSessions("server",
		proto.Session{MachineID: "server", SessionID: "main-chat", Assistant: true, Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "lead-chat", Assistant: true, Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "side-chat", Assistant: true, Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "bg-chat", Assistant: true, Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "server", SessionID: "health-chat", Assistant: true, Space: SpaceHealth, Cwd: "/home/u/.persona/health"},
		proto.Session{MachineID: "server", SessionID: "quiet-chat", Assistant: true, Space: "quiet", Cwd: "/home/u/.persona/tracks/quiet"},
	)
	st := &fakeTopicContextStore{
		Store:    &memStore{},
		logicals: map[[2]string]*db.LogicalConversation{},
		boards:   map[db.AssistantConversationTopicKey]*db.AssistantConversationTopicSnapshot{},
	}
	s := newServiceOn(t, f, st)
	s.live.mu.Lock()
	s.live.snap = &prompts.Snapshot{Now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC), Zone: "UTC"}
	s.live.at = time.Now()
	s.live.mu.Unlock()
	return s, f, st
}

func addLogicalTopicBoard(st *fakeTopicContextStore, machine, space, logicalID string, aliasSession string, topics []db.AssistantConversationTopicRow) {
	lc := &db.LogicalConversation{MachineID: machine, SessionID: logicalID}
	st.logicals[[2]string{machine, logicalID}] = lc
	if aliasSession != "" {
		st.logicals[[2]string{machine, aliasSession}] = lc
	}
	key := db.AssistantConversationTopicKey{MachineID: machine, Space: space, LogicalConversationID: logicalID}
	st.boards[key] = &db.AssistantConversationTopicSnapshot{
		Board: db.AssistantConversationTopicBoardRow{
			LogicalConversationID: logicalID,
			MachineID:             machine,
			Space:                 space,
			Version:               1,
			Freshness:             "fresh",
			UpdatedAt:             time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		},
		Topics: topics,
	}
}

func TestConversationTopicsContextEmptyAndDeletedZeroCost(t *testing.T) {
	ctx := context.Background()

	// 1. Store without conversationTopicContextStore emits nothing.
	fPlain := newFakeHub().withMachine()
	fPlain.settings = &Settings{MachineID: "server", Main: "main-chat", ConversationTopicsContext: new(true)}
	sPlain := newServiceOn(t, fPlain, &memStore{})
	sPlain.live.mu.Lock()
	sPlain.live.snap, sPlain.live.at = &prompts.Snapshot{Now: time.Now(), Zone: "UTC"}, time.Now()
	sPlain.live.mu.Unlock()
	if sec := sPlain.topics().Section(ctx, "server", "main-chat", ""); sec != "" {
		t.Fatalf("incapable store must emit empty section, got %q", sec)
	}

	// 2. Capable store with no board emits nothing.
	s, _, st := topicContextFixture(t, "zh-Hans")
	baseline := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"}).Text
	if strings.Contains(baseline, "当前对话议题") {
		t.Fatalf("chat without board must emit 0 bytes of topics, got:\n%s", baseline)
	}

	// 3. Board with only tombstoned (deleted) topics emits nothing (0 bytes).
	delAt := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "t1", Title: "Deleted pending", Status: "needs_action", DeletedAt: &delAt, UpdatedAt: delAt},
		{LogicalConversationID: "main-chat", ID: "t2", Title: "Deleted resolved", Status: "resolved", Resolution: "Done", DeletedAt: &delAt, UpdatedAt: delAt},
	})
	withDeleted := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"}).Text
	if strings.Contains(withDeleted, "当前对话议题") || strings.Contains(withDeleted, "Deleted pending") {
		t.Fatalf("all-deleted board must emit 0 bytes, got:\n%s", withDeleted)
	}
}

func TestConversationTopicsContextIsolationAndCleanRound(t *testing.T) {
	ctx := context.Background()
	s, _, st := topicContextFixture(t, "English")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

	// Main chat has its own topic; side chat has a different topic (and switched segment alias).
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "m1", Title: "Main secret pending", Status: "needs_action", UpdatedAt: now},
	})
	addLogicalTopicBoard(st, "server", "", "side-chat", "side-seg-2", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "side-chat", ID: "s1", Title: "Side own topic", Status: "needs_action", UpdatedAt: now},
	})
	// Health track chat has its own board in space "health", plus a decoy board in space "" for the same ID.
	addLogicalTopicBoard(st, "server", "health", "health-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-chat", ID: "h1", Title: "Health checkup follow-up", Status: "needs_action", UpdatedAt: now},
	})
	addLogicalTopicBoard(st, "server", "", "health-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-chat", ID: "h-main-decoy", Title: "Main space decoy", Status: "needs_action", UpdatedAt: now},
	})
	// Quiet track with Context="none" must stay empty even if a board exists.
	s.trackReg.mu.Lock()
	s.trackReg.list = append(s.builtinTracks(), trackEntry{
		Slug:   "quiet",
		Title:  "Quiet",
		Config: assistantwire.TrackKindConfig{Context: "none"},
	})
	s.trackReg.at = time.Now()
	s.trackReg.mu.Unlock()
	addLogicalTopicBoard(st, "server", "quiet", "quiet-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "quiet-chat", ID: "q1", Title: "Quiet board topic", Status: "needs_action", UpdatedAt: now},
	})
	// Background supervisor decoy board must never inject.
	addLogicalTopicBoard(st, "server", "", "bg-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "bg-chat", ID: "b1", Title: "Background decoy", Status: "needs_action", UpdatedAt: now},
	})

	// 1. Main chat sees only its own topic.
	mainCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"}).Text
	if !strings.Contains(mainCtx, "Main secret pending") {
		t.Fatalf("main chat missing own topic:\n%s", mainCtx)
	}
	for _, leak := range []string{"Side own topic", "Health checkup follow-up", "Quiet board topic"} {
		if strings.Contains(mainCtx, leak) {
			t.Fatalf("main chat leaked %q:\n%s", leak, mainCtx)
		}
	}

	// 2. Side chat (and its switched segment ID) sees only its own topic.
	sideCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "side-chat"}).Text
	if !strings.Contains(sideCtx, "Side own topic") || strings.Contains(sideCtx, "Main secret pending") {
		t.Fatalf("side chat isolation failed:\n%s", sideCtx)
	}
	if segSec := s.topics().Section(ctx, "server", "side-seg-2", ""); !strings.Contains(segSec, "Side own topic") {
		t.Fatalf("switched execution segment failed to resolve logical board: %q", segSec)
	}

	// 3. Health track conversation sees ONLY its own health-space board, never main-space decoy or main chat.
	healthCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "health-chat"}).Text
	if !strings.Contains(healthCtx, "Health checkup follow-up") {
		t.Fatalf("health track missing its own topic:\n%s", healthCtx)
	}
	for _, leak := range []string{"Main secret pending", "Main space decoy", "Side own topic"} {
		if strings.Contains(healthCtx, leak) {
			t.Fatalf("health track leaked %q:\n%s", leak, healthCtx)
		}
	}

	// 4. Track with context=none stays empty.
	quietCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "quiet-chat"}).Text
	if quietCtx != "" {
		t.Fatalf("track with context=none must stay empty, got:\n%s", quietCtx)
	}

	// 5. Unknown-space conversation (mainKnown == false) gets no topics.
	addLogicalTopicBoard(st, "server", "", "unknown-space-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "unknown-space-chat", ID: "u1", Title: "Unknown space decoy", Status: "needs_action", UpdatedAt: now},
	})
	unknownCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "unknown-space-chat"}).Text
	if strings.Contains(unknownCtx, "Unknown space decoy") {
		t.Fatalf("unknown-space session must not inject main-space topics:\n%s", unknownCtx)
	}

	// 6. Background supervisor gets no topics.
	bgCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "bg-chat"}).Text
	if strings.Contains(bgCtx, "Background decoy") {
		t.Fatalf("background supervisor must not inject topics:\n%s", bgCtx)
	}

	// 7. Granted cleanRound scheduled turn gets 0 topics even on a session that has a board.
	s.schedule().SchedState().Mu.Lock()
	if s.schedule().SchedState().Clean == nil {
		s.schedule().SchedState().Clean = map[string]string{}
	}
	s.schedule().SchedState().Clean["main-chat"] = "sched-task-1"
	s.schedule().SchedState().Mu.Unlock()
	cleanCtx := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"}).Text
	if strings.Contains(cleanCtx, "Main secret pending") || strings.Contains(cleanCtx, "Conversation topics") {
		t.Fatalf("cleanRound must never inject conversation topics:\n%s", cleanCtx)
	}
	s.schedule().SchedState().Mu.Lock()
	delete(s.schedule().SchedState().Clean, "main-chat")
	s.schedule().SchedState().Mu.Unlock()

	// 8. Direction firstAfterClear turn gets no topics.
	clearCtx := context.WithValue(ctx, directionClearFirstTurnKey{}, true)
	afterClear := s.Context(clearCtx, ContextParams{MachineID: "server", SessionID: "main-chat"}).Text
	if strings.Contains(afterClear, "Main secret pending") {
		t.Fatalf("firstAfterClear must not inject conversation topics:\n%s", afterClear)
	}
}

func TestConversationTopicsContextFailOpenOnDBError(t *testing.T) {
	ctx := context.Background()
	s, _, st := topicContextFixture(t, "English")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "m1", Title: "Pending work", Status: "needs_action", UpdatedAt: now},
	})

	// Error reading topic board: fail open, live snapshot still returned, no topics section, no fake empty state.
	st.topicsErr = errors.New("postgres temporarily unavailable")
	res := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"})
	if res.Text == "" {
		t.Fatal("DB error must not block live context snapshot")
	}
	if strings.Contains(res.Text, "Conversation topics") || strings.Contains(res.Text, "Pending work") {
		t.Fatalf("DB error must omit topics section without fabricating state:\n%s", res.Text)
	}

	// Error resolving logical conversation: same fail-open behavior.
	st.topicsErr = nil
	st.logicalErr = errors.New("logical lookup timeout")
	res = s.Context(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"})
	if res.Text == "" {
		t.Fatal("logical lookup error must not block live context snapshot")
	}
	if strings.Contains(res.Text, "Conversation topics") || strings.Contains(res.Text, "Pending work") {
		t.Fatalf("logical lookup error must omit topics section:\n%s", res.Text)
	}
}

func TestConversationTopicsContextCompactionRecoveryNoDuplication(t *testing.T) {
	ctx := context.Background()
	s, _, st := topicContextFixture(t, "English")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "t1", Title: "Finalize travel itinerary", Status: "needs_action", UpdatedAt: now},
		{LogicalConversationID: "main-chat", ID: "t2", Title: "Book flight", Status: "resolved", Resolution: "Booked morning flight", UpdatedAt: now.Add(-time.Minute)},
	})

	// 1. Normal post-compaction turn (RecoveryOnly == false):
	//    Live snapshot carries the topics section; Recovery must NOT duplicate it.
	normal := s.Context(ctx, ContextParams{
		MachineID:  "server",
		SessionID:  "main-chat",
		RecoveryID: "chk-normal",
	})
	if !strings.Contains(normal.Text, "Finalize travel itinerary") || !strings.Contains(normal.Text, "Book flight — Booked morning flight") {
		t.Fatalf("live post-compaction snapshot missing topics:\n%s", normal.Text)
	}
	if normal.Recovery == "" {
		t.Fatal("expected compact recovery block on post-compaction turn")
	}
	if strings.Contains(normal.Recovery, "Finalize travel itinerary") || strings.Contains(normal.Recovery, "conversation/main-chat/topics") {
		t.Fatalf("normal post-compaction turn duplicated topics in compact recovery:\n%s", normal.Recovery)
	}

	// 2. Native mid-turn compaction hook (RecoveryOnly == true):
	//    No live snapshot is returned; Recovery carries bounded [state | conversation/main-chat/topics].
	hook := s.Context(ctx, ContextParams{
		MachineID:    "server",
		SessionID:    "main-chat",
		RecoveryID:   "chk-hook",
		RecoveryOnly: true,
	})
	if hook.Text != "" {
		t.Fatalf("RecoveryOnly must not return live snapshot text, got:\n%s", hook.Text)
	}
	unescaped := html.UnescapeString(hook.Recovery)
	if !strings.Contains(unescaped, "[state | conversation/main-chat/topics]") ||
		!strings.Contains(unescaped, "Finalize travel itinerary") ||
		!strings.Contains(unescaped, "Book flight — Booked morning flight") {
		t.Fatalf("RecoveryOnly hook missing bounded conversation topics state:\n%s", unescaped)
	}
	if len(hook.Recovery) > compactRecoveryBytes || !utf8.ValidString(hook.Recovery) {
		t.Fatalf("RecoveryOnly exceeded compact recovery budget: len=%d", len(hook.Recovery))
	}

	// 3. RecoveryOnly on DB failure still fails open and produces a valid recovery block without topics.
	st.topicsErr = errors.New("db down")
	hookErr := s.Context(ctx, ContextParams{
		MachineID:    "server",
		SessionID:    "main-chat",
		RecoveryID:   "chk-hook-err",
		RecoveryOnly: true,
	})
	if hookErr.Recovery == "" || strings.Contains(hookErr.Recovery, "conversation/main-chat/topics") {
		t.Fatalf("RecoveryOnly DB error must fail open cleanly:\n%s", hookErr.Recovery)
	}
}

func TestConversationTopicsRecoveryOnlyNonMainSpaceAndIsolation(t *testing.T) {
	ctx := context.Background()
	s, _, st := topicContextFixture(t, "English")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

	// Main-space board for backward compatibility check.
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "m1", Title: "Main pending item", Status: "needs_action", UpdatedAt: now},
	})
	// Non-main space ("health") conversation with a switched segment alias AND a main-space decoy board.
	addLogicalTopicBoard(st, "server", SpaceHealth, "health-chat", "health-seg-2", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-chat", ID: "h1", Title: "Review lab results", Status: "needs_action", UpdatedAt: now},
	})
	addLogicalTopicBoard(st, "server", "", "health-chat", "health-seg-2", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-chat", ID: "h-decoy", Title: "Main space decoy for health", Status: "needs_action", UpdatedAt: now},
	})
	s.noteConversationSpaces(ctx, []db.ConversationSpace{
		{MachineID: "server", SessionID: "health-chat", Space: SpaceHealth},
	})

	// Non-main space ("health") todo worker session with compaction recovery budget AND a main-space decoy board.
	addLogicalTopicBoard(st, "server", SpaceHealth, "health-worker", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-worker", ID: "hw1", Title: "Track workout plan", Status: "needs_action", UpdatedAt: now},
	})
	addLogicalTopicBoard(st, "server", "", "health-worker", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "health-worker", ID: "hw-decoy", Title: "Main space decoy for worker", Status: "needs_action", UpdatedAt: now},
	})
	s.noteConversationSpaces(ctx, []db.ConversationSpace{
		{MachineID: "server", SessionID: "health-worker", Space: SpaceHealth},
	})
	s.todos.mu.Lock()
	s.todos.loaded = true
	s.todos.todos["todo-health"] = &Todo{
		ID:        "todo-health",
		Title:     "Health routine",
		Stage:     "develop",
		UpdatedAt: now,
		Agents:    []TodoAgent{{MachineID: "server", SessionID: "health-worker"}},
	}
	s.todos.activeBySession[[2]string{"server", "health-worker"}] = "todo-health"
	s.todos.mu.Unlock()

	// Track with context=none must omit topics even on RecoveryOnly hooks.
	s.trackReg.mu.Lock()
	s.trackReg.list = append(s.builtinTracks(), trackEntry{
		Slug:   "quiet",
		Title:  "Quiet",
		Config: assistantwire.TrackKindConfig{Context: "none"},
	})
	s.trackReg.at = time.Now()
	s.trackReg.mu.Unlock()
	addLogicalTopicBoard(st, "server", "quiet", "quiet-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "quiet-chat", ID: "q1", Title: "Quiet topic", Status: "needs_action", UpdatedAt: now},
	})
	// Unknown-space and background supervisor sessions must fail closed.
	addLogicalTopicBoard(st, "server", "", "unknown-space-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "unknown-space-chat", ID: "u1", Title: "Unknown space decoy", Status: "needs_action", UpdatedAt: now},
	})
	addLogicalTopicBoard(st, "server", "", "bg-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "bg-chat", ID: "b1", Title: "Background decoy", Status: "needs_action", UpdatedAt: now},
	})

	// 1. End-to-end RecoveryOnly Context() for a non-main space todo worker injects its health-space board, never the "" decoy.
	workerHook := s.Context(ctx, ContextParams{
		MachineID:    "server",
		SessionID:    "health-worker",
		RecoveryID:   "chk-health-worker",
		RecoveryOnly: true,
	})
	if workerHook.Text != "" {
		t.Fatalf("RecoveryOnly must not return live snapshot text, got:\n%s", workerHook.Text)
	}
	unescaped := html.UnescapeString(workerHook.Recovery)
	if !strings.Contains(unescaped, "[state | conversation/health-worker/topics]") ||
		!strings.Contains(unescaped, "Track workout plan") {
		t.Fatalf("non-main space RecoveryOnly hook missing health-space topics:\n%s", unescaped)
	}
	if strings.Contains(unescaped, "Main space decoy for worker") || strings.Contains(unescaped, "Main pending item") {
		t.Fatalf("non-main space RecoveryOnly hook leaked main-space board:\n%s", unescaped)
	}

	// 2. Direct conversationTopicsRecoveryEntry hits non-main space via noted/listed session, Cwd, and switched segment alias.
	for _, tc := range []struct {
		name string
		p    ContextParams
	}{
		{"noted/listed session", ContextParams{MachineID: "server", SessionID: "health-chat"}},
		{"cwd fallback", ContextParams{MachineID: "server", SessionID: "health-seg-2", Cwd: "/home/u/.persona/health"}},
		{"switched segment via logicalConversationSpace", ContextParams{MachineID: "server", SessionID: "health-seg-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry, ok := s.topics().RecoveryEntry(ctx, tc.p)
			if !ok {
				t.Fatalf("expected health-space recovery entry for %+v", tc.p)
			}
			if entry.Source != "conversation/health-chat/topics" || !strings.Contains(entry.Text, "Review lab results") {
				t.Fatalf("unexpected recovery entry: %+v", entry)
			}
			if strings.Contains(entry.Text, "Main space decoy for health") {
				t.Fatalf("recovery entry leaked main-space decoy: %+v", entry)
			}
		})
	}

	// 3. Main space stays backward compatible.
	mainEntry, ok := s.topics().RecoveryEntry(ctx, ContextParams{MachineID: "server", SessionID: "main-chat"})
	if !ok || mainEntry.Source != "conversation/main-chat/topics" || !strings.Contains(mainEntry.Text, "Main pending item") {
		t.Fatalf("main-space recovery entry = (%+v, %v)", mainEntry, ok)
	}

	// 4. context=none track, unknown space, and background supervisor fail closed.
	for _, tc := range []struct {
		name    string
		session string
	}{
		{"context=none track", "quiet-chat"},
		{"unknown space", "unknown-space-chat"},
		{"background supervisor", "bg-chat"},
	} {
		if entry, ok := s.topics().RecoveryEntry(ctx, ContextParams{MachineID: "server", SessionID: tc.session}); ok {
			t.Fatalf("%s must not inject recovery topics, got %+v", tc.name, entry)
		}
	}
}

// TestConversationTopicsContextSettingGatesInjection: the topics section and the RecoveryOnly topics entry reach the
// model only while assistant.conversation_topics_context is on (#24589). Unset is off.
func TestConversationTopicsContextSettingGatesInjection(t *testing.T) {
	ctx := t.Context()
	s, _, st := topicContextFixture(t, "English")
	const title = "Finalize travel itinerary"
	addLogicalTopicBoard(st, "server", "", "main-chat", "", []db.AssistantConversationTopicRow{
		{LogicalConversationID: "main-chat", ID: "t1", Title: title, Status: "needs_action", UpdatedAt: conversationTopicTestAt},
	})
	for _, tc := range []struct {
		name  string
		value *bool
	}{{"unset", nil}, {"false", new(false)}, {"true", new(true)}} {
		t.Run(tc.name, func(t *testing.T) {
			setSettings(t, s, func(v *Settings) { v.ConversationTopicsContext = tc.value })
			want := tc.value != nil && *tc.value
			p := ContextParams{MachineID: "server", SessionID: "main-chat"}
			text := s.Context(ctx, p).Text
			heading := strings.Contains(text, "Conversation topics") || strings.Contains(text, "当前对话议题")
			if heading != want || strings.Contains(text, title) != want {
				t.Fatalf("want topics in live context = %t, got:\n%s", want, text)
			}
			if _, ok := s.topics().RecoveryEntry(ctx, p); ok != want {
				t.Fatalf("topics recovery entry present = %t, want %t", ok, want)
			}
			p.RecoveryID, p.RecoveryOnly = "chk-"+tc.name, true
			recovery := html.UnescapeString(s.Context(ctx, p).Recovery)
			if recovery == "" || strings.Contains(recovery, "conversation/main-chat/topics") != want ||
				(want && !strings.Contains(recovery, "[state | conversation/main-chat/topics]")) {
				t.Fatalf("want topics in RecoveryOnly block = %t, got:\n%s", want, recovery)
			}
		})
	}
}
