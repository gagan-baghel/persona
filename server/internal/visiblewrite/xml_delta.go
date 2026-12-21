package visiblewrite

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	maxAnchorDepth = 4
	maxTableDepth  = 16
	maxSpanValue   = 32
)

var deltaCharNormalizer = strings.NewReplacer(
	"\u00a0", " ",
	"\u200b", "",
	"\u200c", "",
	"\u200d", "",
	"\ufeff", "",
)

// ExtractVisibleText converts a raw write payload in format into visible prose suitable for
// voicelint.ScanEntityIDs:
//   - FormatPlain / FormatMarkdown: returned unchanged.
//   - FormatHTML: streamed via golang.org/x/net/html.NewTokenizer (full HTML5 rawtext/entity/malformed
//     markup tolerance).
//   - FormatXMLFragment: streamed via an O(N) fault-tolerant XML fragment tokenizer that preserves
//     CDATA, skips comments and rawtext script/style/formula blocks, and treats stray unescaped '<'
//     as literal text without dropping subsequent content.
//
// Both markup modes concatenate inline tags with zero inserted spaces (so "<b>501</b>410382" becomes
// "501410382"), separate block boundaries with newlines, ignore machine attributes, preserve http(s)
// anchor URLs as percent-encoded Markdown links, normalize NBSP/zero-width characters, emit single-line
// backtick spans for inline <code> (and fenced blocks for <pre>), bound anchor/table nesting depth,
// and filter table cells ONLY when they hold a real formula, a short ASCII/date/metric atomic value
// in a machine/ID/metric/date column, or a standalone URL/ISO-date/pure numeric metric (never
// blanket-exempting narrative table cells).
func ExtractVisibleText(raw string, format ContentFormat) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	switch format {
	case FormatHTML:
		var p xmlDeltaParser
		return p.parseHTML(raw)
	case FormatXMLFragment:
		var p xmlDeltaParser
		return p.parseXMLFragment(raw)
	default:
		return raw
	}
}

var xmlSkipSubtreeTags = map[string]bool{
	"script":   true,
	"style":    true,
	"template": true,
	"noscript": true,
	"svg":      true,
	"formula":  true,
	"math":     true,
}

var xmlRawTextSkipTags = map[string]bool{
	"script":  true,
	"style":   true,
	"formula": true,
}

var xmlBlockTags = map[string]bool{
	"p": true, "div": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"heading1": true, "heading2": true, "heading3": true,
	"heading4": true, "heading5": true, "heading6": true,
	"heading7": true, "heading8": true, "heading9": true,
	"li": true, "ul": true, "ol": true, "dl": true, "dt": true, "dd": true,
	"blockquote": true, "quote": true,
	"br": true, "hr": true,
	"section": true, "article": true, "header": true, "footer": true,
	"nav": true, "aside": true, "main": true, "figure": true, "figcaption": true,
	"callout": true, "grid": true, "grid_column": true,
	"bullet": true, "ordered": true, "todo": true, "block": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "caption": true,
}

// machineColumnHeaders are normalized table header labels that denote pure machine/ID/link/metric/date
// columns. Even in these columns, prose narrative cells (including spaceless CJK clauses) are still scanned.
var machineColumnHeaders = map[string]bool{
	"id": true, "ticket_id": true, "issue_id": true, "item_id": true,
	"task_id": true, "work_item_id": true, "key": true, "code": true,
	"url": true, "link": true, "href": true,
	"date": true, "time": true, "timestamp": true,
	"count": true, "total": true, "metric": true, "formula": true,
	"编号": true, "单号": true, "链接": true, "日期": true, "时间": true, "数量": true, "公式": true, // i18n-ignore: CJK machine/metric table headers
}

var atomicMetricUnits = map[string]bool{
	"ms": true, "us": true, "ns": true, "s": true,
	"sec": true, "secs": true, "min": true, "mins": true, "hr": true, "hrs": true,
	"b": true, "kb": true, "mb": true, "gb": true, "tb": true, "bytes": true,
	"qps": true, "rps": true, "tps": true, "ops": true,
	"rows": true, "items": true, "tasks": true, "jobs": true, "users": true,
	"usd": true, "cny": true, "rmb": true, "eur": true, "gbp": true, "jpy": true,
}

var atomicCJKMetricUnits = map[string]bool{
	"毫秒": true, "微秒": true, "纳秒": true, "字节": true, "分钟": true, "小时": true, // i18n-ignore: CJK atomic metric units
	"条": true, "次": true, "行": true, "个": true, "人": true, "台": true, "核": true, "元": true, "万": true, "亿": true, // i18n-ignore: CJK atomic count units
}

