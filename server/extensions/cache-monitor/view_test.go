package cachemonitor

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestWindowsAndColdWakeBoundaries(test *testing.T) {
	entries := []wire.MachineUsageEntry{
		{Engine: "codex", AgeMs: time.Hour.Milliseconds(), Input: 4, CacheWrite: 6, CacheRead: 90},
		{Engine: "agy", AgeMs: time.Hour.Milliseconds() + 1, Input: coldInput},
	}
	for _, duration := range []time.Duration{time.Minute, 5 * time.Minute, 10 * time.Minute, time.Hour, time.Hour + time.Millisecond} {
		gap := duration.Milliseconds()
		entries = append(entries, wire.MachineUsageEntry{Engine: "codex", AgeMs: (7 * 24 * time.Hour).Milliseconds(), Input: coldInput, GapMs: &gap})
	}
	if recent := aggregate(entries, time.Hour); recent.total.steps != 1 || percent(recent.total) != "90.0%" {
		test.Fatalf("hour boundary or denominator: %+v", recent.total)
	}
	if day := aggregate(entries, 24*time.Hour); day.total.steps != 2 || day.total.cold != 0 {
		test.Fatalf("first request counted as a cold wake: %+v", day.total)
	}
	week := aggregate(entries, 7*24*time.Hour)
	if week.total.steps != 7 || week.total.cold != 5 || week.total.coldInput != 250000 {
		test.Fatalf("week totals: %+v", week.total)
	}
	for index, bucket := range week.gaps[1:] {
		if bucket.steps != 1 || bucket.cold != 1 {
			test.Errorf("gap %d: %+v", index+1, bucket)
		}
	}
	gap := int64(0)
	steps := aggregate([]wire.MachineUsageEntry{{Input: coldInput - 1, GapMs: &gap}, {Input: coldInput, CacheRead: 1, GapMs: &gap}, {Input: coldInput, GapMs: &gap}}, time.Hour)
	if steps.total.cold != 1 || steps.gaps[1].cold != 1 || percent(metrics{steps: 1}) != "—" {
		test.Fatal("zero gap, input threshold, cached reads or missing denominator misclassified")
	}
}

func TestLocalizedProtocolViews(test *testing.T) {
	gap := int64(60000)
	snapshot := &wire.MachineUsageSnapshot{Truncated: true, Entries: []wire.MachineUsageEntry{
		{Engine: "agy", Model: "gemini-2.5-pro", CacheRead: 100, AgeMs: 120000},
		{Engine: "agy", Model: wire.MachineUsageModelOther, Input: coldInput, GapMs: &gap, AgeMs: 60000},
	}}
	for _, locale := range []string{"en-US", "zh-Hans", "ja"} {
		words := messages[language(locale)]
		card := view(wire.UIParams{Locale: locale, Contribution: OverviewID, State: "7d:detail"}, snapshot, "")
		if card.Title != words["overview"] || card.State != "24h" || card.Tabs != nil || len(card.Sections) != 1 || card.Sections[0].Items[0].Value != "0.2%" {
			test.Fatalf("%s overview: %+v", locale, card)
		}
		page := view(wire.UIParams{Locale: locale, Contribution: PageID, Action: "window", Values: map[string]string{"window": "7d"}}, snapshot, "")
		if page.Tabs.Value != "7d" || page.Sections[0].Link.Action.Push.State != "7d:detail" || len(page.Sections[1].Items[0].Series) != 3 {
			test.Fatalf("%s page: %+v", locale, page)
		}
		detail := view(wire.UIParams{Locale: locale, State: "7d:detail"}, snapshot, "")
		if detail.Title != words["details"] || len(detail.Sections[0].Items[0].Rows) != 6 || detail.Sections[1].Items[0].Rows[0][1] != words["other_models"] || detail.Sections[1].Items[0].Rows[0][3] != "50K" {
			test.Fatalf("%s detail: %+v", locale, detail)
		}
		for _, result := range []*wire.View{card, page, detail} {
			raw, err := json.Marshal(result)
			if err != nil || wire.CheckViewJSON(raw) != nil || result.Sections[0].Footer == "" || result.Sections[0].Footer != words["truncated"] {
				test.Fatalf("%s invalid or unlabeled partial view: %s", locale, raw)
			}
		}
	}
}

func TestNoSelectionNeverReadsUsage(test *testing.T) {
	request := &ext.UIRequest{UIParams: wire.UIParams{Contribution: PageID, Locale: "en", State: "private", Values: map[string]string{"usage_machine": "private"}}}
	program := Program()
	init := &ext.Init{InitializeParams: wire.InitializeParams{Granted: wire.Permissions{Hub: []string{"machines.usage.read"}}}}
	if _, err := program.Init(test.Context(), init, nil); err != nil {
		test.Fatal(err)
	}
	result, err := program.UI[PageID].Render(test.Context(), request)
	raw, _ := json.Marshal(result)
	if err != nil || strings.Contains(string(raw), "private") || result.State != "24h" || result.Sections[0].Items[0].Text != messages["en"]["choose_machine"] {
		test.Fatalf("request supplied a machine or exposed state: %s %v", raw, err)
	}
}
