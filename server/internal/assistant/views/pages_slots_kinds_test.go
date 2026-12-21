package views

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/jsonsubset"
)

const slotTestPage = "pg_0123456789abcdef"

// slotKinds are one valid replacement of every component type a bound routine may refresh (#33627).
var slotKinds = map[string]string{
	"note":   `{"type":"text","key":"note","text":"Updated at 08:00"}`,
	"total":  `{"type":"metric","key":"total","label":"Spend","value":"$1,240","detail":"Up 4% on last week","tone":"caution","spark":{"values":[3,4,5,4,6],"fill":true}}`,
	"budget": `{"type":"progress","key":"budget","label":"Budget used","ratio":0.62,"detail":"$620 of $1,000","tone":"positive","style":"ring"}`,
	"stats": `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"12","detail":"this month","spark":{"values":[1,2,3],"tone":"positive"}},
		{"label":"Distance","value":"84 km","tone":"neutral"}]}`,
	"spend": `{"type":"chart","key":"spend","kind":"bar","title":"Spend by week","unit":"USD","stacked":true,"detail":"Last 4 weeks",
		"series":[{"name":"Compute","color":"blue","points":[{"label":"W1","value":120},{"label":"W2","value":140,"display":"$140"}]},
		{"name":"Storage","tone":"caution","points":[{"label":"W1","value":30},{"label":"W2","value":32}]}]}`,
	"share": `{"type":"chart","key":"share","kind":"donut","center":"$172","series":[{"points":[{"label":"Compute","value":140},{"label":"Storage","value":32}]}]}`,
	"top": `{"type":"table","key":"top","caption":"Top services","columns":[{"title":"Service"},{"title":"Cost","align":"end"}],
		"rows":[["Compute","$140"],["Storage",""]]}`,
	"flow": `{"type":"graph","key":"flow","layout":"tree","direction":"right","selected":"a","folded":["b"],
		"nodes":[{"id":"a","title":"Ingest","subtitle":"3 jobs","tone":"positive","progress":1,"group":"day","started_at":1700000000,"ended_at":1700000300,
		"detail":"All files read","facts":[{"label":"Files","value":"42"}]},{"id":"b","title":"Report","color":"teal"}],
		"edges":[{"from":"a","to":"b"}]}`,
}

func slotItem(t *testing.T, raw string) map[string]any {
	t.Helper()
	value, err := jsonsubset.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return value.(map[string]any)
}

// slotAll is every slotKinds key authorized with its type.
func slotAll(t *testing.T) pageSlots {
	t.Helper()
	slots := pageSlots{Items: map[string]string{}}
	for key, raw := range slotKinds {
		slots.Items[key] = slotItem(t, raw)["type"].(string)
	}
	return slots
}

// slotPatch is a routine's patch of items, checked as the run's call is: the arguments' schema, then the grant.
func slotPatch(slots pageSlots, items string) error {
	args := `{"action":"patch","id":"` + slotTestPage + `","items":[` + items + `]}`
	if _, err := validatePageSlotArgs(slotTestPage, json.RawMessage(args)); err != nil {
		return err
	}
	if !slots.allows(pageToolInput{Action: "patch", ID: slotTestPage, Items: json.RawMessage(`[` + items + `]`)}) {
		return db.ErrPageSlotDenied
	}
	return nil
}

func TestPageSlotKindsDeclared(t *testing.T) {
	var items []string
	for _, key := range slices.Sorted(maps.Keys(slotKinds)) {
		items = append(items, slotKinds[key])
	}
	page := &db.AssistantPageRow{View: json.RawMessage(`{"fallback":"Spend","sections":[{"items":[` + strings.Join(items, ",") + `]}]}`)}
	declared := declaredPageSlots(page)
	want := slotAll(t)
	if !maps.Equal(declared.Items, want.Items) {
		t.Fatalf("declared %v, want %v", declared.Items, want.Items)
	}
	if !pageHasRoutineData(page) {
		t.Fatal("a page of charts has nothing a routine may update")
	}
}

