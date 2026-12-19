package botcard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Feishu native compilation of assistant persona-view cards.
//
// The shared wire.View schema is the one declarative UI vocabulary every client renders. Feishu
// cards cannot run the web renderers (no SVG/JS/slider, no expression evaluation), so this
// compiler maps only the components Feishu Card JSON 2.0 draws natively — KPI metric rows,
// VChart charts and tables — onto the existing safe builders, and only when the mapping is
// faithful. Anything dynamic, bound to a $expr, or otherwise not expressible is skipped: the
// view's required plain-text fallback still carries the meaning in the prose answer.
//
// The output is companion answer parts sent after the prose; it never replaces the answer, and
// the caller keeps the fallback for clients and for card-send refusal.

const (
	// viewFeishuMaxStats caps one KPI row: phone widths and Feishu column limits.
	viewFeishuMaxStats = 6
	// viewFeishuMaxTableCols bounds columns a native table may carry; wider tables keep their
	// prose fallback rather than render an unusable card.
	viewFeishuMaxTableCols = 8
	// viewFeishuMaxTableCells bounds (rows+1)*columns counted by Feishu against the 200-component
	// card cap (the table's cells count as components).
	viewFeishuMaxTableCells = 120
	// viewFeishuMaxComponents is the per-companion-card component budget, leaving margin under
	// the platform's hard 200 cap for header/notes the answer pipeline adds.
	viewFeishuMaxComponents = 170
	// viewFeishuMaxBytes bounds the marshaled elements below Feishu's ~30 KB card limit.
	viewFeishuMaxBytes = 24000
	// viewFeishuMaxElementBytes rejects a single element (e.g. a huge chart spec) that alone
	// would blow the card budget.
	viewFeishuMaxElementBytes = 20000
	// viewFeishuMaxText clips model text fed to markdown elements.
	viewFeishuMaxText = 600
	// PersonaViewPartsMax is the per-reply cap for native persona-view companion cards, matching
	// the shared view contract's three-cards-per-reply display cap (also enforced by
	// AssistantViewBlock.Parse's source index).
	PersonaViewPartsMax = 3
)

// PersonaViewParts compiles the ```persona-view fences in md into answer parts carrying native
// Feishu elements. The parts slot straight into RenderAnswer's part stream: the Lark sender builds
// them with the same card/fallback path as prose parts, and the last part carries the answer foot.
// Fences that are incomplete, beyond the shared three-block cap, invalid, or have no faithfully
// native component are skipped (PersonaCards already wrote their fallback into the prose). scope
// signs the reply buttons for one exact owner-DM conversation; nil emits no pvact buttons. A non-nil
// uploader renders diagrams as PNG images through this request's ctx; render/upload errors fail open.
func PersonaViewParts(ctx context.Context, md string, lang i18n.Lang, scope *PVactScope, up DiagramImageUploader) []AnswerPart {
	return personaViewParts(ctx, md, lang, scope, up, PersonaViewPartsMax)
}

// personaViewParts stops at max parts so a caller with fewer free card slots never
// rasterizes and uploads a diagram it is about to discard.
func personaViewParts(ctx context.Context, md string, lang i18n.Lang, scope *PVactScope, up DiagramImageUploader, max int) []AnswerPart {
	blocks := wire.AssistantViewBlocks(md)
	parts := make([]AnswerPart, 0, min(max, len(blocks)))
	for _, blk := range blocks {
		if len(parts) >= max {
			break
		}
		if blk.Language != "persona-view" {
			continue // legacy persona-card keeps its sparkline/table text rendering
		}
		v, err := blk.Parse() // enforces Complete + source Index < 3
		if err != nil {
			continue
		}
		els := viewFeishuElementsLangWithDiagramUploader(ctx, v, lang, up, scope)
		if len(els) == 0 {
			continue
		}
		fallback := strings.TrimSpace(v.Fallback)
		if fallback == "" {
			fallback = strings.TrimSpace(wire.AssistantViewFallback(blk.Raw))
		}
		var header *cardHeader
		if title := clipRunes(oneLine(v.Title), answerMaxTitle); title != "" {
			header = &cardHeader{Title: text(title), Template: Blue}
		}
		// The fallback is Markdown sent when the card is refused, so escape it exactly like the
		// prose renderer's Text rather than letting model markup be interpreted there.
		parts = append(parts, AnswerPart{header: header, els: els, Text: CardMarkdown(fallback)})
	}
	return parts
}

