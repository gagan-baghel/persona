package briefingadapt

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestBriefCardsKeepEveryOwnerWaitWithinPhysicalBudget(t *testing.T) {
	f := &modapi.BriefSnapshot{Lang: string(i18n.En), Loc: time.UTC, At: time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC), Web: "https://example.com"}
	d := modapi.BriefDirection{Name: "Main", Open: 220, Link: "https://example.com/main"}
	for i := 0; i < 220; i++ {
		d.Waits = append(d.Waits, modapi.BriefWait{
			Kind: "needs_user", TodoID: fmt.Sprintf("todo-%03d", i),
			Line: fmt.Sprintf("Owner wait %03d %s", i, strings.Repeat("x", 140)),
			Link: fmt.Sprintf("https://example.com/todos/%03d", i),
		})
	}
	f.Directions = []modapi.BriefDirection{d}
	const header = "Model unavailable; these are the computed facts"
	cards, plain, _ := (&Runner{prompts: &fakePrompts{}}).RenderCards(f, "Morning briefing", "", header, "Open", "https://example.com/main")
	if len(cards) < 2 {
		t.Fatalf("the oversized fixture produced %d card, want continuations", len(cards))
	}
	var all strings.Builder
	for i, c := range cards {
		if n := len((*botcard.Card)(c.Card).JSON()); n > botcard.MaxBytes {
			t.Errorf("card %d is %d bytes, limit %d", i, n, botcard.MaxBytes)
		}
		if n := len((*botcard.Card)(c.Card).Body.Elements); n > botcard.MaxElements {
			t.Errorf("card %d has %d elements, limit %d", i, n, botcard.MaxElements)
		}
		all.WriteString(briefCardElementText((*botcard.Card)(c.Card), ""))
		if !strings.HasPrefix(c.Fallback, header) {
			t.Errorf("card %d plain substitute does not start with the fixed header", i)
		}
	}
	if !strings.HasPrefix(plain, header+"\n") {
		t.Fatalf("the phone fallback's first line changed: %q", plain[:min(len(plain), 100)])
	}
	last := -1
	rendered := all.String()
	for i, w := range d.Waits {
		row := botcard.EscapeMarkdown(w.Line) + briefLink(i18n.Lang(f.Lang), w.Link)
		if n := strings.Count(rendered, row); n != 1 {
			t.Fatalf("owner row %d occurs %d times in the rich cards, want exactly once", i, n)
		}
		at := strings.Index(rendered, row)
		if at <= last {
			t.Fatalf("owner row %d is out of order", i)
		}
		last = at
		if n := strings.Count(plain, w.Line); n != 1 {
			t.Fatalf("owner row %d occurs %d times in the phone fallback, want exactly once", i, n)
		}
	}
}

// The answer the card quotes is cut as Markdown: a code block the cut lands in is closed and an emphasis or link the cut
// lands in is dropped, so the quoted answer does not turn the rest of itself into code or show half a marker.
func TestBriefCardQuotesItsAnswerAsMarkdown(t *testing.T) {
	f := &modapi.BriefSnapshot{Lang: string(i18n.En), Loc: time.UTC, At: time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)}
	card := func(answer string) string {
		t.Helper()
		c, _, _ := (&Runner{prompts: &fakePrompts{}}).briefCardWithHeader(f, "Morning brief", answer, "")
		return c.Body.Elements[0].(map[string]any)["content"].(string)
	}
	long := func(s string) string {
		t.Helper()
		if n := len([]rune(s)); n <= briefAnswerRunes {
			t.Fatalf("the fixture is %d runes, not over %d", n, briefAnswerRunes)
		}
		return s
	}
	prose := strings.Repeat("Nothing needs you this morning. ", 44) // 1408 runes, so the cut lands inside the marker

	code := card(long("**Today**\n\n```\n" + strings.Repeat("log line\n", 200) + "```\n\nAll good.\n"))
	if n := strings.Count(code, "```"); n%2 != 0 {
		t.Errorf("%d fence lines, so the block swallows the rest of the answer: %q", n, code[max(0, len(code)-160):])
	}
	if !strings.HasSuffix(code, "…") {
		t.Errorf("the cut is not marked with an ellipsis: %q", code[max(0, len(code)-160):])
	}

	bold := card(long(prose + "**" + strings.Repeat("still to come ", 15)))
	if n := strings.Count(bold, "**"); n%2 != 0 {
		t.Errorf("%d emphasis markers, so the cut left one open: %q", n, bold[max(0, len(bold)-160):])
	}
	link := card(long(prose + "[the long page](https://example.com/notes/2026/11/" + strings.Repeat("a", 80) + ")"))
	if strings.Contains(link, "example.com") {
		t.Errorf("half a link is left in the answer: %q", link[max(0, len(link)-160):])
	}

	// A chart the model drew is still drawn as numbers on the card: cutting must not leave it as the block clipMarkdown
	// would drop it to.
	chart := card(long("```persona-card\n" + `{"type":"line","title":"Sleep this week","unit":"h","points":[{"label":"Mon","value":7.2},{"label":"Tue","value":6.5}]}` + "\n```\n\n" + strings.Repeat("Nothing needs you this morning. ", 44)))
	if strings.Contains(chart, "persona-card") || !strings.Contains(chart, "Mon") || !strings.Contains(chart, "7.2") {
		t.Errorf("the chart is not drawn as numbers: %q", chart[max(0, len(chart)-200):])
	}
}