type tagAttr struct {
	key string
	val string
}

type anchorFrame struct {
	href string
	buf  strings.Builder
}

type tableFrame struct {
	headers        map[int]string
	rowspans       map[int]int
	inThead        bool
	inTbody        bool
	inRow          bool
	rowIndex       int
	colIndex       int
	inCell         bool
	cellIsHeader   bool
	cellColStart   int
	cellColspan    int
	cellHasFormula bool
	cellBuf        strings.Builder
}

type xmlDeltaParser struct {
	out                strings.Builder
	skipStack          []string
	preDepth           int
	preBuf             strings.Builder
	codeDepth          int
	codeBuf            strings.Builder
	justClosedCode     bool
	anchorStack        []anchorFrame
	ignoredAnchorDepth int
	tableStack         []tableFrame
	ignoredTableDepth  int
}

func (p *xmlDeltaParser) parseHTML(raw string) string {
	z := html.NewTokenizer(strings.NewReader(raw))
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			p.flushOpenState()
			return finalizeVisibleText(p.out.String())
		case html.TextToken:
			tok := z.Token()
			p.handleCharData(tok.Data)
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			var attrs []tagAttr
			if len(tok.Attr) > 0 {
				attrs = make([]tagAttr, 0, len(tok.Attr))
				for _, a := range tok.Attr {
					attrs = append(attrs, tagAttr{key: a.Key, val: a.Val})
				}
			}
			p.handleStart(strings.ToLower(tok.Data), attrs, tt == html.SelfClosingTagToken)
		case html.EndTagToken:
			tok := z.Token()
			p.handleEnd(strings.ToLower(tok.Data))
		}
	}
}

// parseXMLFragment is a single-pass O(N) fault-tolerant XML fragment tokenizer that preserves
// CDATA verbatim, skips comments/declarations/rawtext skip blocks, and treats stray unescaped '<'
// (such as "Latency < 50ms" or "x<100") as literal text instead of aborting.
func (p *xmlDeltaParser) parseXMLFragment(raw string) string {
	n := len(raw)
	lastGT := strings.LastIndexByte(raw, '>')
	lastPIEnd := strings.LastIndex(raw, "?>")
	lastSQ := strings.LastIndexByte(raw, '\'')
	lastDQ := strings.LastIndexByte(raw, '"')
	for i := 0; i < n; {
		lt := strings.IndexByte(raw[i:], '<')
		if lt < 0 {
			p.handleCharData(html.UnescapeString(raw[i:]))
			break
		}
		if lt > 0 {
			p.handleCharData(html.UnescapeString(raw[i : i+lt]))
			i += lt
		}
		if i+1 >= n {
			p.handleCharData("<")
			i++
			continue
		}

		// 1. XML comment <!-- ... -->
		if strings.HasPrefix(raw[i:], "<!--") {
			if closeRel := strings.Index(raw[i+4:], "-->"); closeRel >= 0 {
				i = i + 4 + closeRel + 3
				continue
			}
			break // unclosed comment to EOF
		}

		// 2. CDATA section <![CDATA[ ... ]]>
		if strings.HasPrefix(raw[i:], "<![CDATA[") {
			if closeRel := strings.Index(raw[i+9:], "]]>"); closeRel >= 0 {
				p.handleCharData(raw[i+9 : i+9+closeRel])
				i = i + 9 + closeRel + 3
				continue
			}
			p.handleCharData(raw[i+9:])
			break
		}

		// Every remaining construct (<?...?>, <!...>, </tag>, <tag ...>) requires a '>' after i.
		if i >= lastGT {
			p.handleCharData("<")
			i++
			continue
		}

		// 3. Processing instruction <? ... ?>
		if raw[i+1] == '?' {
			if i+2 <= lastPIEnd {
				if closeRel := strings.Index(raw[i+2:], "?>"); closeRel >= 0 {
					i = i + 2 + closeRel + 2
					continue
				}
			}
			p.handleCharData("<")
			i++
			continue
		}

		// 4. Declaration <!DOCTYPE ...> or similar
		if raw[i+1] == '!' {
			if closeRel := strings.IndexByte(raw[i+2:], '>'); closeRel >= 0 {
				i = i + 2 + closeRel + 1
				continue
			}
			p.handleCharData("<")
			i++
			continue
		}

		// 5. End tag </name>
		if raw[i+1] == '/' {
			name, nextIdx, ok := parseXMLEndTag(raw, i)
			if ok {
				p.handleEnd(name)
				i = nextIdx
				continue
			}
			p.handleCharData("<")
			i++
			continue
		}

		// 6. Start or self-closing tag <name ...> / <name .../>
		name, attrs, selfClosing, nextIdx, ok := parseXMLStartTag(raw, i, lastSQ, lastDQ)
		if !ok {
			p.handleCharData("<")
			i++
			continue
		}

		// Raw-text skip tags (<script>, <style>, <formula>) in XML fragments skip directly to their
		// matching close tag so unescaped '<' inside scripts/formulas never corrupts later content.
		if !selfClosing && xmlRawTextSkipTags[name] && p.preDepth == 0 && p.codeDepth == 0 {
			i = skipXMLRawTextElement(raw, nextIdx, name)
			continue
		}

		p.handleStart(name, attrs, selfClosing)
		i = nextIdx
	}
	p.flushOpenState()
	return finalizeVisibleText(p.out.String())
}