// AppendCompanionParts appends native persona-view parts to a rendered answer while keeping the
// total number of parts within maxTotal: the prose keeps its full budget and companions fill only
// the slots the prose did not use, so a long prose answer is never clipped to make room.
func AppendCompanionParts(ctx context.Context, a Answer, md string, maxTotal int, lang i18n.Lang, scope *PVactScope, up DiagramImageUploader) Answer {
	if maxTotal <= 0 {
		return a
	}
	room := maxTotal - len(a.Parts)
	if room <= 0 {
		return a // prose already filled every slot: no render, no upload
	}
	a.Parts = append(a.Parts, personaViewParts(ctx, md, lang, scope, up, min(room, PersonaViewPartsMax))...)
	return a
}

// AnswerFallbackText enriches the markdown fallback of the last answer piece with the cut-short
// note and foot, so a card refused by Feishu still carries the ending metadata. Non-last pieces
// are returned unchanged. foot is escaped for Markdown; clippedNote is a fixed localized string.
func AnswerFallbackText(text string, last, clipped bool, clippedNote, foot string) string {
	if !last {
		return text
	}
	var tail []string
	if clipped && strings.TrimSpace(clippedNote) != "" {
		tail = append(tail, clippedNote)
	}
	if strings.TrimSpace(foot) != "" {
		tail = append(tail, CardMarkdown(foot))
	}
	if len(tail) == 0 {
		return text
	}
	return strings.TrimSpace(text) + "\n\n" + strings.Join(tail, "\n\n")
}

// ViewFeishuCard compiles v into a native Feishu card. It returns nil when the view has no
// component Feishu can draw natively (the caller then keeps the text-only fallback).
func ViewFeishuCard(v *wire.View) *Card {
	if v == nil {
		return nil
	}
	els := ViewFeishuElements(v, nil)
	if len(els) == 0 {
		return nil
	}
	title := clipRunes(oneLine(v.Title), answerMaxTitle)
	c := NewCard(title, Blue, clipRunes(oneLine(v.Fallback), 120))
	c.Body.Elements = append(c.Body.Elements, els...)
	return c
}

// ViewFeishuElements returns the native Feishu elements for v's sections in document order,
// bounded by component, table-count and byte budgets (Chinese-default for direct callers/tests).
func ViewFeishuElements(v *wire.View, scope *PVactScope) []any {
	return ViewFeishuElementsLang(v, i18n.ZhHans, scope)
}

// ViewFeishuElementsLang is ViewFeishuElements with the chat language used for synthesized labels.
func ViewFeishuElementsLang(v *wire.View, lang i18n.Lang, scope *PVactScope) []any {
	return viewFeishuElementsLang(v, lang, nil, scope)
}

// ViewFeishuElementsLangWithDiagramUploader compiles like ViewFeishuElementsLang
// but rasterizes each static diagram and uploads the PNG through up, emitting a
// Feishu img element. botport.Bot (and feishubot.Client) satisfy
// DiagramImageUploader. A render/upload failure omits just that diagram
// fail-open. A nil uploader falls back to the hook/default behavior; the answer
// path uses the scoped variant below, which never consults the global hook.
func ViewFeishuElementsLangWithDiagramUploader(ctx context.Context, v *wire.View, lang i18n.Lang, up DiagramImageUploader) []any {
	if up == nil {
		return ViewFeishuElementsLang(v, lang, nil)
	}
	return viewFeishuElementsLangWithDiagramUploader(ctx, v, lang, up, nil)
}

