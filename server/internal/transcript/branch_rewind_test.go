package transcript

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func (l *tline) compactBoundary(uuid, logicalParent string, preTokens int, n int) {
	l.add(fmt.Sprintf(`{"type":"system","subtype":"compact_boundary","uuid":%q,"parentUuid":null,"logicalParentUuid":%s,"timestamp":%q,"compactMetadata":{"trigger":"auto","preTokens":%d}}`,
		uuid, parentJSON(logicalParent), ts(n), preTokens))
}

func (l *tline) compactSummary(uuid, parent, text string, n int) {
	l.add(fmt.Sprintf(`{"type":"user","isCompactSummary":true,"uuid":%q,"parentUuid":%s,"timestamp":%q,"message":{"role":"user","content":%q}}`,
		uuid, parentJSON(parent), ts(n), text))
}

func (l *tline) userBlocks(uuid, parent string, blocks []map[string]any, n int) {
	b, _ := json.Marshal(blocks)
	l.add(fmt.Sprintf(`{"type":"user","uuid":%q,"parentUuid":%s,"timestamp":%q,"message":{"role":"user","content":%s}}`,
		uuid, parentJSON(parent), ts(n), b))
}

func TestResumeSessionAtAcrossTurnDurationAbandonsOldBranch(t *testing.T) {
	l := &tline{}
	l.user("u1", "", "first prompt", 1)
	l.reply("a1", "u1", "first reply", 2)
	l.turnEnd("t1", "a1", 3)
	l.user("u2", "t1", "old second prompt", 4)
	l.reply("a2", "u2", "old second reply", 5)
	l.turnEnd("t2", "a2", 6)
	// Headless --resume-session-at a1 attaches the replacement prompt directly to a1 (not t1).
	l.user("u3", "a1", "edited second prompt", 7)
	l.reply("a3", "u3", "edited second reply", 8)
	l.turnEnd("t3", "a3", 9)

	f := NewFile(writeLines(t, l))
	_, span, err := f.RefreshSpan()
	if err != nil {
		t.Fatal(err)
	}
	want(t, allItems(f), "first prompt", "first reply", "edited second prompt", "edited second reply")
	if !strings.HasSuffix(span.History, ".r1") {
		t.Fatalf("expected .r1 suffix, got %q", span.History)
	}

	points := f.BranchPoints()
	if len(points) != 1 {
		t.Fatalf("expected 1 branch point, got %+v", points)
	}
	bp := points[0]
	if bp.RootUUID != "u2" || bp.AnchorUUID != "a1" || bp.SupersededUUID != "u3" || bp.ReplacedItemID != "u2#0" {
		t.Fatalf("unexpected branch point: %+v", bp)
	}
	if bp.Preview != "old second prompt" {
		t.Fatalf("unexpected preview: %q", bp.Preview)
	}

	sub, partial, err := f.BranchSubtree("u2", false)
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		t.Fatal("expected partial=false")
	}
	want(t, sub, "old second prompt", "old second reply")
}