func parseXMLEndTag(s string, pos int) (name string, nextIdx int, ok bool) {
	n := len(s)
	j := pos + 2
	if j >= n || !isXMLNameStart(s[j]) {
		return "", 0, false
	}
	nameStart := j
	for j < n && isXMLNamePart(s[j]) {
		j++
	}
	rawName := s[nameStart:j]
	for j < n && isXMLSpace(s[j]) {
		j++
	}
	if j >= n || s[j] != '>' {
		return "", 0, false
	}
	return stripXMLNamespace(strings.ToLower(rawName)), j + 1, true
}

func parseXMLStartTag(s string, pos, lastSQ, lastDQ int) (name string, attrs []tagAttr, selfClosing bool, nextIdx int, ok bool) {
	n := len(s)
	j := pos + 1
	if j >= n || !isXMLNameStart(s[j]) {
		return "", nil, false, 0, false
	}
	nameStart := j
	for j < n && isXMLNamePart(s[j]) {
		j++
	}
	rawName := s[nameStart:j]
	if j >= n {
		return "", nil, false, 0, false
	}
	// Must be followed by whitespace, '>', or '/>'.
	if s[j] != '>' && s[j] != '/' && !isXMLSpace(s[j]) {
		return "", nil, false, 0, false
	}

	// Scan attributes until unquoted '>'. If another bare '<' appears before any quote or '>'
	// without attributes completing, bail cleanly so stray text like "<foo bar <baz>" isn't swallowed.
	for j < n {
		for j < n && isXMLSpace(s[j]) {
			j++
		}
		if j >= n {
			return "", nil, false, 0, false
		}
		if s[j] == '>' {
			return stripXMLNamespace(strings.ToLower(rawName)), attrs, false, j + 1, true
		}
		if s[j] == '/' && j+1 < n && s[j+1] == '>' {
			return stripXMLNamespace(strings.ToLower(rawName)), attrs, true, j + 2, true
		}
		if s[j] == '<' {
			return "", nil, false, 0, false
		}
		if !isXMLNameStart(s[j]) {
			return "", nil, false, 0, false
		}
		kStart := j
		for j < n && isXMLNamePart(s[j]) {
			j++
		}
		attrKey := stripXMLNamespace(strings.ToLower(s[kStart:j]))
		for j < n && isXMLSpace(s[j]) {
			j++
		}
		attrVal := ""
		if j < n && s[j] == '=' {
			j++
			for j < n && isXMLSpace(s[j]) {
				j++
			}
			if j < n && (s[j] == '"' || s[j] == '\'') {
				q := s[j]
				j++
				vStart := j
				if (q == '\'' && vStart > lastSQ) || (q == '"' && vStart > lastDQ) {
					return "", nil, false, 0, false
				}
				closeRel := strings.IndexByte(s[vStart:], q)
				if closeRel < 0 {
					return "", nil, false, 0, false
				}
				j = vStart + closeRel
				attrVal = html.UnescapeString(s[vStart:j])
				j++
			} else {
				vStart := j
				for j < n && !isXMLSpace(s[j]) && s[j] != '>' && s[j] != '<' && !(s[j] == '/' && j+1 < n && s[j+1] == '>') {
					j++
				}
				attrVal = html.UnescapeString(s[vStart:j])
			}
		}
		attrs = append(attrs, tagAttr{key: attrKey, val: attrVal})
	}
	return "", nil, false, 0, false
}

