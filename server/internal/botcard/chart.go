package botcard

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const (
	// MaxChartPoints bounds the total values accepted by ChartBlock.
	MaxChartPoints = 200
	// MaxChartSeries bounds the distinct series accepted by ChartBlock.
	MaxChartSeries = 6
	// MaxChartSpecBytes bounds the marshaled VChart specification.
	MaxChartSpecBytes = 30 * 1024

	chartLabelRunes  = 80
	chartSeriesRunes = 40
	chartFallbackMax = 10
)

// ChartPoint is one value accepted by ChartBlock. Its fields are unexported so the
// botcard exported-record budget stays flat; use NewChartPoint.
type ChartPoint struct {
	series string
	label  string
	value  float64
}

// NewChartPoint constructs one chart value. Labels and series names are flattened to
// plain one-line text by ChartBlock, never Markdown/HTML-entity escaped.
func NewChartPoint(series, label string, value float64) ChartPoint {
	return ChartPoint{series: series, label: label, value: value}
}

// ChartOption configures ChartBlock's deterministic table fallback.
type ChartOption func(*chartConfig)

type chartConfig struct {
	categoryHeader string
	seriesHeader   string
	valueHeader    string
}

// WithChartHeaders localizes the fallback table headers. Blank values use the
// platform-neutral defaults "Label", "Series" and "Value".
func WithChartHeaders(category, series, value string) ChartOption {
	return func(c *chartConfig) {
		if strings.TrimSpace(category) != "" {
			c.categoryHeader = category
		}
		if strings.TrimSpace(series) != "" {
			c.seriesHeader = series
		}
		if strings.TrimSpace(value) != "" {
			c.valueHeader = value
		}
	}
}

// ChartBlock builds a restricted Feishu Card JSON 2.0 chart component. Only bar,
// line and pie VChart specs are accepted, with at most 200 total points, six series
// and a 30 KB spec. Non-finite values, empty input and pie charts with no positive
// value cannot produce a chart. Invalid or over-budget input deterministically
// degrades to a compact root-level TableBlock containing at most ten values plus an
// omitted-count row. The returned component must stay at the card body root.
func ChartBlock(chartType string, points []ChartPoint, opts ...ChartOption) map[string]any {
	cfg := chartConfig{categoryHeader: "Label", seriesHeader: "Series", valueHeader: "Value"}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cleaned, seriesCount, valuesOK := cleanChartPoints(points)
	if len(cleaned) == 0 {
		return nil
	}
	kind := strings.ToLower(strings.TrimSpace(chartType))
	if valuesOK && len(points) <= MaxChartPoints && seriesCount <= MaxChartSeries &&
		(kind == "bar" || kind == "line" || kind == "pie") {
		if spec := chartSpec(kind, cleaned, seriesCount); spec != nil {
			if raw, err := json.Marshal(spec); err == nil && len(raw) <= MaxChartSpecBytes {
				return map[string]any{"tag": "chart", "chart_spec": spec}
			}
		}
	}
	return chartTableFallback(cleaned, seriesCount, len(points)-len(cleaned), cfg)
}

// cleanChartPoints flattens every label without Markdown entity substitution and
// reports whether every numeric value and the input length are chart-safe. It keeps
// at most MaxChartPoints values so an adversarially large input cannot grow work
// without bound; the omitted values become the fallback's count row.
func cleanChartPoints(points []ChartPoint) ([]ChartPoint, int, bool) {
	out := make([]ChartPoint, 0, min(len(points), MaxChartPoints))
	series := make(map[string]struct{}, MaxChartSeries)
	ok := len(points) > 0 && len(points) <= MaxChartPoints
	for i, p := range points {
		if math.IsNaN(p.value) || math.IsInf(p.value, 0) {
			ok = false
		}
		if i >= MaxChartPoints {
			ok = false
			continue
		}
		p.series = plainTagText(p.series, chartSeriesRunes)
		if p.series == "" {
			p.series = "Value"
		}
		p.label = plainTagText(p.label, chartLabelRunes)
		if p.label == "" {
			p.label = "—"
		}
		series[p.series] = struct{}{}
		out = append(out, p)
	}
	if len(series) > MaxChartSeries {
		ok = false
	}
	return out, len(series), ok
}

func chartSpec(kind string, points []ChartPoint, seriesCount int) map[string]any {
	values := make([]any, 0, len(points))
	positive := false
	for _, p := range points {
		if kind == "pie" && p.value < 0 {
			return nil
		}
		positive = positive || p.value > 0
		values = append(values, map[string]any{
			"series": p.series,
			"label":  p.label,
			"value":  p.value,
		})
	}
	if kind == "pie" && !positive {
		return nil
	}
	spec := map[string]any{
		"type": kind,
		"data": []any{map[string]any{"id": "overview", "values": values}},
	}
	if kind == "pie" {
		spec["categoryField"] = "label"
		spec["valueField"] = "value"
	} else {
		spec["xField"] = "label"
		spec["yField"] = "value"
		spec["seriesField"] = "series"
	}
	// Pie slices use categoryField, so even one data series needs a legend to
	// name its colors. Cartesian charts need one as soon as series diverge.
	spec["legends"] = map[string]any{"visible": kind == "pie" || seriesCount > 1}
	return spec
}

func chartTableFallback(points []ChartPoint, seriesCount, omitted int, cfg chartConfig) map[string]any {
	multi := seriesCount > 1
	columns := make([]TableColumn, 0, 3)
	columns = append(columns, NewTableColumn("label", cfg.categoryHeader))
	if multi {
		columns = append(columns, NewTableColumn("series", cfg.seriesHeader))
	}
	columns = append(columns, NewTableColumn("value", cfg.valueHeader))
	rows := make([]map[string]any, 0, min(len(points), chartFallbackMax)+1)
	for i, p := range points {
		if i >= chartFallbackMax {
			omitted++
			continue
		}
		row := map[string]any{"label": p.label, "value": chartNumber(p.value)}
		if multi {
			row["series"] = p.series
		}
		rows = append(rows, row)
	}
	if omitted > 0 {
		row := map[string]any{"label": "…", "value": "+" + strconv.Itoa(omitted)}
		if multi {
			row["series"] = "…"
		}
		rows = append(rows, row)
	}
	return TableBlock(columns, rows, WithTablePageSize(clampTablePageSize(len(rows))))
}

func chartNumber(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