func TestBriefBudgetSectionRespectsElementAndByteBudget(t *testing.T) {
	blocks := []briefBlock{
		{md: "Task alpha", plain: "Task alpha"},
		{md: "Task beta", plain: "Task beta"},
		{md: "Task gamma", plain: "Task gamma"},
	}
	wantMore := botcard.EscapeMarkdown(i18n.T(i18n.En, "assistant-feishu_cards.board_more", i18n.Args{"count": 3}))

	t.Run("exhausted element budget", func(t *testing.T) {
		c := botcard.NewCard("Brief", botcard.Blue, "")
		var plain []string
		room := briefBudget{bytes: 4000, els: 0}
		room.section(c, &plain, i18n.En, "In progress", blocks, len(blocks))
		rendered := briefCardElementText(c, "")
		if !strings.Contains(rendered, wantMore) {
			t.Fatalf("exhausted element budget dropped %q from card: %q", wantMore, rendered)
		}
		if room.bytes != 4000 {
			t.Fatalf("exhausted element budget burned bytes: left=%d, want 4000", room.bytes)
		}
		if strings.Contains(strings.Join(plain, "\n"), "Task alpha") {
			t.Fatalf("exhausted element budget listed unrendered rows in plain: %v", plain)
		}
	})

	t.Run("insufficient byte budget", func(t *testing.T) {
		c := botcard.NewCard("Brief", botcard.Blue, "")
		var plain []string
		room := briefBudget{bytes: 10, els: 1}
		room.section(c, &plain, i18n.En, "In progress", blocks, len(blocks))
		if room.bytes != 10 || room.els != 1 {
			t.Fatalf("insufficient byte budget modified room: %+v, want {bytes:10 els:1}", room)
		}
		rendered := briefCardElementText(c, "")
		if strings.Contains(rendered, "In progress") || !strings.Contains(rendered, wantMore) {
			t.Fatalf("insufficient byte budget rendered %q, want only %q", rendered, wantMore)
		}
	})

	t.Run("end-to-end briefing card", func(t *testing.T) {
		// Button-heavy Accept + Later sections exhaust room.els before Progress runs.
		// Progress rows must never vanish silently without either appearing or reporting "and N more".
		f := &modapi.BriefSnapshot{
			Lang:           string(i18n.En),
			Loc:            time.UTC,
			At:             time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC),
			Web:            "https://example.com",
			NorthStarLines: []string{"Availability 99%"},
			Directions: []modapi.BriefDirection{{
				Name:  "Core",
				Open:  1,
				Waits: []modapi.BriefWait{{Kind: "needs_user", TodoID: "d1", Line: "Check release"}},
			}},
			DisabledRoutines: []modapi.BriefDisabledRoutine{{Line: "Nightly paused"}},
			ProgressTotal:    4,
		}
		for i := range 10 {
			id := fmt.Sprintf("acc-%d", i)
			f.Accept = append(f.Accept, modapi.BriefBoardRow{ID: id, Summary: fmt.Sprintf("Accept item %d", i)})
		}
		f.LaterTotal = 10
		for i := range 10 {
			id := fmt.Sprintf("lat-%d", i)
			f.Later = append(f.Later, modapi.BriefBoardRow{ID: id, Summary: fmt.Sprintf("Later item %d", i)})
		}
		for i := range 4 {
			f.Progress = append(f.Progress, modapi.BriefTaskProgress{
				ID:        fmt.Sprintf("prog-%d", i),
				Title:     fmt.Sprintf("Working task %d", i),
				StageKind: "general",
			})
		}
		wantProgressMore := botcard.EscapeMarkdown(i18n.T(i18n.En, "assistant-feishu_cards.board_more", i18n.Args{"count": 4}))
		card, _, _ := (&Runner{prompts: &fakePrompts{}}).briefCardWithHeader(f, "Morning brief", "Summary line", "")
		cardText := briefCardElementText(card, "")
		if !strings.Contains(cardText, "Working task 0") && !strings.Contains(cardText, wantProgressMore) {
			t.Fatalf("Progress section silently vanished from briefing card (neither rows nor %q): %q", wantProgressMore, cardText)
		}
	})
}