func skipXMLRawTextElement(s string, from int, tag string) int {
	n := len(s)
	for i := from; i+2 < n; {
		rel := strings.Index(s[i:], "</")
		if rel < 0 {
			return n
		}
		i += rel
		if endName, nextIdx, ok := parseXMLEndTag(s, i); ok && endName == tag {
			return nextIdx
		}
		i += 2
	}
	return n
}

func (p *xmlDeltaParser) handleStart(tag string, attrs []tagAttr, selfClosing bool) {
	if tag == "" {
		return
	}
	if len(p.skipStack) > 0 {
		if !selfClosing && xmlSkipSubtreeTags[tag] {
			p.skipStack = append(p.skipStack, tag)
		}
		return
	}
	if xmlSkipSubtreeTags[tag] {
		if !selfClosing {
			p.skipStack = append(p.skipStack, tag)
		}
		return
	}
	if p.preDepth > 0 {
		if !selfClosing && tag == "pre" {
			p.preDepth++
		} else if tag == "br" {
			p.preBuf.WriteByte('\n')
		}
		return
	}
	if p.codeDepth > 0 {
		if !selfClosing && tag == "code" {
			p.codeDepth++
		} else if tag == "br" {
			p.codeBuf.WriteByte(' ')
		}
		return
	}

	if selfClosing {
		if (tag == "td" || tag == "th") && p.ignoredTableDepth == 0 && p.currentTable() != nil {
			// Fall through to table cell handling so empty self-closing <td/>/<th/>
			// closes any open prior cell, applies rowspan/colspan, and advances colIndex.
		} else {
			if xmlBlockTags[tag] || tag == "td" || tag == "th" {
				p.writeBlockBreak()
			}
			return
		}
	}

	switch tag {
	case "pre":
		p.writeBlockBreak()
		p.preDepth = 1
		p.preBuf.Reset()
	case "code":
		p.codeDepth = 1
		p.codeBuf.Reset()
	case "a":
		if len(p.anchorStack) >= maxAnchorDepth {
			p.ignoredAnchorDepth++
			return
		}
		href := strings.TrimSpace(findAttr(attrs, "href"))
		p.anchorStack = append(p.anchorStack, anchorFrame{href: href})
	case "table":
		p.writeBlockBreak()
		if len(p.tableStack) >= maxTableDepth {
			p.ignoredTableDepth++
			return
		}
		p.tableStack = append(p.tableStack, tableFrame{
			headers:  map[int]string{},
			rowspans: map[int]int{},
		})
	case "thead":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				top.inThead = true
				top.inTbody = false
			}
		}
	case "tbody", "tfoot":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				top.inThead = false
				top.inTbody = true
			}
		}
	case "tr":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				if top.inRow {
					p.finishCurrentRow(top)
				}
				top.inRow = true
				top.colIndex = 0
				return
			}
		}
		p.writeBlockBreak()
	case "th", "td":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				p.finishCurrentCell(top)
				if !top.inRow {
					top.inRow = true
					top.colIndex = 0
				}
				for top.rowspans[top.colIndex] > 0 {
					top.colIndex++
				}
				colStart := top.colIndex
				colspan := parseSpanAttr(attrs, "colspan")
				rowspan := parseSpanAttr(attrs, "rowspan")
				if rowspan > 1 {
					for c := colStart; c < colStart+colspan; c++ {
						if rowspan > top.rowspans[c] {
							top.rowspans[c] = rowspan
						}
					}
				}
				if selfClosing {
					top.colIndex = colStart + colspan
					return
				}
				top.inCell = true
				top.cellIsHeader = tag == "th"
				top.cellColStart = colStart
				top.cellColspan = colspan
				top.cellHasFormula = hasFormulaAttr(attrs)
				top.cellBuf.Reset()
				return
			}
		}
		p.writeBlockBreak()
	default:
		if xmlBlockTags[tag] {
			p.writeBlockBreak()
		}
	}
}

