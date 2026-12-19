package botcard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const (
	// MaxUploadImageBytes caps images uploaded to Feishu for visual acceptance evidence cards (5 MiB).
	MaxUploadImageBytes = 5 << 20
	// MaxFeishuCardComponents is Feishu Card JSON 2.0's hard per-card component cap.
	MaxFeishuCardComponents = 200
)

// DetectImageMIME inspects magic bytes (never trusting file extensions or headers) and accepts only
// PNG, JPEG, WebP, GIF and BMP images suitable for image evidence. BMP is accepted for local
// evidence admission and the private image endpoint; Feishu upload keeps its own format support
// and degrades fail-open when it rejects the bytes.
func DetectImageMIME(data []byte) (mimeType, ext string, ok bool) {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png", ".png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg", ".jpg", true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif", ".gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", ".webp", true
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return "image/bmp", ".bmp", true
	default:
		return "", "", false
	}
}

// ValidImageKey reports whether key matches Feishu's opaque message/card image_key token shape
// (e.g. img_v2_..., img_v3_...) with no whitespace, control characters, or injection characters.
func ValidImageKey(key string) bool {
	if len(key) < 8 || len(key) > 132 || !strings.HasPrefix(key, "img_") {
		return false
	}
	for i := 4; i < len(key); i++ {
		c := key[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// NormalizeVisualURL validates raw as a strict whitespace-free, control-char-free http(s) URL
// with a non-empty hostname within maxOpenURLLen, encoding parentheses so it is safe in both
// Feishu Card JSON 2.0 open_url fields and Markdown [label](url) links.
func NormalizeVisualURL(raw string) (string, bool) {
	norm, ok := normalizeOpenURL(raw)
	if !ok {
		return "", false
	}
	norm = linkAddress(norm)
	if len(norm) > maxOpenURLLen || !MarkdownLinkOK(norm) {
		return "", false
	}
	return norm, true
}

var safeMDEscaper = strings.NewReplacer(
	"\\", "&#92;",
	"*", "&#42;",
	"_", "&#95;",
	"`", "&#96;",
	"[", "&#91;",
	"]", "&#93;",
	"(", "&#40;",
	")", "&#41;",
	"~", "&#126;",
	"<", "&#60;",
	">", "&#62;",
	"#", "&#35;",
	"|", "&#124;",
)

// EscapeMarkdownSafe flattens untrusted text to a single control-char-free line and escapes
// Markdown/table/link delimiters (including |, [, ], (, ), `, newlines, and HTML/tag markers)
// so untrusted strings can never break Feishu Card JSON 2.0 Markdown or spoof links.
func EscapeMarkdownSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return safeMDEscaper.Replace(oneLine(s))
}

// ImageBlock builds a documented Feishu Card JSON 2.0 img element for a validated img_key.
// Returns nil when imgKey is invalid so callers can safely omit or degrade it.
func ImageBlock(imgKey, alt string) map[string]any {
	if !ValidImageKey(imgKey) {
		return nil
	}
	altText := strings.TrimSpace(oneLine(alt))
	if altText == "" {
		altText = "image"
	}
	return map[string]any{
		"tag":        "img",
		"img_key":    imgKey,
		"preview":    true,
		"scale_type": "fit_horizontal",
		"alt":        text(clipRunes(altText, 80)),
	}
}

// TableColumn defines one column of a Feishu Card JSON 2.0 table component. All fields are
// unexported: columns are built with NewTableColumn / NewTableColumnWith and configured with
// Option functions, so the package's exported-record ratchet stays flat.
type TableColumn struct {
	name        string
	displayName string
	align       string // optional: "left", "center", "right"
	dataType    string // ""/"lark_md" (default, escaped cells) or "options" (colored tag cells)
}

// NewTableColumn constructs a default lark_md TableColumn for TableBlock.
func NewTableColumn(name, displayName string) TableColumn {
	return TableColumn{name: name, displayName: displayName}
}

// TableColumnOption customizes a TableColumn built with NewTableColumnWith.
type TableColumnOption func(*TableColumn)

// NewTableColumnWith constructs a TableColumn and applies options (data type, alignment).
func NewTableColumnWith(name, displayName string, opts ...TableColumnOption) TableColumn {
	c := NewTableColumn(name, displayName)
	for _, o := range opts {
		if o != nil {
			o(&c)
		}
	}
	return c
}

// WithTableColumnDataType sets the Feishu table column data_type. Only "options" changes the
// default escaped lark_md column (its cells are colored {text,color} tags); every other value
// (including "" and "lark_md") keeps the safe escaped Markdown path.
func WithTableColumnDataType(dataType string) TableColumnOption {
	return func(c *TableColumn) { c.dataType = normalizeTableColumnDataType(dataType) }
}

func normalizeTableColumnDataType(dataType string) string {
	if strings.EqualFold(strings.TrimSpace(dataType), "options") {
		return "options"
	}
	return "lark_md"
}

// tableOptionColors is the documented Feishu Card 2.0 table options-cell color set. It is a
// strict subset of the header text_tag palette: emitting an unsupported color can make Feishu
// reject the whole table/card, so any other value is normalized to grey.
var tableOptionColors = map[string]bool{
	"red": true, "orange": true, "yellow": true, "green": true,
	"blue": true, "purple": true, "grey": true,
}

// SafeTableOptionColor reports color as a legal table options tag color, mapping the header
// palette aliases (gray/neutral -> grey, wathet -> blue) and unknown/empty values to grey.
func SafeTableOptionColor(color string) string {
	c := strings.ToLower(strings.TrimSpace(color))
	if tableOptionColors[c] {
		return c
	}
	switch c {
	case "gray", "neutral":
		return "grey"
	case "wathet":
		return "blue"
	default:
		return "grey"
	}
}

// TableCell is one rich table cell. Plain string row values keep the strictly escaped lark_md
// path; construct a TableCell for a colored options tag (NewTableOptionCell) or a validated
// deep-link title (NewTableLinkCell). It carries only unexported fields, so it is a
// constructor-only value and adds no exported record to the domain ratchet.
type TableCell struct {
	text  string
	url   string // non-empty: render as a safe [title](url) lark_md link
	color string // non-empty: render as an options tag {text,color} (or inline tag in lark_md)
}

// NewTableOptionCell builds a cell for an data_type:"options" column: a one-line bounded label
// and a whitelisted color (unknown colors degrade to grey).
func NewTableOptionCell(text, color string) TableCell {
	return TableCell{
		text:  clipRunes(oneLine(text), answerMaxCell),
		color: SafeTableOptionColor(color),
	}
}

// NewTableLinkCell builds a lark_md cell whose title is escaped and whose http(s) URL is
// validated and normalized with the same strict validator as LinkBtn/NormalizeVisualURL (control
// chars, non-http(s), hostless and over-long URLs are rejected). An invalid URL degrades to the
// escaped plain title, so untrusted text can never inject a link or break the table.
func NewTableLinkCell(title, rawURL string) TableCell {
	t := clipRunes(oneLine(title), answerMaxCell)
	norm, ok := NormalizeVisualURL(rawURL)
	if !ok {
		return TableCell{text: t}
	}
	return TableCell{text: t, url: norm}
}

// TableOption configures a TableBlock beyond its columns and rows.
type TableOption func(*tableConfig)

// tableConfig is the unexported per-table options bag.
type tableConfig struct {
	pageSize int // 0 means the Feishu default of 5
}

// WithTablePageSize sets the table's page_size. Feishu allows 1..10 (default 5); values outside
// the range are clamped rather than emitted (an out-of-range page_size would reject the card).
func WithTablePageSize(n int) TableOption {
	return func(cfg *tableConfig) { cfg.pageSize = n }
}

func clampTablePageSize(n int) int {
	switch {
	case n < 1:
		return 1
	case n > 10:
		return 10
	default:
		return n
	}
}

// TableBlock builds a compact documented Feishu Card JSON 2.0 table component. String cells are
// strictly escaped against Markdown/pipe/link injection; TableCell values add colored options
// tags (for data_type:"options" columns) or validated safe deep links. Returns nil when columns
// or rows are empty.
// Note: Feishu Card JSON 2.0 allows table ONLY as a top-level card body element (never nested
// inside collapsible_panel, column_set, form, or interactive_container). For metrics inside a
// collapsible_panel, use MetricColumnsRow instead.
func TableBlock(columns []TableColumn, rows []map[string]any, opts ...TableOption) map[string]any {
	if len(columns) == 0 || len(rows) == 0 {
		return nil
	}
	cfg := tableConfig{pageSize: 5}
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	pageSize := clampTablePageSize(cfg.pageSize)
	cols := make([]any, 0, len(columns))
	for _, col := range columns {
		if strings.TrimSpace(col.name) == "" {
			continue
		}
		display := strings.TrimSpace(oneLine(col.displayName))
		if display == "" {
			display = " "
		}
		c := map[string]any{
			"name":         col.name,
			"display_name": clipRunes(display, 40),
			"data_type":    normalizeTableColumnDataType(col.dataType),
			"width":        "auto",
		}
		switch col.align {
		case "center", "right":
			c["horizontal_align"] = col.align
		}
		cols = append(cols, c)
	}
	if len(cols) == 0 {
		return nil
	}
	rowEls := make([]any, 0, len(rows))
	for _, r := range rows {
		rowObj := make(map[string]any, len(columns))
		for _, col := range columns {
			if strings.TrimSpace(col.name) == "" {
				continue
			}
			rowObj[col.name] = renderTableCell(col, r[col.name])
		}
		rowEls = append(rowEls, rowObj)
	}
	return map[string]any{
		"tag":        "table",
		"page_size":  pageSize,
		"row_height": "low",
		"header_style": map[string]any{
			"text_align":       "left",
			"text_size":        "normal",
			"background_style": "grey",
			"bold":             true,
			"lines":            1,
		},
		"columns": cols,
		"rows":    rowEls,
	}
}

// renderTableCell renders one row value for its column's data type.
func renderTableCell(col TableColumn, v any) any {
	optionsCol := normalizeTableColumnDataType(col.dataType) == "options"
	switch cell := v.(type) {
	case TableCell:
		return renderRichTableCell(col, cell)
	case string:
		if optionsCol {
			// Options tag labels are plain text, not Markdown: no HTML-entity escaping.
			return optionsTagCell(plainTagText(cell, answerMaxCell), "grey")
		}
		return EscapeMarkdownSafe(clipRunes(oneLine(cell), answerMaxCell))
	case nil:
		if optionsCol {
			return optionsTagCell("—", "grey")
		}
		return ""
	default:
		if optionsCol {
			return optionsTagCell(plainTagText(fmt.Sprint(v), answerMaxCell), "grey")
		}
		return EscapeMarkdownSafe(clipRunes(oneLine(fmt.Sprint(v)), answerMaxCell))
	}
}

// renderRichTableCell renders a TableCell according to the column type.
func renderRichTableCell(col TableColumn, cell TableCell) any {
	if normalizeTableColumnDataType(col.dataType) == "options" {
		text := plainTagText(cell.text, answerMaxCell)
		if strings.TrimSpace(text) == "" {
			text = "—"
		}
		return optionsTagCell(text, cell.color)
	}
	// Default lark_md column.
	if cell.url != "" {
		label := EscapeMarkdownSafe(cell.text)
		if label == "" {
			label = cell.url
		}
		return "[" + label + "](" + cell.url + ")"
	}
	if cell.color != "" {
		// An options-style cell supplied to a markdown column renders as an inline colored tag.
		return InlineTag(cell.text, cell.color)
	}
	return EscapeMarkdownSafe(clipRunes(oneLine(cell.text), answerMaxCell))
}

// plainTagText flattens untrusted options-tag label text to a single control-char-free line and
// rune-clips it, WITHOUT Markdown/HTML entity replacement. A table options cell's text is a
// plain tag label (Feishu renders it verbatim), so EscapeMarkdownSafe's entities (&#95; &#40; …)
// would show up as literal text inside the tag.
func plainTagText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return clipRunes(oneLine(s), n)
}

// optionsTagCell is the Feishu table data_type:"options" cell value: an array of colored tag
// objects [{"text":...,"color":...}] per the official table spec (a bare object is schema-
// rejected and would degrade the whole card). The label is plain text and the color is
// whitelisted.
func optionsTagCell(text, color string) []map[string]any {
	return []map[string]any{{"text": text, "color": SafeTableOptionColor(color)}}
}

// MetricColumnsRow builds a compact weighted column_set row legal inside Feishu Card JSON 2.0
// collapsible_panel containers (where tag="table" is forbidden by Feishu). Every cell is strictly
// escaped against Markdown/link/tag injection, and empty cells render as "—" so markdown blocks
// are never blank. Returns nil when cells is empty.
func MetricColumnsRow(cells []string, weights []int, header bool) map[string]any {
	if len(cells) == 0 {
		return nil
	}
	cols := make([]any, 0, len(cells))
	for i, raw := range cells {
		w := 1
		if i < len(weights) && weights[i] > 0 {
			w = weights[i]
		}
		escaped := EscapeMarkdownSafe(clipRunes(oneLine(raw), answerMaxCell))
		if escaped == "" {
			escaped = "—"
		}
		content := escaped
		if header {
			content = "**" + escaped + "**"
		}
		cols = append(cols, map[string]any{
			"tag":            "column",
			"width":          "weighted",
			"weight":         w,
			"vertical_align": "center",
			"elements": []any{
				map[string]any{
					"tag":     "markdown",
					"content": content,
				},
			},
		})
	}
	bg := "default"
	if header {
		bg = "grey"
	}
	return map[string]any{
		"tag":                "column_set",
		"flex_mode":          "none",
		"background_style":   bg,
		"horizontal_spacing": "8px",
		"columns":            cols,
	}
}

// PanelElements adds a bordered collapsible_panel with a right-side rotating chevron carrying
// mixed Feishu Card JSON 2.0 elements legal inside a collapsible_panel (such as markdown, img,
// column_set, and hr). Elements forbidden inside collapsible_panel by Feishu Card JSON 2.0
// (table, chart, form, nested collapsible_panel) as well as nil/empty elements are skipped; if no valid
// elements remain, nothing is appended.
func (c *Card) PanelElements(title string, expanded bool, elements ...map[string]any) *Card {
	kept := make([]any, 0, len(elements))
	for _, el := range elements {
		if len(el) == 0 || !validPanelChild(el) {
			continue
		}
		kept = append(kept, el)
	}
	if len(kept) == 0 {
		return c
	}
	c.Body.Elements = append(c.Body.Elements, map[string]any{
		"tag":      "collapsible_panel",
		"expanded": expanded,
		"header": map[string]any{
			"title":               map[string]any{"tag": "markdown", "content": title},
			"vertical_align":      "center",
			"icon":                map[string]any{"tag": "standard_icon", "token": "down-small-ccm_outlined", "size": "16px 16px"},
			"icon_position":       "right",
			"icon_expanded_angle": -180,
		},
		"border":           map[string]any{"color": "grey", "corner_radius": "6px"},
		"vertical_spacing": "8px",
		"padding":          "8px 12px 8px 12px",
		"elements":         kept,
	})
	return c
}

func validPanelChild(el map[string]any) bool {
	tag, _ := el["tag"].(string)
	switch tag {
	case "", "table", "chart", "form", "collapsible_panel":
		return false
	case "markdown":
		content, _ := el["content"].(string)
		return strings.TrimSpace(content) != ""
	case "column_set":
		cols, _ := el["columns"].([]any)
		if len(cols) == 0 {
			return false
		}
		for _, rawCol := range cols {
			col, ok := rawCol.(map[string]any)
			if !ok {
				return false
			}
			inner, _ := col["elements"].([]any)
			if len(inner) == 0 {
				return false
			}
			for _, rawInner := range inner {
				var sub map[string]any
				switch x := rawInner.(type) {
				case map[string]any:
					sub = x
				case Button:
					sub = map[string]any(x)
				default:
					return false
				}
				if sub["tag"] == "column_set" || !validPanelChild(sub) {
					return false
				}
			}
		}
		return true
	case "interactive_container":
		inner, _ := el["elements"].([]any)
		if len(inner) == 0 {
			return false
		}
		for _, rawInner := range inner {
			sub, ok := rawInner.(map[string]any)
			if !ok || !validPanelChild(sub) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// ValidateCardNesting verifies that a rendered Feishu Card JSON 2.0 payload obeys container
// nesting and non-empty container invariants:
//   - table, chart and form must never be nested inside collapsible_panel, column_set, form, or interactive_container,
//   - collapsible_panel must never be nested inside another container,
//   - container components (collapsible_panel, column_set, column, form, interactive_container) must never be empty.
func ValidateCardNesting(cardJSON string) error {
	var root map[string]any
	if err := json.Unmarshal([]byte(cardJSON), &root); err != nil {
		return fmt.Errorf("invalid card json: %w", err)
	}
	body, ok := root["body"].(map[string]any)
	if !ok {
		return nil
	}
	els, _ := body["elements"].([]any)
	return validateNestingElements(els, "")
}

func validateNestingElements(els []any, parentContainer string) error {
	for _, raw := range els {
		el, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tag, _ := el["tag"].(string)
		if parentContainer != "" {
			switch tag {
			case "table", "chart", "form", "collapsible_panel":
				return fmt.Errorf("feishu card 2.0 forbids %q nested inside %q", tag, parentContainer)
			case "column_set":
				if parentContainer == "column_set" {
					return fmt.Errorf("feishu card 2.0 forbids nested column_set inside column_set")
				}
			}
		}
		switch tag {
		case "column_set":
			cols, _ := el["columns"].([]any)
			if len(cols) == 0 {
				return fmt.Errorf("feishu card 2.0 column_set has empty columns")
			}
			for _, rawCol := range cols {
				col, ok := rawCol.(map[string]any)
				if !ok {
					continue
				}
				inner, _ := col["elements"].([]any)
				if len(inner) == 0 {
					return fmt.Errorf("feishu card 2.0 column_set column has empty elements")
				}
				if err := validateNestingElements(inner, "column_set"); err != nil {
					return err
				}
			}
		case "collapsible_panel", "form", "interactive_container":
			inner, _ := el["elements"].([]any)
			if len(inner) == 0 {
				return fmt.Errorf("feishu card 2.0 %q has empty elements", tag)
			}
			if err := validateNestingElements(inner, tag); err != nil {
				return err
			}
		}
	}
	return nil
}

// CountComponents recursively counts Feishu Card JSON 2.0 components in elements (including table
// headers/cells, column_set columns, collapsible_panel headers/icons, forms, and interactive
// containers) so callers can enforce Feishu's 200-component card limit deterministically both
// in-memory and on unmarshaled CardKit JSON.
func CountComponents(els []any) int {
	n := 0
	for _, raw := range els {
		var el map[string]any
		switch x := raw.(type) {
		case map[string]any:
			el = x
		case Button:
			el = map[string]any(x)
		default:
			continue
		}
		n++
		switch el["tag"] {
		case "chart":
			// A native chart is one root component; its VChart data rows are not child components.
		case "table":
			rows, _ := el["rows"].([]any)
			cols, _ := el["columns"].([]any)
			n += (len(rows) + 1) * len(cols)
		case "column_set":
			cols, _ := el["columns"].([]any)
			for _, rawCol := range cols {
				col, ok := rawCol.(map[string]any)
				if !ok {
					continue
				}
				n++
				inner, _ := col["elements"].([]any)
				n += CountComponents(inner)
			}
		case "collapsible_panel":
			if hdr, ok := el["header"].(map[string]any); ok {
				if hdr["title"] != nil {
					n++
				}
				if hdr["icon"] != nil {
					n++
				}
			}
			inner, _ := el["elements"].([]any)
			n += CountComponents(inner)
		case "form", "interactive_container":
			inner, _ := el["elements"].([]any)
			n += CountComponents(inner)
		}
	}
	return n
}

// StripImages replaces any Feishu Card JSON 2.0 img elements (including inside collapsible_panel
// or column_set) with safe grey notation text preserving their alt caption, so an expired or
// cross-tenant img_key can never cause an interactive card to be dropped or lose its buttons.
// Returns (cardJSON, false) when the card contains no img elements or cannot be parsed.
func StripImages(cardJSON string) (string, bool) {
	var root map[string]any
	if err := json.Unmarshal([]byte(cardJSON), &root); err != nil {
		return cardJSON, false
	}
	body, ok := root["body"].(map[string]any)
	if !ok {
		return cardJSON, false
	}
	els, ok := body["elements"].([]any)
	if !ok || len(els) == 0 {
		return cardJSON, false
	}
	next, changed := stripImagesInElements(els)
	if !changed || len(next) == 0 {
		return cardJSON, false
	}
	body["elements"] = next
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(root); err != nil {
		return cardJSON, false
	}
	return strings.TrimSuffix(b.String(), "\n"), true
}

func stripImagesInElements(els []any) ([]any, bool) {
	changed := false
	out := make([]any, 0, len(els))
	for _, raw := range els {
		m, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		if m["tag"] == "img" {
			changed = true
			if alt := strings.TrimSpace(plainContent(m["alt"])); alt != "" {
				out = append(out, map[string]any{
					"tag":       "markdown",
					"text_size": "notation",
					"content":   "<font color='grey'>" + EscapeMarkdownSafe(clipRunes(alt, 80)) + "</font>",
				})
			}
			continue
		}
		switch m["tag"] {
		case "column_set":
			cols, _ := m["columns"].([]any)
			keptCols := make([]any, 0, len(cols))
			setChanged := false
			for _, rawCol := range cols {
				col, ok := rawCol.(map[string]any)
				if !ok {
					keptCols = append(keptCols, rawCol)
					continue
				}
				colEls, _ := col["elements"].([]any)
				keptEls, colChanged := stripImagesInElements(colEls)
				if colChanged {
					setChanged = true
				}
				if len(keptEls) == 0 && len(colEls) > 0 {
					setChanged = true
					continue
				}
				if colChanged {
					col["elements"] = keptEls
				}
				keptCols = append(keptCols, col)
			}
			if setChanged {
				changed = true
				if len(keptCols) == 0 {
					continue
				}
				m["columns"] = keptCols
			}
		case "collapsible_panel", "form", "interactive_container":
			if sub, ok := m["elements"].([]any); ok {
				keptSub, subChanged := stripImagesInElements(sub)
				if subChanged {
					changed = true
					if len(keptSub) == 0 && len(sub) > 0 {
						continue
					}
					m["elements"] = keptSub
				}
			}
		}
		out = append(out, m)
	}
	return out, changed
}
