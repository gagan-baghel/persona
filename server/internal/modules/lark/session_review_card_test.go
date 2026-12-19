package lark

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSessionReviewCard20LayoutAndFallback(t *testing.T) {
	count, blocking := 2, 1
	fullQuestion := "Independent review\n2 findings · 1 blocking · codex (gpt-5)\n\n1. P0 `login.go:11` Landscape crash"
	report := "1. P0 `login.go:11` Landscape crash → call `layout()`\n2. P2 `login.go:12` Clarify name"
	ix := proto.Interaction{
		ID:                  "review_abc",
		MachineID:           "mac",
		SessionID:           "src-1",
		Kind:                proto.IxQuestion,
		ToolName:            sessionReviewTool,
		Format:              "markdown",
		Summary:             "2 findings · 1 blocking · codex (gpt-5)",
		CreatedAt:           time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
		NoHandBack:          true,
		ReviewReport:        report,
		ReviewCount:         &count,
		ReviewBlockingCount: &blocking,
		ReviewerLauncher:    "codex",
		ReviewerModel:       "gpt-5",
		Questions: []proto.Question{{
			Question: fullQuestion,
			Header:   "Review complete",
			Options: []proto.QuestionOption{
				{Label: "Send to agent"},
				{Label: "Dismiss", Action: proto.QuestionOptionDefer},
			},
		}},
	}
	v := assistantwire.AskView{
		Agent:      "Fix login",
		Machine:    "Mac",
		OpenLabel:  "Open the conversation",
		OpenURL:    "https://hub.example/s/mac/src-1",
		OpenInline: true,
	}

	card := interactionCard(i18n.En, ix, v)
	raw := card.JSON()
	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("ValidateCardNesting failed: %v\n%s", err, raw)
	}
	for _, want := range []string{
		"2 findings · 1 blocking · codex (gpt-5)",
		"Landscape crash",
		"Send to agent",
		"Dismiss",
		"https://hub.example/s/mac/src-1",
		`"type":"primary"`,
		`"type":"default"`,
		`"q":"0"`,
		`"v":"Send to agent"`,
		`"v":"Dismiss"`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("review card missing %q:\n%s", want, raw)
		}
	}
	for _, forbid := range []string{`"tag":"form"`, `"tag":"table"`, `"tag":"collapsible_panel"`, `"dismiss":"1"`} {
		if strings.Contains(raw, forbid) {
			t.Errorf("review card must not contain %q:\n%s", forbid, raw)
		}
	}

	// Answered card and post fallback use concise ix.Summary instead of multi-line q.Question.
	done := answeredCardOf(i18n.En, ix, v, "Sent to agent").JSON()
	if !strings.Contains(done, "2 findings · 1 blocking · codex (gpt-5)") {
		t.Errorf("answered card missing summary:\n%s", done)
	}
	if strings.Contains(done, "Landscape crash") {
		t.Errorf("answered card leaked full report body:\n%s", done)
	}

	f, posts := feishuHub("ou_a", time.Unix(100, 0))
	s := newTestService(t, f)
	s.ch().route = func(proto.Interaction) assistantwire.AskRoute { return assistantwire.AskRoute{Driven: true} }
	s.layer.AskPost(context.Background(), ix)
	if len(*posts) != 1 {
		t.Fatalf("posts = %v", *posts)
	}
	fallback, _ := (*posts)[0]["fallback"].(string)
	if fallback != "❓ 2 findings · 1 blocking · codex (gpt-5)" {
		t.Fatalf("post fallback = %q", fallback)
	}

	// Existing card_actions single-question button path resolves using full q.Question as map key.
	svc, c := setupCardActionTest(t, i18n.En, ix)
	ev := makeCardActionEvent(t, map[string]any{
		"a":          "ix",
		"id":         ix.ID,
		"created_at": ix.CreatedAt.Format(time.RFC3339Nano),
		"q":          "0",
		"v":          "Send to agent",
	}, nil)
	if _, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_review_send"}); err != nil {
		t.Fatalf("FeishuAction error: %v", err)
	}
	if len(svc.ch().resolved) != 1 || svc.ch().resolved[0].r.Answers[fullQuestion] != "Send to agent" {
		t.Fatalf("resolved = %+v, want key=%q value=%q", svc.ch().resolved, fullQuestion, "Send to agent")
	}
}