func (p *xmlDeltaParser) handleEnd(tag string) {
	if tag == "" {
		return
	}
	if len(p.skipStack) > 0 {
		// Unwind to the nearest matching skip tag from top down so mismatched nested tags never lock the parser.
		for idx := len(p.skipStack) - 1; idx >= 0; idx-- {
			if p.skipStack[idx] == tag {
				p.skipStack = p.skipStack[:idx]
				return
			}
		}
		return
	}
	if p.preDepth > 0 {
		if tag == "pre" {
			p.preDepth--
			if p.preDepth == 0 {
				p.flushPre()
			}
		}
		return
	}
	if p.codeDepth > 0 {
		if tag == "code" {
			p.codeDepth--
			if p.codeDepth == 0 {
				p.flushCode()
			}
		}
		return
	}

	switch tag {
	case "a":
		if p.ignoredAnchorDepth > 0 {
			p.ignoredAnchorDepth--
			return
		}
		if len(p.anchorStack) > 0 {
			p.flushTopAnchor()
		}
	case "th", "td":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil && top.inCell {
				p.finishCurrentCell(top)
			}
		}
	case "tr":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				p.finishCurrentRow(top)
			}
		}
	case "thead":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				top.inThead = false
			}
		}
	case "tbody", "tfoot":
		if p.ignoredTableDepth == 0 {
			if top := p.currentTable(); top != nil {
				top.inTbody = false
			}
		}
	case "table":
		if p.ignoredTableDepth > 0 {
			p.ignoredTableDepth--
			p.writeBlockBreak()
			return
		}
		if len(p.tableStack) > 0 {
			top := &p.tableStack[len(p.tableStack)-1]
			if top.inRow || top.inCell {
				p.finishCurrentRow(top)
			}
			p.tableStack = p.tableStack[:len(p.tableStack)-1]
			p.writeBlockBreak()
		}
	default:
		if xmlBlockTags[tag] {
			p.writeBlockBreak()
		}
	}
}

func (p *xmlDeltaParser) handleCharData(text string) {
	if len(p.skipStack) > 0 || text == "" {
		return
	}
	norm := deltaCharNormalizer.Replace(text)
	if norm == "" {
		return
	}
	if p.preDepth > 0 {
		p.preBuf.WriteString(norm)
		return
	}
	if p.codeDepth > 0 {
		p.codeBuf.WriteString(norm)
		return
	}
	w := p.activeWriter()
	if p.justClosedCode {
		p.justClosedCode = false
		if strings.HasPrefix(norm, "`") && strings.HasSuffix(w.String(), "`") {
			w.WriteByte(' ')
		}
	}
	writeNormalizedInline(w, norm)
}

func (p *xmlDeltaParser) activeWriter() *strings.Builder {
	if len(p.anchorStack) > 0 {
		return &p.anchorStack[len(p.anchorStack)-1].buf
	}
	if p.ignoredTableDepth == 0 {
		if top := p.currentTable(); top != nil && top.inCell {
			return &top.cellBuf
		}
	}
	return &p.out
}

func (p *xmlDeltaParser) currentTable() *tableFrame {
	if len(p.tableStack) == 0 {
		return nil
	}
	return &p.tableStack[len(p.tableStack)-1]
}

func (p *xmlDeltaParser) writeBlockBreak() {
	p.justClosedCode = false
	w := p.activeWriter()
	s := w.String()
	if s == "" || strings.HasSuffix(s, "\n") {
		return
	}
	w.WriteByte('\n')
}

func (p *xmlDeltaParser) flushCode() {
	raw := collapseCodeWhitespace(p.codeBuf.String())
	p.codeBuf.Reset()
	if raw == "" {
		return
	}
	w := p.activeWriter()
	if strings.HasSuffix(w.String(), "`") {
		w.WriteByte(' ')
	}
	w.WriteString(wrapInlineBackticks(raw))
	p.justClosedCode = true
}

func (p *xmlDeltaParser) flushPre() {
	p.justClosedCode = false
	body := strings.Trim(p.preBuf.String(), "\r\n")
	p.preBuf.Reset()
	if strings.TrimSpace(body) == "" {
		return
	}
	fence := strings.Repeat("`", max(3, longestBacktickRun(body)+1))
	p.writeBlockBreak()
	w := p.activeWriter()
	w.WriteString(fence)
	w.WriteByte('\n')
	w.WriteString(body)
	w.WriteByte('\n')
	w.WriteString(fence)
	w.WriteByte('\n')
}