func TestBranchSubtreeFoldWorkAndSupervisionExemption(t *testing.T) {
	l := &tline{}
	l.user("u1", "", "initial brief", 1)
	l.reply("a1", "u1", "understood", 2)
	l.turnEnd("t1", "a1", 3)
	// Two supervision rounds hanging from a1 must stay visible and never become BranchPoints.
	sup1Text := prompts.RenderSupervise(prompts.Supervise{Level: "info", Leader: true, Background: true, Fresh: true, Entries: []prompts.SuperviseEntry{{ID: "t1", Title: "Check 1", Kind: "idle"}}})
	sup2Text := prompts.RenderSupervise(prompts.Supervise{Level: "info", Leader: true, Background: true, Fresh: true, Entries: []prompts.SuperviseEntry{{ID: "t2", Title: "Check 2", Kind: "idle"}}})
	l.user("sup1", "a1", sup1Text, 4)
	l.reply("sup1a", "sup1", "all good 1", 5)
	l.turnEnd("sup1t", "sup1a", 6)
	l.user("sup2", "a1", sup2Text, 7)
	l.reply("sup2a", "sup2", "all good 2", 8)
	l.turnEnd("sup2t", "sup2a", 9)

	f := NewFile(writeLines(t, l))
	if _, _, err := f.RefreshSpan(); err != nil {
		t.Fatal(err)
	}
	if pts := f.BranchPoints(); len(pts) != 0 {
		t.Fatalf("supervision rounds must not become branch points: %+v", pts)
	}
	if plan := f.PlanRewind("sup1#0", "", 0, nil); !plan.Found() || !plan.NonUser() {
		t.Fatalf("supervision round must be classified NonUser, got %+v", plan)
	}

	// Abandoned branch with tool calls folds under foldWork=true (Super Rule 2).
	l2 := &tline{}
	l2.user("u1", "", "start", 1)
	l2.reply("a1", "u1", "ok", 2)
	l2.user("u2", "a1", "old ask", 3)
	l2.toolUse("tu2a", "u2", "call_1", 4)
	l2.toolResult("tr2a", "tu2a", "call_1", "file data 1", 5)
	l2.toolUse("tu2b", "tr2a", "call_2", 6)
	l2.toolResult("tr2b", "tu2b", "call_2", "file data 2", 7)
	l2.toolUse("tu2c", "tr2b", "call_3", 8)
	l2.toolResult("tr2c", "tu2c", "call_3", "file data 3", 9)
	l2.reply("a2", "tr2c", "old answer", 10)
	l2.user("u3", "a1", "new ask", 11)
	l2.reply("a3", "u3", "new answer", 12)

	f2 := NewFile(writeLines(t, l2))
	if _, _, err := f2.RefreshSpan(); err != nil {
		t.Fatal(err)
	}
	folded, partial, err := f2.BranchSubtree("u2", true)
	if err != nil || partial {
		t.Fatalf("BranchSubtree folded: err=%v partial=%v", err, partial)
	}
	hasFold := false
	for _, it := range folded {
		if it.Kind == proto.KindFold {
			hasFold = true
		}
		if it.Kind == proto.KindToolUse || it.Kind == proto.KindToolResult {
			t.Fatalf("expected tool calls to be folded under foldWork=true, saw %s", it.Kind)
		}
	}
	if !hasFold {
		t.Fatalf("expected a fold item in folded branch subtree: %+v", folded)
	}
}

func TestPlanRewindBeforeCompactAndFirstMessage(t *testing.T) {
	l := &tline{}
	l.user("u1", "", "before compact 1", 1)
	l.reply("a1", "u1", "reply 1", 2)
	l.turnEnd("t1", "a1", 3)
	l.compactBoundary("cb1", "t1", 250000, 4)
	l.compactSummary("cs1", "cb1", "Summary of earlier conversation", 5)
	l.user("u2", "cs1", "after compact 1", 6)
	l.reply("a2", "u2", "reply 2", 7)
	l.turnEnd("t2", "a2", 8)
	l.user("u3", "t2", "after compact 2", 9)
	l.reply("a3", "u3", "reply 3", 10)

	f := NewFile(writeLines(t, l))
	if _, _, err := f.RefreshSpan(); err != nil {
		t.Fatal(err)
	}

	// MarkBeforeCompact marks items before compact_boundary with BeforeCompact=true; items after remain false.
	items := allItems(f)
	f.MarkBeforeCompact(items)
	for _, it := range items {
		switch uuidOf(it.ID) {
		case "u1", "a1":
			if !it.BeforeCompact {
				t.Errorf("expected BeforeCompact=true on %s", it.ID)
			}
		case "u2", "a2", "u3", "a3":
			if it.BeforeCompact {
				t.Errorf("expected BeforeCompact=false on %s", it.ID)
			}
		}
	}

	// PlanRewind rejects u1 with BeforeCompact=true.
	p1 := f.PlanRewind("u1#0", "", 0, nil)
	if !p1.Found() || !p1.BeforeCompact() {
		t.Fatalf("expected u1 before compact, got %+v", p1)
	}

	// PlanRewind accepts u2 (first user message after compact) with anchor cs1.
	p2 := f.PlanRewind("u2#0", "", 0, nil)
	if !p2.Found() || p2.BeforeCompact() || p2.NonUser() || p2.FirstMessage() || p2.AnchorUUID() != "cs1" {
		t.Fatalf("expected u2 anchor=cs1, got %+v", p2)
	}

	// PlanRewind accepts u3 skipping turn_duration t2 to anchor a2.
	p3 := f.PlanRewind("u3#0", "", 0, nil)
	if !p3.Found() || p3.BeforeCompact() || p3.FirstMessage() || p3.AnchorUUID() != "a2" {
		t.Fatalf("expected u3 anchor=a2, got %+v", p3)
	}

	// Assistant item is rejected as NonUser.
	pa := f.PlanRewind("a3#0", "", 0, nil)
	if !pa.Found() || !pa.NonUser() {
		t.Fatalf("expected a3 NonUser=true, got %+v", pa)
	}

	// First user message in a non-compacted transcript sets FirstMessage=true.
	lFirst := &tline{}
	lFirst.user("u1", "", "opening message", 1)
	lFirst.reply("a1", "u1", "opening reply", 2)
	fFirst := NewFile(writeLines(t, lFirst))
	if _, _, err := fFirst.RefreshSpan(); err != nil {
		t.Fatal(err)
	}
	pf := fFirst.PlanRewind("u1#0", "", 0, nil)
	if !pf.Found() || !pf.FirstMessage() || pf.AnchorUUID() != "" || pf.BeforeCompact() {
		t.Fatalf("expected FirstMessage=true for u1, got %+v", pf)
	}
}