func TestBriefCardUsesOverviewDigestPort(t *testing.T) {
	h := newFakeHost(t)
	h.tasks.overview = assistantwire.OverviewDigest{
		TopN: []assistantwire.OverviewPriorityItem{{
			ID: "todo_review", Kind: assistantwire.OverviewDigestKindDecision, Title: "Review release", Score: 20,
			WaitingSeconds: 3600, LifecycleState: assistantwire.OverviewLifecycleNeedsRecheck,
			DeepLink: &assistantwire.OverviewDeepLink{TodoID: "todo_review"},
		}},
		Clusters: []assistantwire.OverviewCluster{{Key: "cat", Label: "Core", Open: 1, Lifecycle: map[string]int{"needs_recheck": 1}}},
	}
	h.tasks.charts = true
	r := newRunner(h)
	facts := r.FactsAt(t.Context(), time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), "daily")
	if facts.Overview == nil || !facts.OverviewCharts {
		t.Fatal("FactsAt did not retain the digest port projection and chart switch")
	}
	card, plain, _ := r.briefCardWithHeader(facts, "Morning brief", "", "")
	raw := card.JSON()
	if !strings.Contains(raw, `"tag":"table"`) || !strings.Contains(raw, `"tag":"chart"`) {
		t.Fatalf("briefing lacks digest table/chart: %s", raw)
	}
	if !strings.Contains(raw, "Review release") || !strings.Contains(raw, "https://hub.example/todos/todo_review") {
		t.Fatalf("briefing lost digest item/deep link: %s", raw)
	}
	if !strings.Contains(plain, "Review release") {
		t.Fatalf("briefing plain fallback lost digest item: %q", plain)
	}
	facts.OverviewCharts = false
	card, _, _ = r.briefCardWithHeader(facts, "Morning brief", "", "")
	if strings.Contains(card.JSON(), `"tag":"chart"`) {
		t.Fatalf("chart kill switch ignored: %s", card.JSON())
	}
}

func TestBriefPagesPreserveOversizedLineAndLocalFallback(t *testing.T) {
	const title = "Daily briefing"
	text := "First line\n\n" + strings.Repeat("☕ \"<>&", 8000) + "\nLast line"
	card := botcard.NewCard(title, botcard.Orange, "Summary").Markdown(text)
	before := card.JSON()
	pages := splitBriefAnswerCards(card, "Phone summary")
	if len(pages) < 2 || card.JSON() != before {
		t.Fatal("expected continuations without modifying the logical card")
	}
	var joined strings.Builder
	for i, page := range pages {
		c := (*botcard.Card)(page.Card)
		if len(c.JSON()) > botcard.MaxBytes || len(c.Body.Elements) > botcard.MaxElements {
			t.Fatalf("page %d exceeds the card budget", i)
		}
		lines := []string{title}
		for _, el := range c.Body.Elements {
			part := el.(map[string]any)["content"].(string)
			joined.WriteString(part)
			lines = append(lines, part)
		}
		if page.Fallback != strings.Join(lines, "\n") {
			t.Fatalf("page %d fallback includes different content", i)
		}
	}
	if joined.String() != text {
		t.Fatal("splitting changed the original Markdown")
	}
}