func (p *xmlDeltaParser) flushTopAnchor() {
	p.justClosedCode = false
	last := len(p.anchorStack) - 1
	frame := p.anchorStack[last]
	p.anchorStack = p.anchorStack[:last]

	rawInner := frame.buf.String()
	trimmed := strings.TrimSpace(rawInner)
	if trimmed == "" {
		return
	}
	w := p.activeWriter()
	if isHTTPURL(frame.href) {
		label := sanitizeMarkdownLinkLabel(trimmed)
		href := sanitizeMarkdownLinkHref(frame.href)
		w.WriteByte('[')
		w.WriteString(label)
		w.WriteString("](")
		w.WriteString(href)
		w.WriteByte(')')
		return
	}
	// Preserve a single leading/trailing space on non-HTTP anchors so adjacent words do not glue together.
	if hasLeadingSpace(rawInner) {
		if existing := w.String(); existing != "" && !strings.HasSuffix(existing, " ") && !strings.HasSuffix(existing, "\n") {
			w.WriteByte(' ')
		}
	}
	w.WriteString(trimmed)
	if hasTrailingSpace(rawInner) {
		w.WriteByte(' ')
	}
}

func (p *xmlDeltaParser) finishCurrentRow(top *tableFrame) {
	p.finishCurrentCell(top)
	top.inRow = false
	top.rowIndex++
	for col, rem := range top.rowspans {
		if rem <= 1 {
			delete(top.rowspans, col)
		} else {
			top.rowspans[col] = rem - 1
		}
	}
}

func (p *xmlDeltaParser) finishCurrentCell(top *tableFrame) {
	if !top.inCell {
		return
	}
	p.justClosedCode = false
	// Flush any unclosed anchors inside this cell before reading cellBuf.
	for len(p.anchorStack) > 0 {
		p.flushTopAnchor()
	}
	p.ignoredAnchorDepth = 0

	cellText := finalizeVisibleText(top.cellBuf.String())
	// Record column headers ONLY for <thead> rows or row-0 <th> cells outside <tbody>;
	// <th> row headers inside <tbody> never overwrite column headers.
	isColumnHeader := top.inThead || (top.cellIsHeader && top.rowIndex == 0 && !top.inTbody)
	colStart := top.cellColStart
	colspan := max(1, top.cellColspan)
	hasFormula := top.cellHasFormula

	top.inCell = false
	top.cellIsHeader = false
	top.cellHasFormula = false
	top.cellBuf.Reset()
	top.colIndex = colStart + colspan

	if isColumnHeader {
		normHeader := normalizeHeaderLabel(cellText)
		if normHeader != "" {
			for c := colStart; c < colStart+colspan; c++ {
				top.headers[c] = normHeader
			}
		}
		if cellText != "" {
			p.emitTableCellToParent(cellText)
		}
		return
	}

	if cellText == "" {
		return
	}
	header := top.headers[colStart]
	if isExemptTableCell(cellText, header, hasFormula) {
		return
	}
	p.emitTableCellToParent(cellText)
}

func (p *xmlDeltaParser) emitTableCellToParent(text string) {
	var dst *strings.Builder
	if len(p.tableStack) >= 2 && p.tableStack[len(p.tableStack)-2].inCell {
		dst = &p.tableStack[len(p.tableStack)-2].cellBuf
	} else {
		dst = &p.out
	}
	if s := dst.String(); s != "" && !strings.HasSuffix(s, "\n") {
		dst.WriteByte('\n')
	}
	dst.WriteString(text)
	dst.WriteByte('\n')
}

func (p *xmlDeltaParser) flushOpenState() {
	if p.codeDepth > 0 {
		p.codeDepth = 0
		p.flushCode()
	}
	if p.preDepth > 0 {
		p.preDepth = 0
		p.flushPre()
	}
	for len(p.anchorStack) > 0 {
		p.flushTopAnchor()
	}
	p.ignoredAnchorDepth = 0
	p.ignoredTableDepth = 0
	for len(p.tableStack) > 0 {
		top := &p.tableStack[len(p.tableStack)-1]
		if top.inRow || top.inCell {
			p.finishCurrentRow(top)
		}
		p.tableStack = p.tableStack[:len(p.tableStack)-1]
	}
}

func isExemptTableCell(cellText, normalizedHeader string, hasFormulaAttr bool) bool {
	trimmed := strings.TrimSpace(cellText)
	if trimmed == "" {
		return true
	}
	// (a) Formula cells (real formula attribute or leading '=').
	if hasFormulaAttr || strings.HasPrefix(trimmed, "=") {
		return true
	}
	// (b) Pure machine/ID/link/metric/date column header AND short atomic value (never CJK/multi-clause prose).
	if machineColumnHeaders[normalizedHeader] && isShortAtomicCellValue(trimmed) {
		return true
	}
	// (c) Standalone URL, ISO date, or pure numeric metric (without prose words around it).
	if isStandaloneURL(trimmed) || isStandaloneISODate(trimmed) || isStandalonePureMetric(trimmed) {
		return true
	}
	return false
}