// viewFeishuElementsLangWithDiagramUploader keeps the owner-DM action scope while
// adding the request-scoped diagram resolver to the shared compiler loop. A nil
// uploader (/read, group, topic, push, digest) resolves every diagram to nothing
// rather than to the package-global hook, so those answers cannot touch global
// state even if another caller registers one.
func viewFeishuElementsLangWithDiagramUploader(ctx context.Context, v *wire.View, lang i18n.Lang, up DiagramImageUploader, scope *PVactScope) []any {
	return viewFeishuElementsLang(v, lang, func(e *wire.Component) []any {
		if up == nil {
			return nil
		}
		el, err := DiagramImageElement(ctx, e, up)
		if err != nil || el == nil {
			return nil
		}
		return []any{el}
	}, scope)
}

// viewFeishuElementsLang is the shared compiler loop. resolveDiagram, when
// non-nil, handles diagram components (render+upload); otherwise the package-level
// DiagramImageHook is consulted. scope controls owner-DM pvact action buttons.
func viewFeishuElementsLang(v *wire.View, lang i18n.Lang, resolveDiagram func(*wire.Component) []any, scope *PVactScope) []any {
	if v == nil {
		return nil
	}
	b := &feishuBudget{}
	var out []any
	for _, sec := range v.Sections {
		if b.full() {
			break // nothing more can be accepted: do not render/upload the rest
		}
		if !staticVisible(sec.Visible) {
			continue // hidden or expression-bound: not statically renderable
		}
		var titleEl any
		if title := strings.TrimSpace(sec.Title); title != "" {
			titleEl = map[string]any{"tag": "markdown", "content": "**" + CardMarkdown(clipRunes(title, answerMaxTitle)) + "**"}
		}
		// Fit the title first against a probe copy so a title is never left orphaned when
		// the budget rejects every child. Children are then compiled and fitted in one
		// pass: a full probe stops the loop, so items that could never be accepted are
		// not rendered or uploaded either.
		probe := *b
		titleOK := titleEl != nil && probe.fit(titleEl)
		if titleOK {
			probe.add(titleEl)
		}
		var accepted []any
		for i := range sec.Items {
			if probe.full() {
				break
			}
			if !componentStatic(&sec.Items[i]) {
				continue
			}
			for _, el := range viewItemElementsLangWith(&sec.Items[i], lang, resolveDiagram) {
				if probe.fit(el) {
					probe.add(el)
					accepted = append(accepted, el)
				}
			}
		}
		if len(accepted) == 0 {
			continue
		}
		if titleOK {
			b.add(titleEl)
			out = append(out, titleEl)
		}
		for _, el := range accepted {
			b.add(el)
			out = append(out, el)
		}
	}
	// Reply actions become native Card 2.0 callback buttons (viewactions.go). They are added last and only when the
	// remaining component/byte budget fits; a view with no reply actions or no signing scope adds nothing. The row is
	// trimmed to the bytes still available so it is not dropped whole after a large chart/table.
	if scope != nil {
		if room := viewFeishuMaxBytes - b.bytes; room > 0 {
			rowMax := min(viewFeishuMaxElementBytes, room)
			if row := ViewActionButtonRow(v, scope, rowMax); row != nil && b.fit(row) {
				b.add(row)
				out = append(out, row)
			}
		}
	}
	return out
}

// feishuBudget tracks the platform/component/byte limits for one companion card.
type feishuBudget struct {
	comps  int
	bytes  int
	tables int
}

func (b *feishuBudget) fit(el any) bool {
	if el == nil {
		return false
	}
	if elementBytes(el) > viewFeishuMaxElementBytes {
		return false
	}
	if b.tables+tableCountOf(el) > MaxCardTables {
		return false // Feishu rejects a card past MaxCardTables tables (native or Markdown pipe)
	}
	c := CountComponents([]any{el})
	n := elementBytes(el)
	return b.comps+c <= viewFeishuMaxComponents && b.bytes+n <= viewFeishuMaxBytes
}