func TestSessionReviewCardEdgeCasesSafeCardAndCodeFenceClip(t *testing.T) {
	v := assistantwire.AskView{
		Agent:      "Fix login",
		Machine:    "Mac",
		OpenLabel:  "Open the conversation",
		OpenURL:    "https://hub.example/s/mac/src-1",
		OpenInline: true,
	}

	t.Run("fenced code block truncated cleanly without broken markdown", func(t *testing.T) {
		codeBlock := "Intro finding:\n```go\n" + strings.Repeat("fmt.Println(\"line\")\n", 400) + "```\nAfter fence"
		ix := proto.Interaction{
			ID:           "review_fence",
			Kind:         proto.IxQuestion,
			ToolName:     sessionReviewTool,
			Summary:      "1 finding · codex",
			ReviewReport: codeBlock,
			Questions: []proto.Question{{
				Question: "Independent review\n1 finding · codex",
				Options:  []proto.QuestionOption{{Label: "Send"}, {Label: "Dismiss", Action: proto.QuestionOptionDefer}},
			}},
		}
		raw := interactionCard(i18n.En, ix, v).JSON()
		if err := botcard.ValidateCardNesting(raw); err != nil {
			t.Fatalf("ValidateCardNesting failed: %v", err)
		}
		if fences := strings.Count(raw, "```"); fences%2 != 0 {
			t.Fatalf("unbalanced fenced code blocks after clipping (count=%d):\n%s", fences, raw)
		}
	})

	t.Run("oversized card over 24KB triggers safeCard fallback", func(t *testing.T) {
		// Multi-byte CJK + JSON-escaped quotes under 4000 runes exceed maxCardJSONBytes when serialized.
		heavyReport := strings.Repeat(`中文"引用"`+"\n", 650)
		hugeView := v
		hugeView.Agent = strings.Repeat("长标题", 200)
		ix := proto.Interaction{
			ID:           "review_huge",
			Kind:         proto.IxQuestion,
			ToolName:     sessionReviewTool,
			Summary:      strings.Repeat("摘要", 200),
			ReviewReport: heavyReport,
			Questions: []proto.Question{{
				Question: "Independent review",
				Options: []proto.QuestionOption{
					{Label: strings.Repeat("A", 12000)},
					{Label: strings.Repeat("B", 12000), Action: proto.QuestionOptionDefer},
				},
			}},
		}
		raw := interactionCard(i18n.En, ix, hugeView).JSON()
		if err := botcard.ValidateCardNesting(raw); err != nil {
			t.Fatalf("safeCard nesting failed: %v", err)
		}
		if len(raw) > maxCardJSONBytes {
			t.Fatalf("expected safeCard fallback <= %d bytes, got %d", maxCardJSONBytes, len(raw))
		}
		if !strings.Contains(raw, v.OpenURL) {
			t.Fatalf("safeCard fallback missing open link:\n%s", raw)
		}
	})

	t.Run("empty summary, empty report, and abnormal question counts never panic", func(t *testing.T) {
		cases := []proto.Interaction{
			{
				ID:       "review_empty_summary_and_report",
				Kind:     proto.IxQuestion,
				ToolName: sessionReviewTool,
				Summary:  "   ",
				Questions: []proto.Question{{
					Question: "Fallback line\n\nDetails",
					Options:  []proto.QuestionOption{{Label: "Send"}, {Label: "Dismiss", Action: proto.QuestionOptionDefer}},
				}},
			},
			{
				ID:        "review_zero_questions",
				Kind:      proto.IxQuestion,
				ToolName:  sessionReviewTool,
				Summary:   "",
				Questions: nil,
			},
			{
				ID:       "review_two_questions",
				Kind:     proto.IxQuestion,
				ToolName: sessionReviewTool,
				Summary:  "2 findings",
				Questions: []proto.Question{
					{Question: "Q1", Options: []proto.QuestionOption{{Label: "A"}}},
					{Question: "Q2", Options: []proto.QuestionOption{{Label: "B"}}},
				},
			},
		}
		for _, ix := range cases {
			raw := interactionCard(i18n.En, ix, v).JSON()
			if err := botcard.ValidateCardNesting(raw); err != nil {
				t.Errorf("%s: ValidateCardNesting failed: %v", ix.ID, err)
			}
			_ = answeredCardOf(i18n.En, ix, v, "Handled").JSON()
		}

		// Whitespace-only summary in AskPost falls back to firstQuestion instead of blank "❓ ".
		f, posts := feishuHub("ou_a", time.Unix(100, 0))
		s := newTestService(t, f)
		s.ch().route = func(proto.Interaction) assistantwire.AskRoute { return assistantwire.AskRoute{Driven: true} }
		s.layer.AskPost(context.Background(), cases[0])
		if len(*posts) != 1 {
			t.Fatalf("posts = %v", *posts)
		}
		if fb, _ := (*posts)[0]["fallback"].(string); !strings.Contains(fb, "Fallback line") {
			t.Fatalf("whitespace summary fallback = %q, want Fallback line", fb)
		}
	})
}

