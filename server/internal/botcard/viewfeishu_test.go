package botcard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func parseTestView(t *testing.T, raw string) *wire.View {
	t.Helper()
	v, err := wire.ParseAssistantView([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAssistantView: %v\nraw: %s", err, raw)
	}
	return v
}

func cardTagsJSON(t *testing.T, c *Card) []map[string]any {
	t.Helper()
	var m struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(c.JSON()), &m); err != nil {
		t.Fatal(err)
	}
	return m.Body.Elements
}

func TestViewFeishuCardChart(t *testing.T) {
	v := parseTestView(t, `{
		"title": "复利对比",
		"fallback": "复利十年 21,589 元，单利 18,000 元。",
		"sections": [{"items": [{
			"type": "chart", "kind": "line", "title": "每年末金额",
			"series": [{"name": "复利", "points": [
				{"label": "1", "value": 10800}, {"label": "5", "value": 14693}, {"label": "10", "value": 21589}]}]
		}]}]
	}`)
	c := ViewFeishuCard(v)
	if c == nil {
		t.Fatal("expected card")
	}
	js := c.JSON()
	if !strings.Contains(js, `"tag":"chart"`) {
		t.Fatalf("missing native chart element: %s", js)
	}
	if !strings.Contains(js, `"type":"line"`) {
		t.Fatalf("chart spec kind not line: %s", js)
	}
	if !strings.Contains(js, "复利对比") {
		t.Fatalf("title missing: %s", js)
	}
}

func TestViewFeishuCardPieAndAreaMapping(t *testing.T) {
	raw := func(kind string) string {
		return `{"fallback":"f","sections":[{"items":[{"type":"chart","kind":"` + kind + `","series":[{"points":[{"label":"a","value":1},{"label":"b","value":2}]}]}]}]}`
	}
	for _, tc := range []struct{ in, want string }{
		{"pie", "pie"}, {"donut", "pie"}, {"area", "line"}, {"bar", "bar"}, {"line", "line"},
	} {
		c := ViewFeishuCard(parseTestView(t, raw(tc.in)))
		if c == nil {
			t.Fatalf("%s: nil card", tc.in)
		}
		if !strings.Contains(c.JSON(), `"type":"`+tc.want+`"`) {
			t.Fatalf("%s: want chart type %s in %s", tc.in, tc.want, c.JSON())
		}
	}
	// candlestick has no safe Feishu mapping: a valid candle still compiles to no element.
	candle := parseTestView(t, `{"fallback":"f","sections":[{"items":[{"type":"chart","kind":"candlestick","series":[{"points":[
		{"label":"a","value":2,"open":1,"high":3,"low":0.5,"close":2},{"label":"b","value":3,"open":2,"high":4,"low":1,"close":3}]}]}]}]}`)
	if els := ViewFeishuElements(candle, nil); len(els) != 0 {
		t.Fatalf("candlestick should be skipped, got %v", els)
	}
}

func TestViewFeishuCardStats(t *testing.T) {
	v := parseTestView(t, `{
		"fallback": "三个指标",
		"sections": [{"items": [{"type": "stat_grid", "stats": [
			{"label": "第10年金额", "value": "¥21,589", "detail": "本金+利息", "tone": "positive"},
			{"label": "累计利息", "value": "¥11,589"},
			{"label": "多赚", "value": "¥3,589", "tone": "danger"}
		]}]}]
	}`)
	c := ViewFeishuCard(v)
	if c == nil {
		t.Fatal("expected card")
	}
	js := c.JSON()
	if !strings.Contains(js, `"tag":"column_set"`) || !strings.Contains(js, "¥21,589") {
		t.Fatalf("stat row missing: %s", js)
	}
	if !strings.Contains(js, "green") || !strings.Contains(js, "red") {
		t.Fatalf("tone colors missing: %s", js)
	}
}

func TestViewFeishuCardMetricShorthand(t *testing.T) {
	v := parseTestView(t, `{"fallback":"f","sections":[{"items":[{"type":"metric","label":"当前","value":"42%"}]}]}`)
	els := ViewFeishuElements(v, nil)
	if len(els) != 1 {
		t.Fatalf("got %d elements", len(els))
	}
	if els[0].(map[string]any)["tag"] != "column_set" {
		t.Fatalf("metric should compile to column_set: %#v", els[0])
	}
}

