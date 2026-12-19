package cachemonitor

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

const (
	PageID     = "cache"
	OverviewID = "summary"
)

func view(params wire.UIParams, data *wire.MachineUsageSnapshot, problem string) *wire.View {
	selected, detail := strings.CutSuffix(params.State, ":detail")
	card := params.Contribution == OverviewID
	if params.Action == "window" {
		selected = params.Values["window"]
	}
	if params.Action == "detail" {
		detail = true // clients without push support call the action
	}
	if params.Action == "back" {
		detail = false
	}
	index := slices.IndexFunc(windows[:], func(w window) bool { return w.id == selected })
	if card || index < 0 {
		index = 1
	}
	words := labels(messages[language(params.Locale)])
	detail = detail && !card
	id := windows[index].id
	v := &wire.View{Title: words["name"], State: id, RefreshAfter: 60}
	if !card {
		v.Tabs = &wire.Tabs{Name: "window", Value: id, Action: wire.Action{ID: "window", Submit: true}}
		for _, w := range windows {
			v.Tabs.Items = append(v.Tabs.Items, wire.Tab{Value: w.id})
		}
	}
	if detail {
		v.Title = words["details"]
		v.State += ":detail"
	}
	if data == nil {
		v.Sections = []wire.Section{{Items: []wire.Component{{Type: wire.ComponentText, Text: words[problem]}}}}
		return v
	}
	s := aggregate(data.Entries, windows[index].size)
	switch {
	case s.total.steps == 0:
		v.Sections = []wire.Section{{Items: []wire.Component{{Type: wire.ComponentText, Text: words["empty"]}}}}
	case detail:
		v.Sections = details(words, s)
	case card:
		v.Title = words["overview"]
		v.Sections = []wire.Section{summary(words, s.total)}
	default:
		v.Sections = []wire.Section{summary(words, s.total)}
		v.Sections[0].Link = &wire.SectionLink{Title: words["details"], Action: wire.Action{
			ID: "detail", Push: &wire.Push{State: id + ":detail"},
		}}
		v.Sections = append(v.Sections, engines(words, s)...)
	}
	if data.Truncated {
		v.Sections[0].Footer = words["truncated"]
	}
	return v
}

func summary(words labels, m metrics) wire.Section {
	hit, hasInput := m.hit()
	label := words["hit"]
	value := wire.Component{Type: wire.ComponentMetric, Label: label, Value: percent(m)}
	steps := wire.Component{Type: wire.ComponentText, Style: wire.TextStyleSecondary, Text: words.format("summary", "{steps}", count(m.steps), "{cold}", count(m.cold))}
	items := []wire.Component{value, steps}
	if hasInput {
		badge, tone := words["at_target"], wire.TonePositive
		if hit < 0.9 {
			badge, tone = words["below_target"], wire.ToneDanger
		}
		items[0].Tone = tone
		items = append(items, wire.Component{Type: wire.ComponentRow, Title: words["target"],
			Badge: &wire.Badge{Text: badge, Tone: tone}})
	}
	return wire.Section{Items: items}
}

func percent(m metrics) string {
	ratio, ok := m.hit()
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*ratio)
}

func count(n int64) string { return strconv.FormatInt(n, 10) }

func modelLabel(words labels, g group) string {
	if g.model != string(wire.MachineUsageModelOther) {
		return g.model
	}
	return words["other_models"]
}

func progress(words labels, label string, m metrics) wire.Component {
	detail := words.format("steps", "{count}", count(m.steps))
	ratio, ok := m.hit()
	if !ok {
		return wire.Component{Type: wire.ComponentMetric, Label: label, Value: "—", Detail: detail}
	}
	tone := wire.TonePositive
	if ratio < 0.9 {
		tone = wire.ToneDanger
	}
	detail = words.format("progress", "{hit}", percent(m), "{steps}", count(m.steps))
	return wire.Component{Type: wire.ComponentProgress, Label: label, Detail: detail, Ratio: &ratio, Tone: tone}
}

func engines(words labels, s sample) []wire.Section {
	chart := wire.Component{Type: wire.ComponentChart, Kind: wire.ChartKindBar, Series: []wire.ChartSeries{
		{Name: words["fresh_input"]},
		{Name: words["cache_write"]},
		{Name: words["cache_read"]},
	}}
	names := slices.Sorted(maps.Keys(s.engines))
	groups := sortedGroups(s)
	out := []wire.Section{{Title: words["by_engine"], Items: []wire.Component{chart}}}
	for _, engine := range names {
		total := s.engines[engine].total
		for i, value := range [...]int64{total.input, total.write, total.read} {
			series := &chart.Series[i]
			series.Points = append(series.Points, wire.ChartPoint{Label: engine, Value: float64(value), Display: tokenCount(value)})
		}
		out[0].Items = append(out[0].Items, progress(words, engine, total))
		section := wire.Section{Title: engine}
		for _, g := range groups {
			if g.engine == engine {
				section.Items = append(section.Items, progress(words, modelLabel(words, g), s.groups[g]))
			}
		}
		out = append(out, section)
	}
	out[0].Items[0] = chart
	return out
}

func details(words labels, s sample) []wire.Section {
	intervals := [...]string{words["first_step"], "≤1m", "1–5m", "5–10m", "10–60m", ">60m"}
	matrix := wire.Component{Type: wire.ComponentTable, Columns: []wire.TableColumn{{Title: words["gap"]}}}
	for _, engine := range slices.Sorted(maps.Keys(s.engines)) {
		matrix.Columns = append(matrix.Columns, wire.TableColumn{Title: engine})
	}
	all := wire.Component{Type: wire.ComponentTable, Columns: []wire.TableColumn{
		{Title: words["gap"]}, {Title: words["hit"]},
		{Title: words["step_count"]}, {Title: words["cold_wakes"]},
	}}
	for i, gap := range intervals {
		m := s.gaps[i]
		all.Rows = append(all.Rows, []string{gap, percent(m), count(m.steps), count(m.cold)})
		row := []string{gap}
		for _, col := range matrix.Columns[1:] {
			row = append(row, percent(s.engines[col.Title].gaps[i]))
		}
		matrix.Rows = append(matrix.Rows, row)
	}
	cold := wire.Component{Type: wire.ComponentTable, Columns: []wire.TableColumn{
		{Title: words["engine"]}, {Title: words["model"]},
		{Title: words["cold_wakes"]}, {Title: words["fresh_input"]},
	}}
	for _, g := range sortedGroups(s) {
		if m := s.groups[g]; m.cold > 0 {
			cold.Rows = append(cold.Rows, []string{g.engine, modelLabel(words, g), count(m.cold), tokenCount(m.coldInput)})
		}
	}
	// The protocol limits each table to 100 rows.
	var coldItems []wire.Component
	for rows := range slices.Chunk(cold.Rows, 100) {
		table := cold
		table.Rows = rows
		coldItems = append(coldItems, table)
	}
	if len(coldItems) == 0 {
		coldItems = []wire.Component{{Type: wire.ComponentText, Text: words["no_cold_wakes"]}}
	}
	return []wire.Section{
		{Title: words["intervals"], Items: []wire.Component{all, matrix}},
		{Title: words["cold_wakes"], Footer: words["cold_definition"], Items: coldItems},
		{Items: []wire.Component{{Type: wire.ComponentButton, Title: words["back"], Action: &wire.Action{ID: "back"}}}},
	}
}
