package wire

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func chartViewV17(t *testing.T, chart string) *View {
	t.Helper()
	var v View
	if err := json.Unmarshal([]byte(`{"sections":[{"items":[`+chart+`]}]}`), &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestCheckViewV17Charts(t *testing.T) {
	cases := []struct {
		name, chart, err string
	}{
		{"plain v2 chart", `{"type":"chart","kind":"bar","series":[{"points":[{"label":"Mon","value":1}]}]}`, ""},
		{"reference line and band", `{"type":"chart","kind":"line","series":[{"points":[{"label":"Mon","value":61}]}],
			"reference_lines":[{"value":60,"label":"Goal","tone":"positive"}],
			"reference_bands":[{"from":55,"to":65,"label":"Normal","axis":"left"}]}`, ""},
		{"bar and line on two axes", `{"type":"chart","kind":"bar","unit":"steps","right_unit":"h","series":[
			{"name":"Steps","points":[{"label":"Mon","value":8000},{"label":"Tue","value":0,"missing":true}]},
			{"name":"Sleep","kind":"line","axis":"right","points":[{"label":"Mon","value":7.5},{"label":"Tue","value":6}]}]}`, ""},
		{"area series", `{"type":"chart","kind":"line","series":[{"name":"a","kind":"area","points":[{"label":"x","value":1}]},
			{"name":"b","points":[{"label":"x","value":2}]}]}`, ""},
		{"unknown series kind", `{"type":"chart","kind":"line","series":[{"kind":"pie","points":[{"label":"x","value":1}]}]}`, "kind"},
		{"unknown axis", `{"type":"chart","kind":"line","series":[{"axis":"top","points":[{"label":"x","value":1}]}]}`, "axis"},
		{"right_unit without right series", `{"type":"chart","kind":"line","right_unit":"h","series":[{"points":[{"label":"x","value":1}]}]}`, "right_unit"},
		{"band from not below to", `{"type":"chart","kind":"line","series":[{"points":[{"label":"x","value":1}]}],
			"reference_bands":[{"from":5,"to":5}]}`, "from below to"},
		{"band unknown axis", `{"type":"chart","kind":"line","series":[{"points":[{"label":"x","value":1}]}],
			"reference_bands":[{"from":1,"to":5,"axis":"top"}]}`, "axis"},
		{"all missing series", `{"type":"chart","kind":"line","series":[{"points":[{"label":"x","value":0,"missing":true}]}]}`, "not missing"},
		{"candlestick with axis", `{"type":"chart","kind":"candlestick","series":[{"axis":"right","points":[
			{"label":"x","value":1,"open":1,"high":2,"low":0.5,"close":1}]}]}`, "bar, line or area"},
		{"donut with missing point", `{"type":"chart","kind":"donut","series":[{"points":[
			{"label":"a","value":1},{"label":"b","value":2},{"label":"c","value":0,"missing":true}]}]}`, "bar, line or area"},
		{"pie with reference line", `{"type":"chart","kind":"pie","series":[{"points":[
			{"label":"a","value":1},{"label":"b","value":2}]}],"reference_lines":[{"value":1}]}`, "bar, line or area"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckView(chartViewV17(t, tt.chart))
			if tt.err == "" {
				if err != nil {
					t.Fatalf("CheckView: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("CheckView = %v, want an error with %q", err, tt.err)
			}
		})
	}
}

func TestCheckViewV17RefusesTooManyReferences(t *testing.T) {
	lines := strings.Repeat(`{"value":1},`, 9)
	chart := `{"type":"chart","kind":"line","series":[{"points":[{"label":"x","value":1}]}],"reference_lines":[` +
		strings.TrimSuffix(lines, ",") + `]}`
	if err := CheckView(chartViewV17(t, chart)); err == nil {
		t.Fatal("nine reference lines are accepted")
	}
	bands := strings.Repeat(`{"from":1,"to":2},`, 7)
	chart = `{"type":"chart","kind":"line","series":[{"points":[{"label":"x","value":1}]}],"reference_bands":[` +
		strings.TrimSuffix(bands, ",") + `]}`
	if err := CheckView(chartViewV17(t, chart)); err == nil {
		t.Fatal("seven reference bands are accepted")
	}
}

func TestNormalizeChartPointsJSONFillsMissingValue(t *testing.T) {
	raw := []byte(`{"fallback":"Weight","sections":[{"items":[{"type":"chart","kind":"line","series":[{"points":[
		{"label":"Mon","value":61},{"label":"Tue","missing":true},{"label":"Wed","value":60.5}]}]}]}]}`)
	if err := ValidateJSON("View", raw); err == nil {
		t.Fatal("the schema accepts a point without a value; the normalization test proves nothing")
	}
	got := NormalizeChartPointsJSON(raw)
	if err := ValidateJSON("View", got); err != nil {
		t.Fatalf("normalized view: %v", err)
	}
	v, err := DecodeCheckedViewJSON(raw)
	if err != nil {
		t.Fatalf("DecodeCheckedViewJSON: %v", err)
	}
	pt := v.Sections[0].Items[0].Series[0].Points[1]
	if !pt.Missing || pt.Value != 0 || pt.Label != "Tue" {
		t.Fatalf("point = %+v, want Tue missing with value 0", pt)
	}
	av, err := ParseAssistantView(raw)
	if err != nil {
		t.Fatalf("ParseAssistantView: %v", err)
	}
	if pt := av.Sections[0].Items[0].Series[0].Points[1]; !pt.Missing || pt.Value != 0 {
		t.Fatalf("assistant point = %+v", pt)
	}
	// A bare component, as the assistant may send it.
	comp := []byte(`{"type":"chart","kind":"bar","fallback":"Steps","series":[{"points":[{"label":"Mon","value":1},{"label":"Tue","missing":true}]}]}`)
	if _, err := ParseAssistantView(comp); err != nil {
		t.Fatalf("ParseAssistantView component: %v", err)
	}
}

func TestNormalizeChartPointsJSONKeepsOtherBytes(t *testing.T) {
	for _, raw := range []string{
		`{"sections":[{"items":[{"type":"chart","kind":"line","series":[{"points":[{"label":"a","value":1}]}]}]}]}`,
		// a missing point that has its value stays as it is
		`{"sections":[{"items":[{"type":"chart","kind":"line","series":[{"points":[{"label":"a","value":3,"missing":true},{"label":"b","value":1}]}]}]}]}`,
		// "missing" outside points (a text) is not a point
		`{"sections":[{"items":[{"type":"text","text":"missing","missing":true}]}]}`,
		`not json "missing"`,
	} {
		if got := NormalizeChartPointsJSON([]byte(raw)); !bytes.Equal(got, []byte(raw)) {
			t.Fatalf("NormalizeChartPointsJSON(%s) = %s, want the same bytes", raw, got)
		}
	}
}

func TestChartUsesV17(t *testing.T) {
	old := chartViewV17(t, `{"type":"chart","kind":"bar","unit":"kg","stacked":true,"series":[{"name":"a","points":[{"label":"x","value":1}]},{"name":"b","points":[{"label":"x","value":2}]}]}`)
	if ChartUsesV17(&old.Sections[0].Items[0]) {
		t.Fatal("a v2 chart is said to use UI version 17")
	}
	for _, c := range []string{
		`{"type":"chart","kind":"bar","right_unit":"h","series":[{"axis":"right","points":[{"label":"x","value":1}]}]}`,
		`{"type":"chart","kind":"bar","series":[{"kind":"line","points":[{"label":"x","value":1}]}]}`,
		`{"type":"chart","kind":"bar","series":[{"points":[{"label":"x","value":1},{"label":"y","value":0,"missing":true}]}]}`,
		`{"type":"chart","kind":"bar","series":[{"points":[{"label":"x","value":1}]}],"reference_lines":[{"value":1}]}`,
		`{"type":"chart","kind":"bar","series":[{"points":[{"label":"x","value":1}]}],"reference_bands":[{"from":1,"to":2}]}`,
	} {
		v := chartViewV17(t, c)
		if !ChartUsesV17(&v.Sections[0].Items[0]) {
			t.Fatalf("%s is not said to use UI version 17", c)
		}
	}
}