// isShortAtomicCellValue allows ONLY pure ASCII machine tokens, atomic ASCII link labels,
// dates, or pure numeric metrics — deliberately rejecting spaceless CJK narrative clauses such as
// "工单501410382还在排查待定位" or "MR#256待合入" even inside an "ID"/"单号" column.
func isShortAtomicCellValue(s string) bool {
	if s == "" || strings.ContainsAny(s, "\n\r") || utf8.RuneCountInString(s) > 80 {
		return false
	}
	if strings.ContainsAny(s, "。，,;；！？!?") { // i18n-ignore: sentence/clause punctuation
		return false
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, ")") {
		if mid := strings.Index(s, "]("); mid > 1 {
			label := strings.TrimSpace(s[1:mid])
			href := s[mid+2 : len(s)-1]
			if isHTTPURL(href) && len(label) <= 40 && isAtomicASCIIToken(label) {
				return true
			}
		}
	}
	if isAtomicASCIIToken(s) {
		return true
	}
	if isStandaloneISODate(s) || isStandaloneCJKDate(s) || isStandalonePureMetric(s) {
		return true
	}
	return false
}

func isAtomicASCIIToken(s string) bool {
	if s == "" || len(s) > 80 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func isStandaloneURL(s string) bool {
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	return isHTTPURL(s)
}

func isStandaloneISODate(s string) bool {
	if len(s) < 10 || len(s) > 32 || strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	sep := s[4]
	if sep != '-' && sep != '/' {
		return false
	}
	if s[7] != sep {
		return false
	}
	if !allASCIIDigits(s[0:4]) || !allASCIIDigits(s[5:7]) || !allASCIIDigits(s[8:10]) {
		return false
	}
	if len(s) == 10 {
		return true
	}
	if s[10] != 'T' && s[10] != 't' {
		return false
	}
	for i := 11; i < len(s); i++ {
		b := s[i]
		if !((b >= '0' && b <= '9') || b == ':' || b == '.' || b == '+' || b == '-' || b == 'Z' || b == 'z') {
			return false
		}
	}
	return true
}

// isStandaloneCJKDate matches pure CJK dates like "2026年12月14日".
func isStandaloneCJKDate(s string) bool {
	yPart, rest, ok := strings.Cut(s, "年") // i18n-ignore: CJK year separator
	if !ok || len(yPart) != 4 || !allASCIIDigits(yPart) {
		return false
	}
	mPart, dRest, ok := strings.Cut(rest, "月") // i18n-ignore: CJK month separator
	if !ok || len(mPart) < 1 || len(mPart) > 2 || !allASCIIDigits(mPart) {
		return false
	}
	dPart, tail, ok := strings.Cut(dRest, "日") // i18n-ignore: CJK day separator
	return ok && tail == "" && len(dPart) >= 1 && len(dPart) <= 2 && allASCIIDigits(dPart)
}

// isStandalonePureMetric matches pure numeric metrics (short counts <= 6 digits, decimals with
// trailing digits, strictly 3-digit comma-grouped numbers, percentages, signed deltas, currency
// amounts, or number + measurement unit). Rejects malformed comma lists like "501410382,501410383",
// trailing-dot IDs like "501410382.", and unadorned 7+ digit bare integers.
func isStandalonePureMetric(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "\n\r") {
		return false
	}
	hasDecor := false
	for _, sym := range []string{"$", "¥", "￥", "€", "£"} { // i18n-ignore: currency prefixes
		if strings.HasPrefix(s, sym) {
			s = strings.TrimSpace(s[len(sym):])
			hasDecor = true
			break
		}
	}
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		s = s[1:]
		hasDecor = true
	}
	if s == "" {
		return false
	}

	// Scan numeric prefix (digits, optional commas, optional single decimal point).
	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == ',' || s[i] == '.') {
		i++
	}
	numStr := s[:i]
	if numStr == "" {
		return false
	}

	intPart := numStr
	fracPart := ""
	hasDot := false
	if before, after, ok := strings.Cut(numStr, "."); ok {
		intPart = before
		fracPart = after
		hasDot = true
		if fracPart == "" || !allASCIIDigits(fracPart) {
			return false // reject trailing dot ("501410382.") or multiple dots
		}
		hasDecor = true
	}

	var intDigits int
	if strings.ContainsRune(intPart, ',') {
		groups := strings.Split(intPart, ",")
		if len(groups) < 2 || len(groups[0]) < 1 || len(groups[0]) > 3 || !allASCIIDigits(groups[0]) {
			return false // reject non-thousands comma lists ("501410382,501410383")
		}
		intDigits += len(groups[0])
		for _, g := range groups[1:] {
			if len(g) != 3 || !allASCIIDigits(g) {
				return false
			}
			intDigits += 3
		}
		hasDecor = true
	} else {
		if intPart == "" && !hasDot {
			return false
		}
		if intPart != "" && !allASCIIDigits(intPart) {
			return false
		}
		intDigits = len(intPart)
	}
	if intDigits == 0 && len(fracPart) == 0 {
		return false
	}

	rest := strings.TrimSpace(s[i:])
	if rest == "" {
		return hasDecor || intDigits <= 6
	}
	if rest == "%" || rest == "‰" {
		return true
	}
	return atomicMetricUnits[strings.ToLower(rest)] || atomicCJKMetricUnits[rest]
}