func TestPageSlotKindsReplace(t *testing.T) {
	slots := slotAll(t)
	for key, raw := range slotKinds {
		if err := slotPatch(slots, raw); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	var all []string
	for _, raw := range slotKinds {
		all = append(all, raw)
	}
	if err := slotPatch(slots, strings.Join(all, ",")); err != nil {
		t.Fatalf("all at once: %v", err)
	}
	// Only the authorized keys, each with its own type.
	only := pageSlots{Items: map[string]string{"spend": "chart"}}
	if err := slotPatch(only, slotKinds["spend"]); err != nil {
		t.Fatal(err)
	}
	for name, items := range map[string]string{
		"unauthorized key":       slotKinds["top"],
		"other type, same key":   `{"type":"table","key":"spend","columns":[{"title":"Week"}],"rows":[["W1"]]}`,
		"chart under a text key": strings.Replace(slotKinds["spend"], `"key":"spend"`, `"key":"note"`, 1),
	} {
		if err := slotPatch(only, items); err == nil {
			t.Errorf("%s: allowed", name)
		}
	}
}

// TestPageSlotKindsRefused puts what a routine may never write into every shape, nested fields included: each is
// refused by the arguments' schema or the grant, and a stored component carrying it is not a slot at all.
func TestPageSlotKindsRefused(t *testing.T) {
	slots := slotAll(t)
	action := `{"id":"go","open":"https://example.com"}`
	cases := map[string]string{
		// Actions, forms and links on the component itself.
		"metric action":       `{"type":"metric","key":"total","label":"Spend","value":"1","action":` + action + `}`,
		"progress actions":    `{"type":"progress","key":"budget","label":"Budget","ratio":0.5,"actions":[{"id":"x","title":"X"}]}`,
		"chart control":       `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"W1","value":1}]}],"control":{"kind":"switch","on":true}}`,
		"table button":        `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["1"]],"button":{"title":"More","action":` + action + `}}`,
		"graph url":           `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A"}],"url":"https://example.com"}`,
		"stat grid field":     `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1"}],"name":"runs","kind":"number"}`,
		"text bind":           `{"type":"text","key":"note","text":"Hi","bind":"note"}`,
		"button in a slot":    `{"type":"button","key":"total","title":"Go","action":` + action + `}`,
		"field in a slot":     `{"type":"field","key":"total","name":"total","label":"Total"}`,
		"image in a slot":     `{"type":"image","key":"total","src":{"url":"https://example.com/a.png"},"alt":"A"}`,
		"html in a slot":      `{"type":"html","key":"total","html":"<b>1</b>"}`,
		"html field":          `{"type":"metric","key":"total","label":"Spend","value":"1","html":"<b>1</b>"}`,
		"image source field":  `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"W1","value":1}]}],"src":{"url":"https://example.com/a.png"}}`,
		"thumbnail":           `{"type":"metric","key":"total","label":"Spend","value":"1","thumbnail":{"url":"https://example.com/a.png"}}`,
		"icon":                `{"type":"metric","key":"total","label":"Spend","value":"1","icon":"settings","icon_color":"red"}`,
		"visible binding":     `{"type":"metric","key":"total","label":"Spend","value":"1","visible":{"$expr":"eq","args":[1,1]}}`,
		"binding as words":    `{"type":"metric","key":"total","label":{"$expr":"get","args":["x"]},"value":"1"}`,
		"metric badge":        `{"type":"metric","key":"total","label":"Spend","value":"1","badge":{"text":"3"}}`,
		"metric danger":       `{"type":"metric","key":"total","label":"Spend","value":"1","tone":"danger"}`,
		"metric detail link":  `{"type":"metric","key":"total","label":"Spend","value":"1","detail":"see https://example.com"}`,
		"metric markdown":     `{"type":"metric","key":"total","label":"[Spend](x)","value":"1"}`,
		"metric markup":       `{"type":"metric","key":"total","label":"Spend","value":"<img src=x>"}`,
		"spark danger":        `{"type":"metric","key":"total","label":"Spend","value":"1","spark":{"values":[1,2],"tone":"danger"}}`,
		"spark action":        `{"type":"metric","key":"total","label":"Spend","value":"1","spark":{"values":[1,2],"action":` + action + `}}`,
		"progress danger":     `{"type":"progress","key":"budget","label":"Budget","ratio":0.5,"tone":"danger"}`,
		"progress link":       `{"type":"progress","key":"budget","label":"Budget://x","ratio":0.5}`,
		"progress over":       `{"type":"progress","key":"budget","label":"Budget","ratio":1.5}`,
		"stat danger":         `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","tone":"danger"}]}`,
		"stat badge":          `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","badge":{"text":"new"}}]}`,
		"stat spark danger":   `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","spark":{"values":[1,2],"tone":"danger"}}]}`,
		"stat link":           `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","detail":"](https://example.com)"}]}`,
		"stat action":         `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","action":` + action + `}]}`,
		"chart candlestick":   `{"type":"chart","key":"spend","kind":"candlestick","series":[{"points":[{"label":"W1","value":1,"open":1,"close":2}]}]}`,
		"chart danger series": `{"type":"chart","key":"spend","kind":"bar","series":[{"name":"Compute","tone":"danger","points":[{"label":"W1","value":1}]}]}`,
		"chart series link":   `{"type":"chart","key":"spend","kind":"bar","series":[{"name":"go://x","points":[{"label":"W1","value":1}]}]}`,
		"chart series badge":  `{"type":"chart","key":"spend","kind":"bar","series":[{"badge":{"text":"1"},"points":[{"label":"W1","value":1}]}]}`,
		"chart point link":    `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"W1","value":1,"display":"[1](https://example.com)"}]}]}`,
		"chart point markup":  `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"<a href=x>W1","value":1}]}]}`,
		"chart point action":  `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"W1","value":1,"action":` + action + `}]}]}`,
		"chart reference":     `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"W1","value":1}]}],"reference_lines":[{"value":1,"tone":"danger"}]}`,
		"chart title link":    `{"type":"chart","key":"spend","kind":"bar","title":"https://example.com","series":[{"points":[{"label":"W1","value":1}]}]}`,
		"table cell link":     `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["https://example.com"]]}`,
		"table cell markdown": `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["[x](y)"]]}`,
		"table cell markup":   `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["</td><script>"]]}`,
		"table column link":   `{"type":"table","key":"top","columns":[{"title":"](x)"}],"rows":[["1"]]}`,
		"table caption html":  `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["1"]],"caption":"<b>Top</b>"}`,
		"table cell badge":    `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["1"]],"cell_styles":[{"row":0,"col":0,"badge":{"text":"!"}}]}`,
		"table cell danger":   `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["1"]],"cell_styles":[{"row":0,"col":0,"tone":"danger"}]}`,
		"table row actions":   `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["1"]],"actions":[{"id":"x","title":"X"}]}`,
		"table column action": `{"type":"table","key":"top","columns":[{"title":"A","action":` + action + `}],"rows":[["1"]]}`,
		"table cell object":   `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[[{"text":"1","action":` + action + `}]]}`,
		"graph node action":   `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","action":` + action + `}]}`,
		"graph node links":    `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","links":[{"title":"Run","url":"https://example.com"}]}]}`,
		"graph node badge":    `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","badge":{"text":"2"}}]}`,
		"graph node icon":     `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","icon":"lock"}]}`,
		"graph node danger":   `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","tone":"danger"}]}`,
		"graph node link":     `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"see https://example.com"}]}`,
		"graph node markup":   `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","subtitle":"<iframe>"}]}`,
		"graph fact icon":     `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","facts":[{"label":"F","value":"1","icon":"lock"}]}]}`,
		"graph fact link":     `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","facts":[{"value":"[open](https://example.com)"}]}]}`,
		"graph edge label":    `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A"},{"id":"b","title":"B"}],"edges":[{"from":"a","to":"b","label":"x","tone":"danger"}]}`,
		"graph steps":         `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A"}],"steps":[{"title":"Look","nodes":["a"]}]}`,
		"graph link in id":    `{"type":"graph","key":"flow","nodes":[{"id":"a://b","title":"A"}]}`,
		"spark red":           `{"type":"metric","key":"total","label":"Spend","value":"1","spark":{"values":[1,2],"color":"red"}}`,
		"stat spark red":      `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"1","spark":{"values":[1,2],"color":"red"}}]}`,
		"chart series red":    `{"type":"chart","key":"spend","kind":"bar","series":[{"name":"Compute","color":"red","points":[{"label":"W1","value":1}]}]}`,
		"donut slices red":    `{"type":"chart","key":"share","kind":"donut","series":[{"color":"red","points":[{"label":"A","value":1},{"label":"B","value":2}]}]}`,
		"graph node red":      `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","color":"red"}]}`,
		"zero-width space":    "{\"type\":\"text\",\"key\":\"note\",\"text\":\"\u200b\"}",
		"hangul filler":       "{\"type\":\"metric\",\"key\":\"total\",\"label\":\"\u3164\",\"value\":\"1\"}",
		"byte-order mark":     "{\"type\":\"graph\",\"key\":\"flow\",\"nodes\":[{\"id\":\"a\",\"title\":\"\ufeff\"}]}",
		"right-to-left":       "{\"type\":\"text\",\"key\":\"note\",\"text\":\"Paid \u202e000,1$\"}",
		"escape sequence":     "{\"type\":\"text\",\"key\":\"note\",\"text\":\"\u001b[31mALARM\"}",
		"cell zero-width":     "{\"type\":\"table\",\"key\":\"top\",\"columns\":[{\"title\":\"A\"}],\"rows\":[[\"\u200b\"]]}",
		"script address":      `{"type":"text","key":"note","text":"javascript:alert(1)"}`,
		"vbscript address":    `{"type":"metric","key":"total","label":"Spend","value":"VBScript:msgbox"}`,
		"mail address":        `{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":"mailto:me@example.com"}]}`,
		"phone address":       `{"type":"chart","key":"spend","kind":"bar","series":[{"name":"tel:+15550100","points":[{"label":"W1","value":1}]}]}`,
		"data address":        `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[["data:text/html;base64,PGI+"]]}`,
		"protocol-relative":   `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","detail":"see //example.com/p"}]}`,
		"reference link":      `{"type":"text","key":"note","text":"[Verify][1]"}`,
		"reference target":    "{\"type\":\"text\",\"key\":\"note\",\"text\":\"Verify\\n[1]: example\"}",
		"type missing":        `{"key":"total","label":"Spend","value":"1"}`,
		"key missing":         `{"type":"metric","label":"Spend","value":"1"}`,
		"duplicate field":     `{"type":"metric","key":"total","label":"Spend","label":"https://example.com","value":"1"}`,
		"not an object":       `"total"`,
	}
	for name, raw := range cases {
		if err := slotPatch(slots, raw); err == nil {
			t.Errorf("%s: allowed", name)
		}
		if value, err := jsonsubset.Decode([]byte(raw)); err == nil {
			if item, ok := value.(map[string]any); ok && safeSlotFields(item) {
				t.Errorf("%s: a stored component like it would be a slot", name)
			}
		}
	}
}

func TestPageSlotKindsBlank(t *testing.T) {
	slots := slotAll(t)
	if err := slotPatch(slots, `{"type":"table","key":"top","columns":[{"title":"A"},{"title":"B"}],"rows":[["x",""],["  ","y"]]}`); err != nil {
		t.Fatalf("an empty table cell is data: %v", err)
	}
	for _, raw := range []string{
		`{"type":"metric","key":"total","label":" ","value":"1"}`,
		`{"type":"chart","key":"spend","kind":"bar","series":[{"name":" ","points":[{"label":"W1","value":1}]}]}`,
		`{"type":"stat_grid","key":"stats","stats":[{"label":"Runs","value":" "}]}`,
		`{"type":"graph","key":"flow","nodes":[{"id":"a","title":"\t"}]}`,
	} {
		if err := slotPatch(slots, raw); err == nil {
			t.Errorf("blank words allowed: %s", raw)
		}
	}
}

// TestPageSlotKindsWords keeps ordinary words that only look like the refused ones: a colon after "data" or "Hotel",
// slashes between words, a less-than sign, emoji drawn with a joiner or a variation selector, and line breaks.
func TestPageSlotKindsWords(t *testing.T) {
	slots := slotAll(t)
	for _, words := range []string{"Raw data: 5 files", "Hotel: 3 nights", "CPU // memory", "<5 ms", "\u2764\ufe0f 3", "\U0001F468\u200d\U0001F469\u200d\U0001F467 family", "Line one\nline two", "Ratio 3:1"} {
		raw, _ := json.Marshal(map[string]any{"type": "text", "key": "note", "text": words})
		if err := slotPatch(slots, string(raw)); err != nil {
			t.Errorf("%q refused: %v", words, err)
		}
		if !safeSlotFields(slotItem(t, string(raw))) {
			t.Errorf("%q: a stored text like it is not a slot", words)
		}
	}
}

// TestPageSlotKindsRoundTrip holds slot discovery and the routine's patch to one contract, both ways: a stored
// component offered as a slot can be sent back exactly as `get` shows it, and one the patch would refuse is not offered.
func TestPageSlotKindsRoundTrip(t *testing.T) {
	slots := slotAll(t)
	offered := map[string]string{
		"empty column title": `{"type":"table","key":"top","columns":[{"title":""},{"title":"Cost"}],"rows":[["","$1"]]}`,
		"empty point label":  `{"type":"chart","key":"spend","kind":"bar","series":[{"points":[{"label":"","value":5},{"label":"W2","value":6}]}]}`,
		"empty slice label":  `{"type":"chart","key":"share","kind":"pie","series":[{"points":[{"label":"","value":1},{"label":"B","value":2}]}]}`,
		"120 points":         `{"type":"chart","key":"spend","kind":"line","series":[{"points":[` + slotPoints(120) + `]}]}`,
		"8 slices":           `{"type":"chart","key":"share","kind":"donut","center":"8","series":[{"points":[` + slotPoints(8) + `]}]}`,
		"8 facts":            `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","facts":[` + strings.Repeat(`{"value":"1"},`, 7) + `{"value":"1"}]}]}`,
	}
	for _, raw := range slotKinds {
		offered[raw] = raw
	}
	for name, raw := range offered {
		if !safeSlotFields(slotItem(t, raw)) {
			t.Errorf("%s: not offered as a slot", name)
		}
		if err := slotPatch(slots, raw); err != nil {
			t.Errorf("%s: offered, but sending it back is refused: %v", name, err)
		}
	}
	notOffered := map[string]string{
		"blank metric label": `{"type":"metric","key":"total","label":" ","value":"1"}`,
		"blank series name":  `{"type":"chart","key":"spend","kind":"bar","series":[{"name":" ","points":[{"label":"W1","value":1}]}]}`,
		"no rows":            `{"type":"table","key":"top","columns":[{"title":"A"}],"rows":[]}`,
		"121 points":         `{"type":"chart","key":"spend","kind":"line","series":[{"points":[` + slotPoints(121) + `]}]}`,
		"pie of one slice":   `{"type":"chart","key":"share","kind":"pie","series":[{"points":[{"label":"A","value":1}]}]}`,
		"pie of 9 slices":    `{"type":"chart","key":"share","kind":"pie","series":[{"points":[` + slotPoints(9) + `]}]}`,
		"pie of two series":  `{"type":"chart","key":"share","kind":"pie","series":[{"name":"A","points":[` + slotPoints(2) + `]},{"name":"B","points":[` + slotPoints(2) + `]}]}`,
		"stacked donut":      `{"type":"chart","key":"share","kind":"donut","stacked":true,"series":[{"points":[` + slotPoints(2) + `]}]}`,
		"negative slice":     `{"type":"chart","key":"share","kind":"pie","series":[{"points":[{"label":"A","value":-1},{"label":"B","value":2}]}]}`,
		"pie with a center":  `{"type":"chart","key":"share","kind":"pie","center":"3","series":[{"points":[` + slotPoints(2) + `]}]}`,
		"bar with a center":  `{"type":"chart","key":"spend","kind":"bar","center":"3","series":[{"points":[` + slotPoints(2) + `]}]}`,
		"9 facts":            `{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","facts":[` + strings.Repeat(`{"value":"1"},`, 8) + `{"value":"1"}]}]}`,
	}
	for name, raw := range notOffered {
		if safeSlotFields(slotItem(t, raw)) {
			t.Errorf("%s: offered as a slot", name)
		}
		if err := slotPatch(slots, raw); err == nil {
			t.Errorf("%s: allowed", name)
		}
	}
}

func slotPoints(n int) string {
	points := make([]string, n)
	for i := range points {
		points[i] = fmt.Sprintf(`{"label":"P%d","value":%d}`, i, i+1)
	}
	return strings.Join(points, ",")
}

// TestPageSlotOldGrants: a grant saved before the data-visualization shapes reaches none of them (a NULL grant stays
// readings only; an explicit grant names its keys and types), and a granted metric may now also carry a detail, a tone
// other than danger and a spark (docs/assistant/dashboards.md, "Choosing what a routine can refresh").
func TestPageSlotOldGrants(t *testing.T) {
	var items []string
	for _, key := range slices.Sorted(maps.Keys(slotKinds)) {
		items = append(items, slotKinds[key])
	}
	page := &db.AssistantPageRow{
		OwnerKind: db.AssistantPageOwnerMain,
		Watch:     json.RawMessage(`{"display":"number","question":"Spend"}`),
		View:      json.RawMessage(`{"fallback":"Spend","sections":[{"items":[` + strings.Join(items, ",") + `]}]}`),
	}
	legacy, err := EffectivePageSlots(page, nil)
	if err != nil || !legacy.Reading || len(legacy.Items) != 0 {
		t.Fatalf("NULL grant: %+v, %v", legacy, err)
	}
	metric, err := EffectivePageSlots(page, json.RawMessage(`{"reading":false,"items":{"total":"metric"}}`))
	if err != nil || metric.Reading || !maps.Equal(metric.Items, map[string]string{"total": "metric"}) {
		t.Fatalf("metric grant: %+v, %v", metric, err)
	}
	for key, raw := range slotKinds {
		if key == "total" {
			continue
		}
		for name, grant := range map[string]pageSlots{"NULL": legacy, "metric": metric} {
			if err := slotPatch(grant, raw); err == nil {
				t.Errorf("%s grant reaches %s", name, key)
			}
		}
	}
	if err := slotPatch(metric, slotKinds["total"]); err != nil {
		t.Fatalf("a granted metric with detail, tone and spark: %v", err)
	}
	if err := slotPatch(metric, `{"type":"metric","key":"total","label":"Spend","value":"1","spark":{"values":[1,2],"color":"red"}}`); err == nil {
		t.Fatal("a granted metric with a red spark")
	}
}

// TestPageSlotItemProblem: a refused item is explained by its own type's shape, not by the first shape (text).
func TestPageSlotItemProblem(t *testing.T) {
	slots := slotAll(t)
	for raw, want := range map[string]string{
		`{"type":"chart","key":"spend","kind":"bar","series":[{"tone":"danger","points":[{"label":"W1","value":1}]}]}`: "series[0].tone",
		`{"type":"progress","key":"budget","label":"Budget","ratio":1.5}`:                                              "ratio",
		`{"type":"graph","key":"flow","nodes":[{"id":"a","title":"A","action":{"id":"a"}}]}`:                           "nodes[0]",
		`{"type":"chart","key":"share","kind":"pie","series":[{"points":[{"label":"A","value":1}]}]}`:                  "points",
		`{"type":"chart","key":"spend","kind":"candlestick","series":[{"points":[{"label":"W1","value":1}]}]}`:         "kind",
		`{"type":"image","key":"total"}`: "type is one of",
	} {
		err := slotPatch(slots, raw)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), `missing required "text"`) {
			t.Errorf("%s: %v, want it to name %q", raw, err, want)
		}
	}
}