func TestSessionReviewCardPlanAndDecisionPrefixAndNesting(t *testing.T) {
	v := assistantwire.AskView{
		Agent:      "Deploy rollout",
		Machine:    "Mac",
		OpenLabel:  "Open",
		OpenURL:    "https://hub.example/s/mac/src-1",
		OpenInline: true,
	}
	for _, tc := range []struct {
		kind   proto.ReviewKind
		lang   i18n.Lang
		prefix string
	}{
		{proto.ReviewKindPlan, i18n.En, "Plan second opinion"},
		{proto.ReviewKindPlan, i18n.ZhHans, "方案二审"},
		{proto.ReviewKindDecision, i18n.En, "Decision second opinion"},
		{proto.ReviewKindDecision, i18n.Ja, "判断のセカンドオピニオン"},
	} {
		ix := proto.Interaction{
			ID:                "so_card_1",
			MachineID:         "mac",
			SessionID:         "src-1",
			Kind:              proto.IxQuestion,
			ToolName:          sessionReviewTool,
			Format:            "markdown",
			Summary:           "1 blocking risk found",
			ReviewKind:        tc.kind,
			ReviewContentHash: "sha256:" + strings.Repeat("a", 64),
			ReviewReport:      "### Findings\n1. **[blocking] Missing rollback**",
			Questions: []proto.Question{{
				Question: "Plan review",
				Options:  []proto.QuestionOption{{Label: "Revise"}, {Label: "Dismiss", Action: proto.QuestionOptionDefer}},
			}},
		}
		raw := interactionCard(tc.lang, ix, v).JSON()
		if err := botcard.ValidateCardNesting(raw); err != nil {
			t.Fatalf("%s/%s ValidateCardNesting: %v\n%s", tc.kind, tc.lang, err, raw)
		}
		if !strings.Contains(raw, tc.prefix+" · 1 blocking risk found") {
			t.Errorf("%s/%s missing title prefix %q:\n%s", tc.kind, tc.lang, tc.prefix, raw)
		}
		for _, forbid := range []string{`"tag":"form"`, `"tag":"table"`, `"tag":"collapsible_panel"`} {
			if strings.Contains(raw, forbid) {
				t.Errorf("%s/%s contains forbidden nested tag %s:\n%s", tc.kind, tc.lang, forbid, raw)
			}
		}
	}
}