// full reports that the committed budget leaves no room for another element, so
// the compiler can stop instead of rendering and uploading diagrams it would drop.
// The table cap is deliberately not part of this: non-table elements still fit
// when every table slot is used, so counting tables here would drop valid prose,
// KPI, chart and image sections.
func (b *feishuBudget) full() bool {
	return b.comps >= viewFeishuMaxComponents || b.bytes >= viewFeishuMaxBytes
}

func (b *feishuBudget) add(el any) {
	if b == nil || el == nil {
		return
	}
	b.comps += CountComponents([]any{el})
	b.bytes += elementBytes(el)
	b.tables += tableCountOf(el)
}

// tableCountOf counts the Feishu-rendered tables an element contributes: one for a native table
// block, or the number of GFM pipe tables inside a markdown element (Feishu renders those as
// tables and counts them against the same per-card limit).
func tableCountOf(el any) int {
	m, ok := el.(map[string]any)
	if !ok {
		return 0
	}
	switch m["tag"] {
	case "table":
		return 1
	case "markdown":
		if content, ok := m["content"].(string); ok {
			return CountMarkdownTables(content)
		}
	}
	return 0
}

// staticVisible reports whether a Visible binding can be honored without evaluating $expr. A nil
// binding is visible; a literal false is hidden; a literal true is shown; anything else
// (expression, non-bool) is not statically evaluable and the caller must skip.
func staticVisible(raw *json.RawMessage) bool {
	if raw == nil {
		return true
	}
	var b bool
	if err := json.Unmarshal(*raw, &b); err != nil {
		return false
	}
	return b
}

// componentStatic reports whether a component carries no expression binding that Feishu cannot
// evaluate. Literal components pass; bound fields/actions do not. Diagram nodes carry their own
// Bindable* fields (coordinates, colors, text, ...) that are not covered by the component-level
// Bind/Bindings maps, so they are walked recursively: an $expr inside a diagram would otherwise
// rasterize to zero coordinates or empty text instead of being skipped faithfully.
func componentStatic(e *wire.Component) bool {
	if e == nil {
		return false
	}
	if !staticVisible(e.Visible) {
		return false
	}
	if strings.TrimSpace(e.Bind) != "" || len(e.Bindings) > 0 {
		return false
	}
	if e.Type == wire.ComponentDiagram && !diagramNodesStatic(e.DiagramNodes) {
		return false
	}
	return true
}

// diagramNodesStatic reports whether every bindable field in the diagram tree
// is a static literal. An object in a Bindable* slot is an {"$expr": ...}
// binding (the wire schema allows only a scalar literal or that object).
func diagramNodesStatic(nodes []wire.DiagramNode) bool {
	for i := range nodes {
		n := &nodes[i]
		if bindableExpr(n.X) || bindableExpr(n.Y) || bindableExpr(n.X2) || bindableExpr(n.Y2) ||
			bindableExpr(n.W) || bindableExpr(n.H) || bindableExpr(n.R) || bindableExpr(n.Rx) ||
			bindableExpr(n.StrokeWidth) || bindableExpr(n.Opacity) ||
			bindableExpr(n.Text) || bindableExpr(n.FillColor) || bindableExpr(n.StrokeColor) ||
			bindableExpr(n.FillTone) || bindableExpr(n.StrokeTone) {
			return false
		}
		if !diagramNodesStatic(n.Children) {
			return false
		}
	}
	return true
}

// bindableExpr reports whether a Bindable* raw value is an expression object.
// The wire Bindable* types are aliases of json.RawMessage, so one pointer
// signature covers number/string/color/tone slots.
func bindableExpr(raw *json.RawMessage) bool {
	if raw == nil {
		return false
	}
	t := bytes.TrimSpace(*raw)
	return len(t) > 0 && t[0] == '{'
}

