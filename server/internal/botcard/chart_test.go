package botcard

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestChartBlockWhitelistFieldsAndPlainText(t *testing.T) {
	points := []ChartPoint{
		NewChartPoint("Open_items", "needs_recheck <owner>\n&_[]", 3),
		NewChartPoint("Open_items", "active", 7),
		NewChartPoint("Closed", "done", 2),
	}
	for _, kind := range []string{"bar", "line", "pie"} {
		t.Run(kind, func(t *testing.T) {
			block := ChartBlock(kind, points)
			if block["tag"] != "chart" {
				t.Fatalf("tag = %v, want chart; block=%v", block["tag"], block)
			}
			spec := block["chart_spec"].(map[string]any)
			if spec["type"] != kind {
				t.Fatalf("type = %v", spec["type"])
			}
			if kind == "pie" {
				if spec["categoryField"] != "label" || spec["valueField"] != "value" {
					t.Fatalf("pie fields = %v", spec)
				}
			} else if spec["xField"] != "label" || spec["yField"] != "value" || spec["seriesField"] != "series" {
				t.Fatalf("cartesian fields = %v", spec)
			}
			data := spec["data"].([]any)[0].(map[string]any)["values"].([]any)
			first := data[0].(map[string]any)
			if first["series"] != "Open_items" || first["label"] != "needs_recheck <owner> &_[]" || first["value"] != 3.0 {
				t.Fatalf("plain-text point = %#v", first)
			}
			if legends := spec["legends"].(map[string]any); legends["visible"] != true {
				t.Fatalf("multi-series chart has no legend: %v", legends)
			}
			raw, err := json.Marshal(block)
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) > MaxChartSpecBytes || strings.Contains(string(raw), "&#") {
				t.Fatalf("chart entities/size: %d bytes, %s", len(raw), raw)
			}
		})
	}
}

func TestChartBlockSingleSeriesPieLegend(t *testing.T) {
	for _, tc := range []struct {
		kind string
		want bool
	}{{"pie", true}, {"bar", false}, {"line", false}} {
		t.Run(tc.kind, func(t *testing.T) {
			block := ChartBlock(tc.kind, []ChartPoint{NewChartPoint("Open", "Active", 1)})
			legends := block["chart_spec"].(map[string]any)["legends"].(map[string]any)
			if got := legends["visible"]; got != tc.want {
				t.Fatalf("legend visible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChartBlockBlankHeadersKeepDefaults(t *testing.T) {
	block := ChartBlock("radar", []ChartPoint{
		NewChartPoint("Open", "Active", 1),
		NewChartPoint("Closed", "Done", 1),
	}, WithChartHeaders("", " \t", ""))
	columns := block["columns"].([]any)
	for i, want := range []string{"Label", "Series", "Value"} {
		got := columns[i].(map[string]any)["display_name"]
		if got != want {
			t.Fatalf("column %d header = %q, want %q", i, got, want)
		}
	}
}

func TestChartBlockDegradesDeterministically(t *testing.T) {
	t.Run("unsupported type and nonfinite values", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			kind  string
			value float64
		}{
			{"radar", "radar", 1},
			{"nan", "bar", math.NaN()},
			{"infinite", "line", math.Inf(1)},
			{"negative pie", "pie", -1},
			{"zero pie", "pie", 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				block := ChartBlock(tc.kind, []ChartPoint{NewChartPoint("s", "x_y", tc.value)})
				if block["tag"] != "table" {
					t.Fatalf("tag = %v, want table fallback", block["tag"])
				}
				rows := block["rows"].([]any)
				if len(rows) != 1 {
					t.Fatalf("fallback rows = %d", len(rows))
				}
				if tc.name == "nan" || tc.name == "infinite" {
					if got := rows[0].(map[string]any)["value"]; got != "—" {
						t.Fatalf("nonfinite fallback = %v", got)
					}
				}
			})
		}
	})

	t.Run("too many points", func(t *testing.T) {
		points := make([]ChartPoint, MaxChartPoints+1)
		for i := range points {
			points[i] = NewChartPoint("s", "p", 1)
		}
		block := ChartBlock("bar", points)
		if block["tag"] != "table" {
			t.Fatalf("tag = %v, want table", block["tag"])
		}
		rows := block["rows"].([]any)
		if len(rows) != chartFallbackMax+1 {
			t.Fatalf("rows = %d, want %d", len(rows), chartFallbackMax+1)
		}
		last := rows[len(rows)-1].(map[string]any)
		if last["value"] != "+191" {
			t.Fatalf("omitted count = %v, want +191", last["value"])
		}
	})

	t.Run("too many series", func(t *testing.T) {
		points := make([]ChartPoint, MaxChartSeries+1)
		for i := range points {
			points[i] = NewChartPoint(string(rune('a'+i)), "p", 1)
		}
		if got := ChartBlock("line", points)["tag"]; got != "table" {
			t.Fatalf("tag = %v, want table", got)
		}
	})

	t.Run("spec over 30KB", func(t *testing.T) {
		points := make([]ChartPoint, MaxChartPoints)
		for i := range points {
			points[i] = NewChartPoint(string(rune('a'+i%MaxChartSeries)), strings.Repeat("界", chartLabelRunes), float64(i))
		}
		block := ChartBlock("bar", points)
		if block["tag"] != "table" {
			t.Fatalf("tag = %v, want compact table", block["tag"])
		}
		if got := len(block["rows"].([]any)); got != chartFallbackMax+1 {
			t.Fatalf("rows = %d", got)
		}
	})

	if got := ChartBlock("bar", nil); got != nil {
		t.Fatalf("empty chart = %v, want nil", got)
	}
}

func TestChartBlockRootNestingAndComponentCount(t *testing.T) {
	chart := ChartBlock("bar", []ChartPoint{NewChartPoint("s", "x", 1)})
	card := NewCard("Distribution", Blue, "Distribution")
	card.Body.Elements = append(card.Body.Elements, chart)
	if err := ValidateCardNesting(card.JSON()); err != nil {
		t.Fatalf("root chart rejected: %v", err)
	}
	if got := CountComponents(card.Body.Elements); got != 1 {
		t.Fatalf("chart components = %d, want 1", got)
	}
	card.PanelElements("Details", false, chart)
	if len(card.Body.Elements) != 1 {
		t.Fatalf("chart was nested into a panel: %s", card.JSON())
	}
	nested := `{"schema":"2.0","body":{"elements":[{"tag":"collapsible_panel","elements":[{"tag":"chart","chart_spec":{"type":"bar"}}]}]}}`
	if err := ValidateCardNesting(nested); err == nil {
		t.Fatal("nested chart accepted")
	}
}