func TestViewFeishuCardTable(t *testing.T) {
	v := parseTestView(t, `{
		"fallback": "表格",
		"sections": [{"items": [{
			"type": "table",
			"columns": [{"title": "年份", "align": "start"}, {"title": "金额", "align": "end"}],
			"rows": [["1", "10800"], ["10", "21589"]]
		}]}]
	}`)
	c := ViewFeishuCard(v)
	if c == nil || !strings.Contains(c.JSON(), `"tag":"table"`) {
		t.Fatalf("table missing: %v", c)
	}
	if !strings.Contains(c.JSON(), "21589") {
		t.Fatalf("row value missing")
	}
}

func TestViewFeishuCardUnsupportedOnlyReturnsNil(t *testing.T) {
	for _, raw := range []string{
		`{"fallback":"f","sections":[{"items":[{"type":"html","html":"<script>x</script>"}]}]}`,
		`{"fallback":"f","sections":[]}`,
	} {
		if c := ViewFeishuCard(parseTestView(t, raw)); c != nil {
			t.Fatalf("expected nil for %s, got %s", raw, c.JSON())
		}
	}
}

func TestViewFeishuCardBoundsAndEscaping(t *testing.T) {
	// The schema already caps stat_grid at 6; the compiler keeps a defensive cap for
	// directly-constructed views.
	stats := make([]wire.Stat, 12)
	for i := range stats {
		stats[i] = wire.Stat{Label: "s", Value: "v"}
	}
	c := ViewFeishuCard(&wire.View{
		Fallback: "f",
		Sections: []wire.Section{{Items: []wire.Component{{Type: wire.ComponentStatGrid, Stats: stats}}}},
	})
	if c == nil {
		t.Fatal("card nil")
	}
	var m struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(c.JSON()), &m); err != nil {
		t.Fatal(err)
	}
	var cols int
	for _, e := range m.Body.Elements {
		if e["tag"] == "column_set" {
			cols = len(e["columns"].([]any))
		}
	}
	if cols != viewFeishuMaxStats {
		t.Fatalf("columns = %d, want %d", cols, viewFeishuMaxStats)
	}

	// wide table rows are capped by the cell-component budget with an omitted indicator.
	tcols := make([]wire.TableColumn, 8)
	for i := range tcols {
		tcols[i] = wire.TableColumn{Title: "c"}
	}
	rows := make([][]string, 40)
	for i := range rows {
		rows[i] = []string{"v", "v", "v", "v", "v", "v", "v", "v"}
	}
	c = ViewFeishuCard(&wire.View{
		Fallback: "f",
		Sections: []wire.Section{{Items: []wire.Component{{
			Type:    wire.ComponentTable,
			Columns: tcols,
			Rows:    rows,
		}}}},
	})
	if c == nil || !strings.Contains(c.JSON(), "… +27") {
		t.Fatalf("expected cell-budget omitted-row marker, got %v", c)
	}

	// more than 8 columns has no faithful compact mapping: no card.
	wideCols := make([]wire.TableColumn, 9)
	for i := range wideCols {
		wideCols[i] = wire.TableColumn{Title: "c"}
	}
	if c := ViewFeishuCard(&wire.View{
		Fallback: "f",
		Sections: []wire.Section{{Items: []wire.Component{{
			Type: wire.ComponentTable, Columns: wideCols, Rows: [][]string{{"1", "2", "3", "4", "5", "6", "7", "8", "9"}},
		}}}},
	}); c != nil {
		t.Fatalf("over-wide table should be skipped, got %s", c.JSON())
	}

	// injection payload is escaped, never emitted as a raw tag
	bad := parseTestView(t, `{"fallback":"f","sections":[{"items":[{"type":"text","text":"<script>alert(1)</script>"}]}]}`)
	js := ViewFeishuCard(bad).JSON()
	if strings.Contains(js, "<script>") {
		t.Fatalf("raw script leaked: %s", js)
	}
}