func viewItemElements(e *wire.Component) []any {
	return viewItemElementsLang(e, i18n.ZhHans)
}

func viewItemElementsLang(e *wire.Component, lang i18n.Lang) []any {
	return viewItemElementsLangWith(e, lang, nil)
}

func viewItemElementsLangWith(e *wire.Component, lang i18n.Lang, resolveDiagram func(*wire.Component) []any) []any {
	if e == nil {
		return nil
	}
	switch e.Type {
	case wire.ComponentText, wire.ComponentMarkdown:
		text := strings.TrimSpace(e.Text)
		if text == "" {
			return nil
		}
		return []any{map[string]any{"tag": "markdown", "content": CardMarkdown(clipRunes(text, viewFeishuMaxText))}}
	case wire.ComponentMetric:
		stat := wire.Stat{Label: e.Label, Value: e.Value, Detail: e.Detail, Tone: e.Tone}
		if len(e.Bindings) > 0 {
			return nil
		}
		if strings.TrimSpace(stat.Value) == "" && strings.TrimSpace(stat.Label) == "" {
			return nil
		}
		return []any{statGridBlock([]wire.Stat{stat})}
	case wire.ComponentStatGrid:
		if len(e.Stats) == 0 {
			return nil
		}
		for _, s := range e.Stats {
			if len(s.Bindings) > 0 {
				return nil // a bound stat cannot be evaluated here
			}
		}
		return []any{statGridBlock(e.Stats)}
	case wire.ComponentChart:
		return viewChartElements(e, lang)
	case wire.ComponentTable:
		return viewTableElements(e)
	case wire.ComponentDiagram:
		// Feishu cards cannot draw SVG primitives. A per-call upload resolver
		// (ViewFeishuElementsLangWithDiagramUploader) wins; otherwise the
		// optional DiagramImageHook seam is consulted. With neither, the
		// diagram is omitted, preserving prior output.
		if resolveDiagram != nil {
			return resolveDiagram(e)
		}
		return viewDiagramImageElements(e)
	default:
		return nil
	}
}

// statGridBlock builds a weighted column_set of KPI cells: bold value, muted label, optional
// detail. Colors are limited to Feishu's documented font palette.
func statGridBlock(stats []wire.Stat) map[string]any {
	if len(stats) == 0 {
		return nil
	}
	if len(stats) > viewFeishuMaxStats {
		stats = stats[:viewFeishuMaxStats]
	}
	cols := make([]any, 0, len(stats))
	for _, s := range stats {
		value := EscapeMarkdownSafe(clipRunes(oneLine(s.Value), answerMaxCell))
		if value == "" {
			value = "—"
		}
		label := EscapeMarkdownSafe(clipRunes(oneLine(s.Label), answerMaxLabel))
		if label == "" {
			label = " "
		}
		valueMD := "**" + value + "**"
		if color, ok := statToneColor(s.Tone); ok {
			valueMD = "<font color='" + color + "'>" + valueMD + "</font>"
		}
		elements := []any{
			map[string]any{"tag": "markdown", "content": valueMD},
			map[string]any{"tag": "markdown", "content": "<font color='grey'>" + label + "</font>", "text_size": "notation"},
		}
		if detail := strings.TrimSpace(s.Detail); detail != "" {
			d := EscapeMarkdownSafe(clipRunes(oneLine(detail), answerMaxCell))
			elements = append(elements, map[string]any{
				"tag": "markdown", "content": "<font color='grey'>" + d + "</font>", "text_size": "notation",
			})
		}
		cols = append(cols, map[string]any{
			"tag":            "column",
			"width":          "weighted",
			"weight":         1,
			"vertical_align": "top",
			"elements":       elements,
		})
	}
	return map[string]any{
		"tag":                "column_set",
		"flex_mode":          "none",
		"horizontal_spacing": "8px",
		"columns":            cols,
	}
}

