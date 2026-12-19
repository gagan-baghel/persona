package transcript

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func bgUser(seq int, text string, src *proto.MessageSource) proto.Item {
	it := proto.Item{ID: "u" + itoaSeq(seq), Seq: seq, TS: time.Unix(1700000000+int64(seq), 0), Role: "user", Kind: proto.KindText, Text: text}
	if src != nil {
		it.Source = src
	}
	return it
}

func bgAssistantText(seq int, text string) proto.Item {
	return proto.Item{ID: "a" + itoaSeq(seq), Seq: seq, TS: time.Unix(1700000000+int64(seq), 0), Role: "assistant", Kind: proto.KindText, Text: text}
}

func bgCall(seq int, id, name string, input string) proto.Item {
	return proto.Item{ID: "c" + itoaSeq(seq), Seq: seq, TS: time.Unix(1700000000+int64(seq), 0), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: id, ToolName: name, ToolInput: json.RawMessage(input)}
}

func bgResult(seq int, id, text string) proto.Item {
	return proto.Item{ID: "r" + itoaSeq(seq), Seq: seq, TS: time.Unix(1700000000+int64(seq), 0), Role: "user", Kind: proto.KindToolResult, ToolUseID: id, Text: text}
}

func itoaSeq(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func patrolRound(base int, n int) []proto.Item {
	src := &proto.MessageSource{Kind: proto.SourcePatrol, Title: "routine patrol"}
	// Parsed patrol rows carry the followup injected marker, which keeps IsPagePrompt false.
	opening := bgUser(base, "patrol prompt", src)
	opening.Injected = &proto.Injected{Kind: proto.InjectedFollowup, State: "daily", Line: "patrol"}
	return []proto.Item{
		opening,
		bgAssistantText(base+1, "patrol checked things"),
		bgCall(base+2, "call-"+itoaSeq(n), "Bash", `{"command":"date"}`),
		bgResult(base+3, "call-"+itoaSeq(n), "ok"),
	}
}

// TestFoldBackgroundCompresses29PatrolRounds: the headline #35466 scenario — 29 heterogeneous patrol rounds between
// two real human exchanges collapse to one scope=background placeholder with Rounds=29 and category counts.
func TestFoldBackgroundCompresses29PatrolRounds(t *testing.T) {
	items := []proto.Item{bgUser(1, "hello owner", nil), bgAssistantText(2, "hi there")}
	seq := 10
	for i := 0; i < 29; i++ {
		round := patrolRound(seq, i)
		items = append(items, round...)
		seq += 4
	}
	items = append(items, bgUser(seq, "second real question", nil), bgAssistantText(seq+1, "second answer"))

	got := FoldBackground(items, BackgroundFoldOptions{})
	var folds []proto.Item
	realUsers := 0
	for _, it := range got {
		if it.Kind == proto.KindFold {
			folds = append(folds, it)
		}
		if IsPagePrompt(it) {
			realUsers++
		}
	}
	if len(folds) != 1 {
		t.Fatalf("want exactly 1 background fold, got %d: %+v", len(folds), got)
	}
	f := folds[0].Fold
	if f == nil || f.Scope != proto.FoldScopeBackground {
		t.Fatalf("fold scope = %+v", f)
	}
	if f.Rounds != 29 {
		t.Fatalf("Rounds = %d, want 29", f.Rounds)
	}
	if len(f.Categories) != 1 || f.Categories[0].Kind != proto.FoldCategoryPatrol || f.Categories[0].Count != 29 {
		t.Fatalf("Categories = %+v", f.Categories)
	}
	if realUsers != 2 {
		t.Fatalf("both real user prompts must survive, got %d", realUsers)
	}
	if f.ThroughSeq <= folds[0].Seq {
		t.Fatalf("fold must span the rounds: seq=%d through=%d", folds[0].Seq, f.ThroughSeq)
	}
	// The fold's range opens the complete detail via from_seq..through_seq (raw items untouched by folding).
	if f.ThroughID == "" {
		t.Fatal("ThroughID must be set for range expansion")
	}
	if len(items) < 100 {
		t.Fatalf("fixture should hold >100 raw items, got %d", len(items))
	}
}

func TestFoldBackgroundHeterogeneousCategories(t *testing.T) {
	items := []proto.Item{
		bgUser(1, "q1", nil), bgAssistantText(2, "a1"),
		bgUser(10, "supervise me", &proto.MessageSource{Kind: proto.SourceSupervision}),
		bgAssistantText(11, "supervised"),
		bgUser(20, "relay from peer", &proto.MessageSource{Kind: proto.SourceConversation}),
		bgAssistantText(21, "relayed"),
		bgUser(30, "scheduled", &proto.MessageSource{Kind: proto.SourceScheduledTask}),
		bgAssistantText(31, "done"),
		bgUser(40, "patrol", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgAssistantText(41, "patrolled"),
		bgUser(50, "q2", nil), bgAssistantText(51, "a2"),
	}
	got := FoldBackground(items, BackgroundFoldOptions{})
	if len(got) != 5 { // q1,a1 + fold + q2,a2
		t.Fatalf("want 5 items (2 exchanges + 1 fold), got %d: %+v", len(got), got)
	}
	fold := got[2]
	if fold.Kind != proto.KindFold || fold.Fold.Rounds != 4 {
		t.Fatalf("middle must be one 4-round fold: %+v", fold)
	}
	want := map[proto.FoldBackgroundCategory]int{
		proto.FoldCategorySupervision:   1,
		proto.FoldCategoryConversation:  1,
		proto.FoldCategoryScheduledTask: 1,
		proto.FoldCategoryPatrol:        1,
	}
	if len(fold.Fold.Categories) != 4 {
		t.Fatalf("categories %+v", fold.Fold.Categories)
	}
	for _, c := range fold.Fold.Categories {
		if want[c.Kind] != c.Count {
			t.Fatalf("category %s count=%d want %d (all=%+v)", c.Kind, c.Count, want[c.Kind], fold.Fold.Categories)
		}
	}
}

func TestFoldBackgroundHardBoundariesNeverFold(t *testing.T) {
	patrolOpening := func() proto.Item {
		return bgUser(10, "patrol", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"})
	}
	cases := []struct {
		name  string
		items []proto.Item
	}{
		{"terminal error notice", []proto.Item{
			patrolOpening(), bgAssistantText(11, "ok"),
			{ID: "err", Seq: 12, Role: "assistant", Kind: proto.KindNotice, Text: "API 错误：boom"},
		}},
		{"interrupted notice", []proto.Item{
			patrolOpening(), bgAssistantText(11, "ok"),
			{ID: "int", Seq: 12, Role: "assistant", Kind: proto.KindNotice, Text: InterruptedNotice},
		}},
		{"model refusal", []proto.Item{
			patrolOpening(), bgAssistantText(11, "ok"),
			{ID: "ref", Seq: 12, Role: "assistant", Kind: proto.KindNotice, ModelRefusal: &proto.ModelRefusal{Text: "no"}},
		}},
		{"urgent call", []proto.Item{
			patrolOpening(), bgCall(11, "urg", "urgent_call", `{}`), bgResult(12, "urg", "ringing"),
		}},
		{"owner quoted push", []proto.Item{
			bgUser(10, "quoted", &proto.MessageSource{Kind: proto.SourceConversation, OwnerQuoted: true}),
			bgAssistantText(11, "relayed"),
		}},
		{"owner subscribed push", []proto.Item{
			bgUser(10, "sub", &proto.MessageSource{Kind: proto.SourceNotice, OwnerSubscribed: true}),
			bgAssistantText(11, "notified"),
		}},
		{"user visibility supervision finish", []proto.Item{
			bgUser(10, "sup", &proto.MessageSource{Kind: proto.SourceSupervision}),
			bgCall(11, "fin", "mcp__persona__supervision_finish", `{"visibility":"user"}`),
			bgResult(12, "fin", `{"visibility":"user"}`),
		}},
		{"supervision user marker", []proto.Item{
			patrolOpening(),
			{ID: "su", Seq: 11, Role: "assistant", Kind: proto.KindText, Text: "x", SupervisionUser: true},
		}},
		{"notify user owner quote argument", []proto.Item{
			patrolOpening(),
			bgCall(11, "n1", "mcp__persona__notify_user", `{"owner_quote":"the owner said this"}`),
			bgResult(12, "n1", "sent"),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FoldBackground(tc.items, BackgroundFoldOptions{})
			if len(got) != len(tc.items) {
				t.Fatalf("protected round must survive whole: in=%d out=%d: %+v", len(tc.items), len(got), got)
			}
			for _, it := range got {
				if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
					t.Fatalf("hard boundary round was folded: %+v", it.Fold)
				}
			}
		})
	}
}

func TestFoldBackgroundActivePendingApprovalNeverFolds(t *testing.T) {
	items := []proto.Item{
		bgUser(10, "review me", &proto.MessageSource{Kind: proto.SourceSupervision}),
		bgCall(11, "ask-1", "mcp__persona__ask_user", `{}`),
		bgResult(12, "ask-1", "asked"),
	}
	// The tool use id is in the active pending set: never fold.
	got := FoldBackground(items, BackgroundFoldOptions{activePendingToolUseIDs: []string{"ask-1"}})
	if len(got) != len(items) {
		t.Fatalf("active pending round must stay whole: %d vs %d", len(got), len(items))
	}
	// Without the pending id (settled historical approval), it folds as settled_approval.
	got = FoldBackground(items, BackgroundFoldOptions{})
	if len(got) != 1 || got[0].Fold == nil || got[0].Fold.Categories[0].Kind != proto.FoldCategorySettledApproval {
		t.Fatalf("settled approval should fold: %+v", got)
	}
}

func TestFoldBackgroundUnpairedCallIsLiveBoundary(t *testing.T) {
	items := []proto.Item{
		bgUser(10, "patrol", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgCall(11, "running", "Bash", `{}`), // no result: still running
	}
	got := FoldBackground(items, BackgroundFoldOptions{})
	for _, it := range got {
		if it.Kind == proto.KindFold {
			t.Fatalf("unpaired live call must not fold: %+v", it)
		}
	}
	// TailLive protects a finished-looking but still-live last round.
	paired := []proto.Item{
		bgUser(10, "patrol", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgAssistantText(11, "still typing"),
	}
	if got := FoldBackground(paired, BackgroundFoldOptions{tailLive: true}); len(got) != 2 {
		t.Fatalf("TailLive must keep the tail round whole: %+v", got)
	}
}

func TestFoldBackgroundSettledApprovalFolds(t *testing.T) {
	items := []proto.Item{
		bgUser(10, "review", &proto.MessageSource{Kind: proto.SourceSupervision}),
		bgCall(11, "rev", "task_review", `{"verdict":"accepted"}`),
		bgResult(12, "rev", `{"background":true,"message":"accepted"}`),
	}
	got := FoldBackground(items, BackgroundFoldOptions{})
	if len(got) != 1 || got[0].Fold == nil {
		t.Fatalf("settled internal review must fold: %+v", got)
	}
	if got[0].Fold.Categories[0].Kind != proto.FoldCategorySettledApproval {
		t.Fatalf("category = %+v", got[0].Fold.Categories)
	}
}

func TestFoldBackgroundMergesAdjacentFoldableRunsButKeepsRealTurns(t *testing.T) {
	items := []proto.Item{
		bgUser(1, "real one", nil), bgAssistantText(2, "answer"),
		bgUser(10, "p1", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgAssistantText(11, "x"),
		bgUser(20, "p2", &proto.MessageSource{Kind: proto.SourceFollowup, Title: "follow"}),
		bgAssistantText(21, "y"),
		bgUser(30, "real two", nil), bgAssistantText(31, "answer2"),
		bgUser(40, "p3", &proto.MessageSource{Kind: proto.SourceConversation}),
		bgAssistantText(41, "z"),
	}
	got := FoldBackground(items, BackgroundFoldOptions{})
	// real1, answer, fold(p1,p2), real2, answer2, fold(p3)
	if len(got) != 6 {
		t.Fatalf("want 6 items, got %d: %+v", len(got), got)
	}
	if got[2].Kind != proto.KindFold || got[2].Fold.Rounds != 2 {
		t.Fatalf("first background run = %+v", got[2])
	}
	if got[5].Kind != proto.KindFold || got[5].Fold.Rounds != 1 {
		t.Fatalf("trailing background run = %+v", got[5])
	}
}

func TestScanBackgroundTurnWindowCapped(t *testing.T) {
	// One real prompt far older than a huge newest background tail. Scanning backwards hits rawLimit inside the
	// tail before reaching the prompt: the caller safely closes with a summary + has_more instead of scanning all.
	var items []proto.Item
	items = append(items, bgUser(1, "old real", nil))
	for i := 0; i < 3000; i++ {
		items = append(items, bgAssistantText(100+i, "work"))
	}
	start, seen, capped := ScanBackgroundTurnWindow(items, 2, 500)
	if !capped || seen != 0 {
		t.Fatalf("want capped with 0 prompts, got start=%d seen=%d capped=%v", start, seen, capped)
	}
	if start == 0 {
		t.Fatal("cap must leave a non-zero start")
	}
}

func TestBackgroundTurnPageCapClosesWithFold(t *testing.T) {
	var items []proto.Item
	items = append(items, bgUser(1, "old real", nil), bgAssistantText(2, "answer"))
	for i := 0; i < 3000; i++ {
		items = append(items, bgAssistantText(100+i, "work"))
	}
	page, seen, capped := BackgroundTurnPage(items, 2, 500, BackgroundFoldOptions{})
	if !capped || seen != 0 {
		t.Fatalf("want capped no prompt, seen=%d capped=%v", seen, capped)
	}
	if len(page) == 0 {
		t.Fatal("capped scan must still return the bounded window for the summary")
	}
}

func TestBackgroundTurnPage29PatrolsOneRequest(t *testing.T) {
	items := []proto.Item{bgUser(1, "q1", nil), bgAssistantText(2, "a1")}
	seq := 10
	for i := 0; i < 29; i++ {
		items = append(items, patrolRound(seq, i)...)
		seq += 4
	}
	items = append(items, bgUser(seq, "q2", nil), bgAssistantText(seq+1, "a2"))
	// turns=2 must bring back both real exchanges plus exactly one summary placeholder.
	page, seen, capped := BackgroundTurnPage(items, 2, 10000, BackgroundFoldOptions{})
	if capped {
		t.Fatal("scan should not cap within 10000 raw items")
	}
	if seen != 2 {
		t.Fatalf("seen prompts=%d want 2", seen)
	}
	var folds, users int
	for _, it := range page {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			folds++
		}
		if IsPagePrompt(it) {
			users++
		}
	}
	if folds != 1 || users != 2 {
		t.Fatalf("page folds=%d users=%d, items=%d", folds, users, len(page))
	}
}

func TestFoldBackgroundIdempotentAndDoesNotMutate(t *testing.T) {
	items := []proto.Item{
		bgUser(1, "q", nil),
		bgUser(10, "p", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgAssistantText(11, "x"),
	}
	original := append([]proto.Item(nil), items...)
	got := FoldBackground(items, BackgroundFoldOptions{})
	again := FoldBackground(got, BackgroundFoldOptions{})
	if len(again) != len(got) {
		t.Fatalf("not idempotent: %d -> %d", len(got), len(again))
	}
	for i := range items {
		if items[i].Text != original[i].Text || items[i].Seq != original[i].Seq {
			t.Fatal("input mutated")
		}
	}
}

func TestFoldNodePageReadsRawParamsAndComposesWork(t *testing.T) {
	close := func(seq int) proto.Item {
		return proto.Item{ID: "d" + itoaSeq(seq), Seq: seq, Kind: "turn_duration",
			TurnDuration: &proto.TurnDuration{DurationMS: 10, Source: "test"}}
	}
	items := []proto.Item{
		bgUser(1, "real q", nil), bgAssistantText(2, "real a"), close(3),
		bgUser(10, "p", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}), bgAssistantText(11, "x"), close(12),
	}
	raw := json.RawMessage(`{"turns":2,"fold_background":true,"fold_work":true}`)
	got := FoldNodePage(NewFile(""), items, raw, true, 0, nil)
	var bg int
	for _, it := range got {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			bg++
		}
	}
	if bg != 1 {
		t.Fatalf("raw params must enable background fold, got %+v", got)
	}
	// Without the flag the helper keeps the legacy FoldWork path and no background placeholder.
	plain := FoldNodePage(NewFile(""), items, json.RawMessage(`{"turns":2,"fold_work":true}`), true, 0, nil)
	for _, it := range plain {
		if it.Kind == proto.KindFold && it.Fold != nil && it.Fold.Scope == proto.FoldScopeBackground {
			t.Fatal("background fold must not run without fold_background")
		}
	}
	if limit := TurnPageRawLimit(json.RawMessage(`{"fold_background":true}`)); limit != BackgroundRawScanLimit {
		t.Fatalf("raw limit = %d want %d", limit, BackgroundRawScanLimit)
	}
	if limit := TurnPageRawLimit(json.RawMessage(`{}`)); limit != 2000 {
		t.Fatalf("default raw limit = %d want 2000", limit)
	}
}

func TestFoldBackgroundJSONShape(t *testing.T) {
	items := []proto.Item{
		bgUser(10, "p", &proto.MessageSource{Kind: proto.SourcePatrol, Title: "p"}),
		bgAssistantText(11, "x"),
	}
	got := FoldBackground(items, BackgroundFoldOptions{})
	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"scope":"background"`, `"rounds":1`, `"categories":[{"kind":"patrol","count":1}]`} {
		if !strings.Contains(s, want) {
			t.Fatalf("JSON %s missing %s", s, want)
		}
	}
}

func TestPendingToolUseIDsFromInteractions(t *testing.T) {
	got := PendingToolUseIDsFromInteractions([]proto.Interaction{
		{ToolUseID: "ask-1"},
		{ToolUseID: "ask-1"}, // duplicate live card (fleet + review mirror)
		{ToolUseID: "ask-2"},
		{ToolUseID: ""}, // card without a tool-use id contributes nothing
	})
	want := []string{"ask-1", "ask-2"}
	if len(got) != len(want) {
		t.Fatalf("ids=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids=%v want %v (order preserved)", got, want)
		}
	}
	if PendingToolUseIDsFromInteractions(nil) != nil {
		t.Fatal("nil interactions must yield nil ids")
	}
}
