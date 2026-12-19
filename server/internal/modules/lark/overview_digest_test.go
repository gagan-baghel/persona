package lark

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
)

func TestStandingCardUsesOverviewDigestPort(t *testing.T) {
	s := newTestService(t, newFakeHub())
	s.wb().web = "https://hub.example"
	s.charts = true
	s.overview = assistantwire.OverviewDigest{
		TopN: []assistantwire.OverviewPriorityItem{{
			ID: "todo_review", Kind: assistantwire.OverviewDigestKindDecision, Title: "Review standing item", Score: 10,
			WaitingSeconds: 7200, LifecycleState: assistantwire.OverviewLifecycleNeedsRecheck,
			DeepLink: &assistantwire.OverviewDeepLink{TodoID: "todo_review"},
		}},
		Clusters: []assistantwire.OverviewCluster{{Key: "cat", Label: "Core", Open: 1, Lifecycle: map[string]int{"needs_recheck": 1}}},
	}
	card, fallback, said := s.sink().s.standingCard(context.Background())
	raw := card.JSON()
	if !strings.Contains(raw, `"tag":"table"`) || !strings.Contains(raw, `"tag":"chart"`) {
		t.Fatalf("standing card lacks table/chart: %s", raw)
	}
	if !strings.Contains(raw, "Review standing item") || !strings.Contains(raw, "https://hub.example/todos/todo_review") {
		t.Fatalf("standing card lost digest item/link: %s", raw)
	}
	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("standing card nesting: %v", err)
	}
	if !strings.Contains(fallback, "Review standing item") || !strings.Contains(said, "|overview:") {
		t.Fatalf("fallback/signature missing digest: fallback=%q said=%q", fallback, said)
	}

	s.charts = false
	card, _, changed := s.sink().s.standingCard(context.Background())
	if strings.Contains(card.JSON(), `"tag":"chart"`) {
		t.Fatalf("standing card ignored chart kill switch: %s", card.JSON())
	}
	if changed == said {
		t.Fatal("chart switch did not change quiet-refresh signature")
	}
}