func TestBranchPointsPersonaContextReplacedItemID(t *testing.T) {
	liveBlock := map[string]any{"type": "text", "text": "<persona-context>\nLive snapshot\n</persona-context>"}
	skillBlock := map[string]any{"type": "text", "text": prompts.RenderAssistantSelectedSkills([]prompts.AssistantSelectedSkill{{Name: "review", Path: "/skills/review/SKILL.md", Ref: "skill-1"}})}

	l := &tline{}
	l.userBlocks("u1", "", []map[string]any{liveBlock, {"type": "text", "text": "first assistant prompt"}}, 1)
	l.reply("a1", "u1", "first assistant reply", 2)
	l.turnEnd("t1", "a1", 3)
	// Block 0 is <persona-context> (stripped), so user prose lands at block #1 (u2#1).
	l.userBlocks("u2", "t1", []map[string]any{liveBlock, {"type": "text", "text": "old second prompt"}}, 4)
	l.reply("a2", "u2", "old second reply", 5)
	l.turnEnd("t2", "a2", 6)
	// Edited replacement resumed at a1, also with <persona-context> at block 0 -> u3#1.
	l.userBlocks("u3", "a1", []map[string]any{liveBlock, {"type": "text", "text": "edited second prompt"}}, 7)
	l.reply("a3", "u3", "edited second reply", 8)
	l.turnEnd("t3", "a3", 9)
	// Turn 3 carries live snapshot (#0, stripped) + attributed skill instructions (#1) + user text (#2).
	l.userBlocks("u4", "t3", []map[string]any{liveBlock, skillBlock, {"type": "text", "text": "old skill prompt"}}, 10)
	l.reply("a4", "u4", "old skill reply", 11)
	l.turnEnd("t4", "a4", 12)
	l.userBlocks("u5", "a3", []map[string]any{liveBlock, skillBlock, {"type": "text", "text": "edited skill prompt"}}, 13)
	l.reply("a5", "u5", "edited skill reply", 14)
	l.turnEnd("t5", "a5", 15)

	f := NewFile(writeLines(t, l))
	if _, _, err := f.RefreshSpan(); err != nil {
		t.Fatal(err)
	}

	points := f.BranchPoints()
	if len(points) != 2 {
		t.Fatalf("expected 2 branch points, got %+v", points)
	}
	if bp := points[0]; bp.RootUUID != "u2" || bp.AnchorUUID != "a1" || bp.SupersededUUID != "u3" || bp.ReplacedItemID != "u2#1" || bp.Preview != "old second prompt" {
		t.Fatalf("expected u2#1 for <persona-context> branch point, got %+v", bp)
	}
	if bp := points[1]; bp.RootUUID != "u4" || bp.AnchorUUID != "a3" || bp.SupersededUUID != "u5" || bp.ReplacedItemID != "u4#2" || bp.Preview != "old skill prompt" {
		t.Fatalf("expected u4#2 for <persona-context> + skill-instructions branch point, got %+v", bp)
	}

	sub, partial, err := f.BranchSubtree("u2", false)
	if err != nil || partial {
		t.Fatalf("BranchSubtree u2: err=%v partial=%v", err, partial)
	}
	if len(sub) < 2 || sub[0].ID != "u2#1" || sub[0].Text != "old second prompt" {
		t.Fatalf("expected subtree starting at u2#1, got %+v", sub)
	}

	if plan := f.PlanRewind("u3#1", "", 0, nil); !plan.Found() || plan.TargetUUID() != "u3" || plan.TargetItemID() != "u3#1" || plan.AnchorUUID() != "a1" {
		t.Fatalf("unexpected PlanRewind for u3#1: %+v", plan)
	}
	if plan := f.PlanRewind("u5#2", "", 0, nil); !plan.Found() || plan.TargetUUID() != "u5" || plan.TargetItemID() != "u5#2" || plan.AnchorUUID() != "a3" {
		t.Fatalf("unexpected PlanRewind for u5#2: %+v", plan)
	}
}

