package extension

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// downgrade17 draws UI version 17 charts for an older app, in place and the same way every time:
//
//   - the labels where any series has a missing point are left out of every series, so the series keep the same
//     labels; a chart with no label left becomes a text item (its title and "no data"), never an empty chart or zeros;
//   - a chart whose series draw as more than one kind, or use the right axis, becomes one chart per (axis, kind)
//     group: the left axis's groups first, then the right's, each axis's groups in the order of their first series.
//     A group's chart has the group's kind and series, the axis's unit (right_unit for the right axis), stacked only
//     with two or more series; the first chart keeps the title and the others add their first series' name; detail
//     stays on the last; a key gets #1, #2… in that order, skipping a key another item of the view already has
//     (the next free number), so the fitted view keeps every key once;
//   - reference lines and bands, right_unit, a series' kind and axis and a point's missing are cleared.
func downgrade17(v *View, l i18n.Lang) {
	for name, page := range v.Pages {
		downgrade17(&page, l)
		v.Pages[name] = page
	}
	// the keys the view's items have: a split chart's keys skip them (keys are once per view)
	used := map[string]bool{}
	for _, s := range v.Sections {
		for _, e := range s.Items {
			if e.Key != "" {
				used[e.Key] = true
			}
		}
	}
	for i := range v.Sections {
		s := &v.Sections[i]
		var items []UIElem
		for j, e := range s.Items {
			if e.Type != wire.ComponentChart || !wire.ChartUsesV17(&e) {
				if items != nil {
					items = append(items, e)
				}
				continue
			}
			if items == nil {
				items = append(make([]UIElem, 0, len(s.Items)+1), s.Items[:j]...)
			}
			items = append(items, fitChartV17(e, l, used)...)
		}
		if items != nil {
			s.Items = items
		}
	}
}

// fitChartV17 gives the items an older app draws for chart e; the keys it gives split charts are added to used.
func fitChartV17(e UIElem, l i18n.Lang, used map[string]bool) []UIElem {
	e.Series = dropMissingPoints(e.Series)
	if len(e.Series) == 0 || len(e.Series[0].Points) == 0 {
		text := i18n.T(l, "extension-ui-fallback.chart_no_data")
		if title := strings.TrimSpace(e.Title); title != "" {
			text = clip(title+" · "+text, StringMost)
		}
		return []UIElem{{Type: wire.ComponentText, Key: e.Key, Visible: e.Visible, Text: text}}
	}
	groups := chartGroupsV17(&e)
	out := make([]UIElem, 0, len(groups))
	next := 1
	for n, g := range groups {
		c := e
		c.ReferenceLines, c.ReferenceBands, c.RightUnit = nil, nil, ""
		c.Kind = g.kind
		c.Series = make([]ChartSeries, len(g.series))
		for k, s := range g.series {
			s.Kind, s.Axis = "", ""
			c.Series[k] = s
		}
		if g.axis == wire.ChartAxisRight {
			c.Unit = e.RightUnit
		}
		c.Stacked = e.Stacked && len(c.Series) >= 2
		if len(groups) > 1 {
			if n > 0 {
				c.Title = splitChartTitle(e.Title, c.Series[0].Name)
			}
			if n < len(groups)-1 {
				c.Detail = ""
			}
			if e.Key != "" {
				c.Key, next = freeSplitChartKey(e.Key, next, used)
			}
		}
		out = append(out, c)
	}
	return out
}

// freeSplitChartKey gives the first of key#n, key#n+1… no item of the view has (key cut so that it stays within 128
// bytes), marks it used, and says the number to try next.
func freeSplitChartKey(key string, n int, used map[string]bool) (string, int) {
	for ; ; n++ {
		suffix := "#" + strconv.Itoa(n)
		k := clipBytes(key, 128-len(suffix)) + suffix
		if !used[k] {
			used[k] = true
			return k, n + 1
		}
	}
}

// chartSplitsV17 says whether an older app gets chart e as more than one chart: its series draw as more than one
// kind, or some are on the right axis and some on the left.
func chartSplitsV17(e *UIElem) bool {
	return e.Type == wire.ComponentChart && wire.ChartUsesV17(e) && len(chartGroupsV17(e)) > 1
}

type chartGroupV17 struct {
	axis   wire.ChartAxis
	kind   string
	series []ChartSeries
}

// chartGroupsV17 groups a chart's series by (axis, kind): left before right, then by first appearance.
func chartGroupsV17(e *UIElem) []chartGroupV17 {
	var groups []chartGroupV17
	for _, axis := range wire.ChartAxises {
		for _, s := range e.Series {
			sAxis := s.Axis
			if sAxis == "" {
				sAxis = wire.ChartAxisLeft
			}
			if sAxis != axis {
				continue
			}
			kind := wire.ChartSeriesKindOf(e, &s)
			found := false
			for g := range groups {
				if groups[g].axis == axis && groups[g].kind == kind {
					groups[g].series = append(groups[g].series, s)
					found = true
					break
				}
			}
			if !found {
				groups = append(groups, chartGroupV17{axis: axis, kind: kind, series: []ChartSeries{s}})
			}
		}
	}
	return groups
}

// dropMissingPoints leaves out of every series the labels where any series has a missing point, and clears missing.
func dropMissingPoints(series []ChartSeries) []ChartSeries {
	if len(series) == 0 {
		return series
	}
	n := len(series[0].Points)
	keep := make([]bool, n)
	for i := range keep {
		keep[i] = true
	}
	for _, s := range series {
		for i, pt := range s.Points {
			if pt.Missing && i < n {
				keep[i] = false
			}
		}
	}
	out := make([]ChartSeries, len(series))
	for k, s := range series {
		points := make([]ChartPoint, 0, n)
		for i, pt := range s.Points {
			if i < n && keep[i] {
				pt.Missing = false
				points = append(points, pt)
			}
		}
		s.Points = points
		out[k] = s
	}
	return out
}

func splitChartTitle(title, name string) string {
	title, name = strings.TrimSpace(title), strings.TrimSpace(name)
	switch {
	case title == "":
		return name
	case name == "":
		return title
	}
	return clip(title+" · "+name, StringMost)
}

// clipBytes cuts s to at most n bytes without splitting a character.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