func statToneColor(tone string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "positive", "success", "good", "up", "green":
		return "green", true
	case "danger", "negative", "bad", "down", "red":
		return "red", true
	case "caution", "warning", "warn", "orange":
		return "orange", true
	default:
		return "", false
	}
}

// chartKindForFeishu maps a wire chart family to one ChartBlock can render faithfully. The second
// return is false when the family (or series composition) changes the chart's meaning and the
// compiler must skip it rather than silently redraw it.
func chartKindForFeishu(e *wire.Component) (string, bool) {
	kind := strings.ToLower(strings.TrimSpace(e.Kind))
	if kind == "" {
		kind = wire.ChartKindLine
	}
	switch kind {
	case wire.ChartKindDonut:
		kind = wire.ChartKindPie
	case wire.ChartKindArea:
		kind = wire.ChartKindLine
	case wire.ChartKindBar, wire.ChartKindLine, wire.ChartKindPie:
	default:
		return "", false // candlestick and future families have no safe mapping
	}
	// Reference lines/bands carry thresholds/ranges ChartBlock does not draw; dropping them
	// changes the answer, so fall back to text.
	if len(e.ReferenceLines) > 0 || len(e.ReferenceBands) > 0 {
		return "", false
	}
	// Stacking and donut center labels change the chart's reading; ChartBlock's VChart spec does
	// not express them yet, so skip rather than silently render an unstacked/centerless chart.
	if e.Stacked || strings.TrimSpace(e.Center) != "" {
		return "", false
	}
	for _, s := range e.Series {
		if string(s.Axis) != "" {
			return "", false // dual-axis semantics cannot be represented
		}
		if sk := strings.ToLower(strings.TrimSpace(string(s.Kind))); sk != "" {
			switch sk {
			case wire.ChartKindArea:
				sk = wire.ChartKindLine
			case wire.ChartKindDonut:
				sk = wire.ChartKindPie
			}
			if sk != kind {
				return "", false // mixed bar/line/... composition
			}
		}
		for _, p := range s.Points {
			if p.Missing {
				return "", false // a gap must not be connected into a continuous trend
			}
			if strings.TrimSpace(p.Display) != "" {
				return "", false // per-point formatting ChartBlock cannot reproduce
			}
		}
	}
	return kind, true
}

// viewChartElements maps a wire chart onto ChartBlock (native VChart with deterministic table
// fallback). Charts that cannot be represented faithfully are omitted; the fallback text survives.
func viewChartElements(e *wire.Component, lang i18n.Lang) []any {
	kind, ok := chartKindForFeishu(e)
	if !ok {
		return nil
	}
	var series []wire.ChartSeries = e.Series
	if kind == wire.ChartKindPie && len(series) > 1 {
		series = series[:1] // a pie reads one category/value series
	}
	var points []ChartPoint
	for si, s := range series {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = i18n.T(lang, "feishubot-personacard.series_n", i18n.Args{"n": si + 1})
		}
		for _, p := range s.Points {
			points = append(points, NewChartPoint(name, p.Label, p.Value))
		}
	}
	if len(points) == 0 {
		return nil
	}
	chart := ChartBlock(kind, points, WithChartHeaders(
		i18n.T(lang, "feishubot-personacard.chart_label"),
		i18n.T(lang, "feishubot-personacard.chart_series"),
		i18n.T(lang, "feishubot-personacard.chart_value"),
	))
	if chart == nil {
		return nil
	}
	if b := elementBytes(chart); b > viewFeishuMaxElementBytes {
		return nil
	}
	var out []any
	if title := strings.TrimSpace(e.Title); title != "" {
		out = append(out, map[string]any{"tag": "markdown", "content": "**" + CardMarkdown(clipRunes(title, answerMaxTitle)) + "**"})
	}
	out = append(out, chart)
	var captionParts []string
	if u := strings.TrimSpace(e.Unit); u != "" {
		captionParts = append(captionParts, i18n.T(lang, "feishubot-personacard.unit_label", i18n.Args{"unit": u}))
	}
	if d := strings.TrimSpace(e.Detail); d != "" {
		captionParts = append(captionParts, d)
	}
	if len(captionParts) > 0 {
		caption := strings.Join(captionParts, " · ")
		out = append(out, map[string]any{
			"tag": "markdown", "content": "<font color='grey'>" + CardMarkdown(clipRunes(caption, viewFeishuMaxText)) + "</font>", "text_size": "notation",
		})
	}
	return out
}