func normalizeHeaderLabel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	prevSep := false
	for _, r := range s {
		if unicode.IsSpace(r) || r == '-' || r == '_' {
			if b.Len() > 0 && !prevSep {
				b.WriteByte('_')
				prevSep = true
			}
			continue
		}
		b.WriteRune(r)
		prevSep = false
	}
	return strings.Trim(b.String(), "_")
}

func findAttr(attrs []tagAttr, name string) string {
	for _, a := range attrs {
		if strings.EqualFold(a.key, name) {
			return a.val
		}
	}
	return ""
}

func hasFormulaAttr(attrs []tagAttr) bool {
	for _, a := range attrs {
		if !strings.EqualFold(a.key, "formula") {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(a.val))
		if v != "" && v != "false" && v != "0" && v != "no" && v != "none" {
			return true
		}
	}
	return false
}

func parseSpanAttr(attrs []tagAttr, name string) int {
	raw := strings.TrimSpace(findAttr(attrs, name))
	if raw == "" {
		return 1
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 1
	}
	if n > maxSpanValue {
		return maxSpanValue
	}
	return n
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func sanitizeMarkdownLinkLabel(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		case '[':
			b.WriteByte('(')
		case ']':
			b.WriteByte(')')
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// sanitizeMarkdownLinkHref percent-encodes all non-ASCII bytes (>=0x80), control/whitespace bytes,
// and URL delimiter characters so voicelint's URL masker never truncates links mid-URL.
func sanitizeMarkdownLinkHref(s string) string {
	const hexDigits = "0123456789ABCDEF"
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		encode := c >= 0x80 || c <= 0x20 || c == 0x7f
		if !encode {
			switch c {
			case '<', '>', '"', '\'', '`', '{', '}', '[', ']', '|', '\\', '^', '(', ')':
				encode = true
			}
		}
		if encode {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func collapseCodeWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || r == ' ' {
			if b.Len() > 0 && !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func wrapInlineBackticks(code string) string {
	n := longestBacktickRun(code) + 1
	fence := strings.Repeat("`", n)
	if strings.HasPrefix(code, "`") || strings.HasSuffix(code, "`") {
		return fence + " " + code + " " + fence
	}
	return fence + code + fence
}

func longestBacktickRun(s string) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > best {
				best = cur
			}
		} else {
			cur = 0
		}
	}
	return best
}

func writeNormalizedInline(w *strings.Builder, text string) {
	if !strings.ContainsAny(text, "\r\n\t") {
		w.WriteString(text)
		return
	}
	lastSpace := false
	if existing := w.String(); len(existing) > 0 {
		lastByte := existing[len(existing)-1]
		lastSpace = lastByte == ' ' || lastByte == '\n'
	}
	for _, r := range text {
		if r == '\r' || r == '\n' || r == '\t' || r == ' ' {
			if !lastSpace {
				w.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		w.WriteRune(r)
		lastSpace = false
	}
}

func finalizeVisibleText(s string) string {
	s = deltaCharNormalizer.Replace(s)
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	prevBlank := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(out) > 0 && !prevBlank {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		out = append(out, trimmed)
		prevBlank = false
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func hasLeadingSpace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func hasTrailingSpace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsSpace(r)
}

func isXMLNameStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isXMLNamePart(b byte) bool {
	return isXMLNameStart(b) || (b >= '0' && b <= '9') || b == '-' || b == '.' || b == ':'
}

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func stripXMLNamespace(name string) string {
	if idx := strings.LastIndexByte(name, ':'); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

func allASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
