package overviewcard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

func digestFixture() assistantwire.OverviewDigest {
	return assistantwire.OverviewDigest{
		Axis:        "category",
		GeneratedAt: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
		TopN: []assistantwire.OverviewPriorityItem{
			{ID: "todo_second", Kind: assistantwire.OverviewDigestKindDecision, Title: "Second in server order", Score: 10,
				WaitingSeconds: 7200, LifecycleState: assistantwire.OverviewLifecycleNeedsRecheck,
				DeepLink: &assistantwire.OverviewDeepLink{TodoID: "todo_second"}},
			{ID: "todo_first", Kind: assistantwire.OverviewDigestKindAsk, Title: "First in server order", Score: 5,
				AgeSeconds: 3600, DeepLink: &assistantwire.OverviewDeepLink{TodoID: "todo_first"}},
			{ID: "todo_verification", Kind: assistantwire.OverviewDigestKindAcceptance, Title: "Synthetic verification", Score: 4,
				DeepLink: &assistantwire.OverviewDeepLink{TodoID: "todo_verification"}},
		},
		Clusters: []assistantwire.OverviewCluster{
			{Key: "cat_a", Label: "Alpha", Open: 3, Lifecycle: map[string]int{"active": 2, "needs_recheck": 1}},
			{Key: "cat_b", Label: "Beta", Open: 2, Lifecycle: map[string]int{"active": 1, "expired": 1}},
		},
	}
}

func TestAppendDigestStructureOrderAndFallback(t *testing.T) {
	digest := digestFixture()
	card, plain := Append(botcard.NewCard("Board", botcard.Blue, "Board"), digest, i18n.En, "https://hub.example", true)
	raw := card.JSON()
	if !strings.Contains(raw, `"tag":"table"`) || !strings.Contains(raw, `"tag":"chart"`) {
		t.Fatalf("missing digest table/chart: %s", raw)
	}
	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("nesting: %v", err)
	}
	if got := botcard.CountComponents(card.Body.Elements); got > botcard.MaxFeishuCardComponents {
		t.Fatalf("components = %d", got)
	}
	if len(raw) > assistantwire.AnswerCardMaxBytes {
		t.Fatalf("bytes = %d", len(raw))
	}
	second := strings.Index(raw, "Second in server order")
	first := strings.Index(raw, "First in server order")
	if second < 0 || first < 0 || second > first {
		t.Fatalf("server order changed: second=%d first=%d", second, first)
	}
	if !strings.Contains(raw, "https://hub.example/todos/todo_second") {
		t.Fatalf("missing deep link: %s", raw)
	}
	if !strings.Contains(raw, `"color":"orange"`) || !strings.Contains(raw, "Recheck") || !strings.Contains(raw, "Verification") {
		t.Fatalf("missing lifecycle status: %s", raw)
	}
	if !strings.Contains(plain, "Second in server order") || !strings.Contains(plain, "Active") || strings.Contains(plain, "&#") {
		t.Fatalf("plain fallback = %q", plain)
	}

	withoutCharts, _ := Append(botcard.NewCard("Board", botcard.Blue, "Board"), digest, i18n.En, "https://hub.example", false)
	tables := withoutCharts.JSON()
	if strings.Contains(tables, `"tag":"chart"`) {
		t.Fatalf("charts kill switch left native chart: %s", tables)
	}
	if got := strings.Count(tables, `"tag":"table"`); got != 2 {
		t.Fatalf("chart did not degrade to distribution table: %d tables", got)
	}
}

func TestAppendDigestChartTableCompactDegradation(t *testing.T) {
	base := botcard.NewCard("Board", botcard.Blue, "Board")
	for i := 0; i < 186; i++ {
		base.Markdown("existing")
	}
	card, plain := Append(base, digestFixture(), i18n.En, "https://hub.example", true)
	raw := card.JSON()
	if strings.Contains(raw, `"tag":"chart"`) || strings.Contains(raw, `"tag":"table"`) {
		t.Fatalf("expected compact degradation, got %s", raw)
	}
	if !strings.Contains(raw, `<text_tag`) {
		t.Fatalf("compact card lacks status tags: %s", raw)
	}
	if got := botcard.CountComponents(card.Body.Elements); got > botcard.MaxFeishuCardComponents {
		t.Fatalf("compact components = %d", got)
	}
	if len(raw) > assistantwire.AnswerCardMaxBytes {
		t.Fatalf("compact bytes = %d", len(raw))
	}
	if !strings.Contains(plain, "Second in server order") {
		t.Fatalf("compact plain fallback lost item: %q", plain)
	}
}

func TestAppendDigestLeavesFinalBriefingChromeHeadroom(t *testing.T) {
	componentBase := botcard.NewCard("Brief", botcard.Blue, "Brief")
	for i := 0; i < 190; i++ {
		componentBase.Markdown("existing")
	}
	byteBase := botcard.NewCard("Brief", botcard.Blue, "Brief")
	byteBase.Markdown(strings.Repeat("x", 26600))
	for _, tc := range []struct {
		name string
		base *botcard.Card
	}{{"component boundary", componentBase}, {"byte boundary", byteBase}} {
		t.Run(tc.name, func(t *testing.T) {
			card, plain := Append(tc.base, digestFixture(), i18n.En, "https://hub.example", true)
			card.Note("Generated at 08:00")
			card.Buttons(botcard.PageBtn("Open", "https://hub.example/conversations/c1"))
			raw := card.JSON()
			if len(raw) > assistantwire.AnswerCardMaxBytes {
				t.Fatalf("final card bytes = %d, limit %d", len(raw), assistantwire.AnswerCardMaxBytes)
			}
			if got := botcard.CountComponents(card.Body.Elements); got > botcard.MaxFeishuCardComponents {
				t.Fatalf("final card components = %d, limit %d", got, botcard.MaxFeishuCardComponents)
			}
			if plain == "" || !strings.Contains(raw, "Generated at 08:00") || !strings.Contains(raw, `"tag":"button"`) {
				t.Fatalf("final fallback/chrome missing: plain=%q card=%s", plain, raw)
			}
		})
	}
}

func TestAppendDigestClusterFallbackAndSignature(t *testing.T) {
	digest := digestFixture()
	for i := range digest.Clusters {
		digest.Clusters[i].Lifecycle = nil
	}
	card, _ := Append(botcard.NewCard("Board", botcard.Blue, "Board"), digest, i18n.En, "https://hub.example", true)
	raw := card.JSON()
	if !strings.Contains(raw, "Alpha") || !strings.Contains(raw, "Beta") {
		t.Fatalf("cluster fallback missing labels: %s", raw)
	}
	before := Signature(digest, true)
	digest.GeneratedAt = digest.GeneratedAt.Add(time.Hour)
	if got := Signature(digest, true); got != before {
		t.Fatal("GeneratedAt changed quiet-refresh signature")
	}
	if got := Signature(digest, false); got == before {
		t.Fatal("chart switch missing from quiet-refresh signature")
	}
}

func TestAppendDigestJSONShape(t *testing.T) {
	card, _ := Append(nil, digestFixture(), i18n.En, "https://hub.example", true)
	var root struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(card.JSON()), &root); err != nil {
		t.Fatal(err)
	}
	var tables, charts int
	for _, el := range root.Body.Elements {
		switch el["tag"] {
		case "table":
			tables++
		case "chart":
			charts++
			if _, ok := el["chart_spec"].(map[string]any); !ok {
				t.Fatalf("chart_spec = %T", el["chart_spec"])
			}
		}
	}
	if tables != 1 || charts != 1 {
		t.Fatalf("tables/charts = %d/%d", tables, charts)
	}
}