func TestBranchSubtreeColdBranchAndWithdrawnPreserved(t *testing.T) {
	old := windowBytes
	windowBytes = 512
	t.Cleanup(func() { windowBytes = old })

	l := &tline{}
	l.user("u1", "", "Keep prompt", 1)
	l.reply("a1", "u1", "Keep reply", 2)
	l.user("u2", "a1", "Abandoned start", 3)
	l.reply("a2", "u2", "Abandoned reply", 4)
	l.user("u2w", "a2", "Taken back inside branch", 5)
	l.user("u2b", "a2", "Resent inside branch", 6)
	l.reply("a2b", "u2b", "Resent branch reply", 7)
	for i := 0; i < 80; i++ {
		l.add(`{"type":"unknown","text":"` + strings.Repeat("filler ", 30) + `"}`)
	}
	l.user("u3", "a1", "Active replacement", 8)
	l.reply("a3", "u3", "Active reply", 9)

	path := writeLines(t, l)
	checkSubtree := func(label string, sub []proto.Item) {
		t.Helper()
		wantIDs := []string{"u2#0", "a2#0", "u2w#0", "u2b#0", "a2b#0"}
		if len(sub) != len(wantIDs) {
			t.Fatalf("%s: got %d items, want %d: %+v", label, len(sub), len(wantIDs), sub)
		}
		for i, it := range sub {
			if it.ID != wantIDs[i] {
				t.Fatalf("%s: item[%d].ID=%q, want %q", label, i, it.ID, wantIDs[i])
			}
			wantWithdrawn := uuidOf(it.ID) == "u2w"
			if it.Withdrawn != wantWithdrawn {
				t.Fatalf("%s: item %s Withdrawn=%v, want %v", label, it.ID, it.Withdrawn, wantWithdrawn)
			}
		}
	}

	// Case 1: Fresh cold file (no cold scan run yet); BranchSubtree must load older windows before checking roots.
	f1 := NewFile(path)
	if _, _, err := f1.RefreshSpan(); err != nil || f1.base <= 7 {
		t.Fatalf("cold fixture f1: base=%d err=%v", f1.base, err)
	}
	sub1, partial1, err := f1.BranchSubtree("u2", false)
	if err != nil || partial1 {
		t.Fatalf("cold BranchSubtree without scan: err=%v partial=%v", err, partial1)
	}
	checkSubtree("cold-loadOlder", sub1)
	if _, _, err := f1.BranchSubtree("missing-root", false); err == nil {
		t.Fatalf("expected error for nonexistent branch root")
	}

	// Case 2: Cold file with cold tree already installed by CompactUserInputs; BranchSubtree must reuse it without backfilling pages.
	f2 := NewFile(path)
	if _, _, err := f2.RefreshSpan(); err != nil || f2.base <= 7 {
		t.Fatalf("cold fixture f2: base=%d err=%v", f2.base, err)
	}
	baseBefore := f2.base
	if _, err := f2.CompactUserInputs(t.Context(), 0); err != nil {
		t.Fatalf("CompactUserInputs: %v", err)
	}
	sub2, partial2, err := f2.BranchSubtree("u2", false)
	if err != nil || partial2 {
		t.Fatalf("cold BranchSubtree after cold scan: err=%v partial=%v", err, partial2)
	}
	checkSubtree("cold-with-scan", sub2)
	if f2.base != baseBefore {
		t.Fatalf("BranchSubtree with cold tree backfilled pages: base=%d, want %d", f2.base, baseBefore)
	}
}
