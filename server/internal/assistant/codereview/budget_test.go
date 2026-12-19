package codereview_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBudgetLimitsDefaultsAndOverrides(t *testing.T) {
	def := codereview.BudgetLimits(assistantwire.ReviewConfig{})
	if def.MaxDuration != codereview.DefaultMaxDuration || def.MaxTurns != codereview.DefaultMaxTurns || def.MaxToolCalls != codereview.DefaultMaxToolCalls {
		t.Fatalf("defaults = %+v", def)
	}
	custom := codereview.BudgetLimits(assistantwire.ReviewConfig{
		TimeoutMinutes: 15,
		MaxTurns:       12,
		MaxToolCalls:   25,
	})
	if custom.MaxDuration != 15*time.Minute || custom.MaxTurns != 12 || custom.MaxToolCalls != 25 {
		t.Fatalf("overrides = %+v", custom)
	}
}

func TestBudgetTrackerIncrementalFoldAndOverlap(t *testing.T) {
	bt := codereview.NewBudgetTracker()
	batch1 := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "review diff"},
		{Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"},
		{Seq: 3, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Grep"},
		{Seq: 4, Role: "user", Kind: proto.KindToolResult},
	}
	u1 := bt.Observe("m1", "s1", batch1)
	if u1.Turns != 1 || u1.ToolCalls != 2 || u1.LastSeq != 4 || bt.AfterSeq("m1", "s1") != 4 {
		t.Fatalf("batch1 usage = %+v, afterSeq=%d", u1, bt.AfterSeq("m1", "s1"))
	}

	// Overlapping re-delivery of batch1 + a folded block + a final assistant text turn must not double-count.
	batch2 := append(append([]proto.Item(nil), batch1...),
		proto.Item{Seq: 5, Kind: proto.KindFold, Fold: &proto.Fold{Items: 6, Tools: 5, ThroughSeq: 10}},
		proto.Item{Seq: 11, Role: "assistant", Kind: proto.KindText, Text: "findings"},
	)
	u2 := bt.Observe("m1", "s1", batch2)
	if u2.Turns != 3 || u2.ToolCalls != 7 || u2.LastSeq != 11 {
		t.Fatalf("batch2 usage = %+v, want turns=3 toolCalls=7 lastSeq=11", u2)
	}

	// Zero-seq mock items are counted once, not repeated on every poll.
	zeroMock := []proto.Item{{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"}}
	z1 := bt.Observe("m1", "mock", zeroMock)
	z2 := bt.Observe("m1", "mock", zeroMock)
	if z1.Turns != 1 || z1.ToolCalls != 1 || z2 != z1 {
		t.Fatalf("zero-seq usage = %+v then %+v", z1, z2)
	}

	bt.Prune(map[[2]string]bool{{"m1", "s1"}: true})
	if bt.Usage("m1", "mock").Turns != 0 || bt.Usage("m1", "s1").Turns != 3 {
		t.Fatalf("prune mismatch: mock=%+v s1=%+v", bt.Usage("m1", "mock"), bt.Usage("m1", "s1"))
	}
	bt.Forget("m1", "s1")
	if bt.Usage("m1", "s1").Turns != 0 {
		t.Fatalf("Forget did not clear state")
	}
}

func TestCheckBudgetAndCanAutoRework(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	limits := assistantwire.CodeReviewBudgetLimits{
		MaxDuration:  10 * time.Minute,
		MaxTurns:     40,
		MaxToolCalls: 80,
	}
	if b, _ := codereview.CheckBudget(start, start.Add(5*time.Minute), assistantwire.CodeReviewBudgetUsage{Turns: 40, ToolCalls: 80}, limits); b != assistantwire.BudgetBreachNone {
		t.Fatalf("at exact limit should not breach: %q", b)
	}
	if b, msg := codereview.CheckBudget(start, start.Add(11*time.Minute), assistantwire.CodeReviewBudgetUsage{}, limits); b != assistantwire.BudgetBreachDuration || msg == "" {
		t.Fatalf("duration breach = (%q, %q)", b, msg)
	}
	if b, msg := codereview.CheckBudget(start, start.Add(1*time.Minute), assistantwire.CodeReviewBudgetUsage{Turns: 41}, limits); b != assistantwire.BudgetBreachTurns || msg == "" {
		t.Fatalf("turns breach = (%q, %q)", b, msg)
	}
	if b, msg := codereview.CheckBudget(start, start.Add(1*time.Minute), assistantwire.CodeReviewBudgetUsage{ToolCalls: 81}, limits); b != assistantwire.BudgetBreachToolCalls || msg == "" {
		t.Fatalf("tool calls breach = (%q, %q)", b, msg)
	}

	if !codereview.CanAutoRework(0) || !codereview.CanAutoRework(1) {
		t.Fatalf("first 2 reviewer rework rounds must be allowed")
	}
	if codereview.CanAutoRework(2) || codereview.CanAutoRework(3) {
		t.Fatalf("reviewer rework round >= 2 must be capped")
	}
}

type stubBudgetHost struct {
	calls     []map[string]any
	cleanCall int
	respond   func(method string, params map[string]any) (any, error)
}

func (h *stubBudgetHost) Call(_ context.Context, _, method string, params, out any) error {
	raw, _ := json.Marshal(params)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	h.calls = append(h.calls, m)
	if method != "session.items" {
		h.cleanCall++
	}
	if h.respond == nil {
		return nil
	}
	resp, err := h.respond(method, m)
	if err != nil || out == nil || resp == nil {
		return err
	}
	b, _ := json.Marshal(resp)
	return json.Unmarshal(b, out)
}
func (h *stubBudgetHost) EndSessionCards(string, string) {}
func (h *stubBudgetHost) Logf(string, ...any)            {}

func TestSampleBudgetPassesZeroAfterSeqFollowsMoreAfterAndCleanEndedForgets(t *testing.T) {
	coord := codereview.NewCoordinator()
	var afterSeqs []int
	host := &stubBudgetHost{
		respond: func(method string, params map[string]any) (any, error) {
			if method != "session.items" {
				return map[string]any{}, nil
			}
			v, ok := params["after_seq"]
			if !ok {
				t.Fatalf("SampleBudget omitted after_seq on call %+v", params)
			}
			after := int(v.(float64))
			afterSeqs = append(afterSeqs, after)
			switch after {
			case 0:
				return map[string]any{
					"items":      []proto.Item{{Seq: 1, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"}, {Seq: 2, Role: "user", Kind: proto.KindToolResult}},
					"more_after": true,
				}, nil
			case 2:
				return map[string]any{
					"items":      []proto.Item{{Seq: 3, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Grep"}, {Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"}},
					"more_after": false,
				}, nil
			default:
				return map[string]any{"items": []proto.Item{}}, nil
			}
		},
	}

	usage, ok := coord.SampleBudget(context.Background(), host, "m1", "rev1")
	if !ok || usage.Turns != 2 || usage.ToolCalls != 3 || usage.LastSeq != 4 {
		t.Fatalf("SampleBudget = (%+v, %v), want turns=2 toolCalls=3 lastSeq=4", usage, ok)
	}
	if len(afterSeqs) != 2 || afterSeqs[0] != 0 || afterSeqs[1] != 2 {
		t.Fatalf("after_seq sequence = %v, want [0 2]", afterSeqs)
	}

	if cleaned := coord.CleanEnded(context.Background(), host, "rv_1", "m1", "rev1", "/tmp/wt", assistantwire.CodeReviewCloseSessionClose, "k1"); !cleaned {
		t.Fatal("expected CleanEnded to succeed")
	}
	if got := coord.Budgets().Usage("m1", "rev1"); got.Turns != 0 || got.ToolCalls != 0 {
		t.Fatalf("CleanEnded did not forget BudgetTracker entry: %+v", got)
	}
}
