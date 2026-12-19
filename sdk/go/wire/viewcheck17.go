package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"
)

// UI version 17 charts: reference lines and bands, a series' own kind and axis, the right axis's unit, and missing
// points. Every field is optional; an older app gets the chart fitted by the hub.

// ChartAxisRightUsed says whether any series of a chart is on the right axis.
func ChartAxisRightUsed(e *Component) bool {
	return slices.ContainsFunc(e.Series, func(s ChartSeries) bool { return s.Axis == ChartAxisRight })
}

// ChartSeriesKindOf is the kind a series draws as: its own kind, else the chart's.
func ChartSeriesKindOf(e *Component, s *ChartSeries) string {
	if s.Kind != "" {
		return string(s.Kind)
	}
	return e.Kind
}

// ChartUsesV17 says whether a chart carries any UI version 17 field.
func ChartUsesV17(e *Component) bool {
	if len(e.ReferenceLines) > 0 || len(e.ReferenceBands) > 0 || e.RightUnit != "" {
		return true
	}
	for _, s := range e.Series {
		if s.Kind != "" || s.Axis != "" {
			return true
		}
		for _, pt := range s.Points {
			if pt.Missing {
				return true
			}
		}
	}
	return false
}

// checkChartV17 holds a chart's UI version 17 fields to their kinds: per-series kinds and axes, reference lines and
// bands are a bar, line or area chart's; a candlestick, a donut or a pie has no missing point; every series has at
// least one point with a reading; right_unit needs a series on the right axis.
func checkChartV17(e *Component) error {
	cartesian := e.Kind == ChartKindBar || e.Kind == ChartKindLine || e.Kind == ChartKindArea
	for k, s := range e.Series {
		if s.Kind != "" && !s.Kind.Valid() {
			return fmt.Errorf("series %d: kind is bar, line or area", k)
		}
		if s.Axis != "" && !s.Axis.Valid() {
			return fmt.Errorf("series %d: axis is left or right", k)
		}
		if !cartesian && (s.Kind != "" || s.Axis != "") {
			return fmt.Errorf("series %d: kind and axis are a bar, line or area chart's", k)
		}
		read := false
		for n, pt := range s.Points {
			if !pt.Missing {
				read = true
				continue
			}
			if !cartesian {
				return fmt.Errorf("series %d point %d: missing is a bar, line or area chart's", k, n)
			}
		}
		if !read {
			return fmt.Errorf("series %d: at least one point is not missing", k)
		}
	}
	if !cartesian && (len(e.ReferenceLines) > 0 || len(e.ReferenceBands) > 0 || e.RightUnit != "") {
		return errors.New("reference_lines, reference_bands and right_unit are a bar, line or area chart's")
	}
	if e.RightUnit != "" && !ChartAxisRightUsed(e) {
		return errors.New("right_unit: put a series on the right axis, or leave it out")
	}
	if utf8.RuneCountInString(e.RightUnit) > StringMost {
		return fmt.Errorf("right_unit: at most %d characters", StringMost)
	}
	for n, l := range e.ReferenceLines {
		if math.IsNaN(l.Value) || math.IsInf(l.Value, 0) {
			return fmt.Errorf("reference line %d: a number", n)
		}
		if err := checkChartRefV17(l.Label, l.Tone, l.Axis); err != nil {
			return fmt.Errorf("reference line %d: %w", n, err)
		}
	}
	for n, b := range e.ReferenceBands {
		if math.IsNaN(b.From) || math.IsInf(b.From, 0) || math.IsNaN(b.To) || math.IsInf(b.To, 0) || b.From >= b.To {
			return fmt.Errorf("reference band %d: from and to are numbers, from below to", n)
		}
		if err := checkChartRefV17(b.Label, b.Tone, b.Axis); err != nil {
			return fmt.Errorf("reference band %d: %w", n, err)
		}
	}
	return nil
}

func checkChartRefV17(label, tone string, axis ChartAxis) error {
	if utf8.RuneCountInString(label) > 40 {
		return errors.New("a label of at most 40 characters")
	}
	if !slices.Contains(tones, tone) {
		return errors.New("tone is neutral, positive, caution or danger")
	}
	if axis != "" && !axis.Valid() {
		return errors.New("axis is left or right")
	}
	return nil
}

// NormalizeChartPointsJSON gives every chart point that says "missing": true without a value the value 0, so that a
// producer may leave a missing point's value out and the view still holds to the schema (value is required). raw is
// returned as it is, the same bytes, when it has no such point; it is rewritten only when a point was filled in.
func NormalizeChartPointsJSON(raw []byte) []byte {
	if !bytes.Contains(raw, []byte(`"missing"`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return raw
	}
	if dec.More() {
		return raw
	}
	if !fillMissingValues(root, false) {
		return raw
	}
	out, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return out
}

// fillMissingValues walks a decoded JSON value; inPoints says the value is a chart series' points array.
func fillMissingValues(v any, inPoints bool) bool {
	changed := false
	switch t := v.(type) {
	case map[string]any:
		if inPoints {
			if m, ok := t["missing"].(bool); ok && m {
				if _, has := t["value"]; !has {
					t["value"] = json.Number("0")
					changed = true
				}
			}
		}
		for k, child := range t {
			if fillMissingValues(child, k == "points") {
				changed = true
			}
		}
	case []any:
		for _, child := range t {
			if fillMissingValues(child, inPoints) {
				changed = true
			}
		}
	}
	return changed
}