// viewTableElements adapts a wire table (title/alignment columns + string rows) to TableBlock,
// enforcing the component-cell budget. Over-wide or over-tall tables are reduced deterministically
// with an omitted marker; a table that still cannot fit is dropped (prose fallback remains).
func viewTableElements(e *wire.Component) []any {
	if len(e.Columns) == 0 || len(e.Rows) == 0 {
		return nil
	}
	ncol := len(e.Columns)
	if ncol > viewFeishuMaxTableCols {
		return nil
	}
	cols := make([]TableColumn, 0, ncol)
	for i, c := range e.Columns {
		name := fmt.Sprintf("c%d", i)
		// An empty display name is left to TableBlock's blank-header default; inventing a
		// localized "column N" here would add a hardcoded string the i18n baseline rejects.
		display := clipRunes(strings.TrimSpace(c.Title), answerMaxTitle)
		opts := []TableColumnOption{}
		switch strings.ToLower(strings.TrimSpace(c.Align)) {
		case "center":
			opts = append(opts, func(tc *TableColumn) { tc.align = "center" })
		case "right", "end":
			opts = append(opts, func(tc *TableColumn) { tc.align = "right" })
		case "left", "start":
			// TableBlock draws left by default; nothing to set.
		}
		cols = append(cols, NewTableColumnWith(name, clipRunes(display, answerMaxTitle), opts...))
	}
	rows := e.Rows
	// (len(outRows)+1)*ncol is the component count TableBlock reports for a table.
	maxDataRows := max(1, viewFeishuMaxTableCells/ncol-2)
	omitted := 0
	if len(rows) > maxDataRows {
		omitted = len(rows) - maxDataRows
		rows = rows[:maxDataRows]
	}
	outRows := make([]map[string]any, 0, len(rows)+1)
	for _, r := range rows {
		row := map[string]any{}
		for i := range cols {
			v := ""
			if i < len(r) {
				v = r[i]
			}
			row[fmt.Sprintf("c%d", i)] = clipRunes(v, answerMaxCell)
		}
		outRows = append(outRows, row)
	}
	if omitted > 0 {
		row := map[string]any{}
		for i := range cols {
			row[fmt.Sprintf("c%d", i)] = ""
		}
		row["c0"] = "… +" + fmt.Sprintf("%d", omitted)
		outRows = append(outRows, row)
	}
	block := TableBlock(cols, outRows, WithTablePageSize(10))
	if block == nil {
		return nil
	}
	if CountComponents([]any{block}) > viewFeishuMaxComponents || elementBytes(block) > viewFeishuMaxElementBytes {
		return nil
	}
	var out []any
	if title := strings.TrimSpace(e.Title); title != "" {
		out = append(out, map[string]any{"tag": "markdown", "content": "**" + CardMarkdown(clipRunes(title, answerMaxTitle)) + "**"})
	}
	out = append(out, block)
	if caption := strings.TrimSpace(e.Caption); caption != "" {
		out = append(out, map[string]any{
			"tag": "markdown", "content": "<font color='grey'>" + CardMarkdown(clipRunes(caption, viewFeishuMaxText)) + "</font>", "text_size": "notation",
		})
	}
	return out
}

// elementBytes measures an element the way Card.JSON sends it (no HTML escaping).
func elementBytes(el any) int {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(el)
	return b.Len() - 1 // Encode's trailing newline
}
