package voicelint

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Anonymous fix and warning codes emitted by PrepareMarkdown and CheckRatioThresholds.
const (
	FixCodeTildeRangeNormalized         = "TILDE_RANGE_NORMALIZED"
	FixCodeDupPunctCollapsed            = "DUP_PUNCT_COLLAPSED"
	WarningCodeUnescapedSingleTildePair = "UNESCAPED_SINGLE_TILDE_PAIR"
	WarningCodeRatioThresholdMismatch   = "RATIO_THRESHOLD_MISMATCH"
)

const enDash = "\u2013"

type byteSpan struct {
	start int
	end   int
}

type protectedScan struct {
	blockMasked []bool
	allMasked   []bool
	fenced      []byteSpan
	doubleTilde []byteSpan
}

// MarkdownPrepResult holds the normalized Markdown text and anonymous telemetry counts.
// All fields are unexported to keep the library surface free of exported record types.
type MarkdownPrepResult struct {
	text                string
	changed             bool
	tildeRangeFixes     int
	dupPunctFixes       int
	ratioChecked        int
	ratioWarnings       []RatioWarning
	unescapedTildePairs int
	fixCodes            []string
	warningCodes        []string
}

// Text returns the normalized Markdown text.
func (r MarkdownPrepResult) Text() string { return r.text }

// Changed reports whether normalization altered the input text.
func (r MarkdownPrepResult) Changed() bool { return r.changed }

// TildeRangeFixes returns the count of range tildes converted to en-dashes.
func (r MarkdownPrepResult) TildeRangeFixes() int { return r.tildeRangeFixes }

// DupPunctFixes returns the count of duplicate full-width punctuation runs collapsed.
func (r MarkdownPrepResult) DupPunctFixes() int { return r.dupPunctFixes }

// RatioChecked returns the number of fraction-to-threshold pairs checked.
func (r MarkdownPrepResult) RatioChecked() int { return r.ratioChecked }

// RatioWarnings returns a copy of anonymous ratio-threshold mismatch records.
func (r MarkdownPrepResult) RatioWarnings() []RatioWarning {
	return slices.Clone(r.ratioWarnings)
}

// UnescapedTildePairs returns the count of remaining isolated unescaped ASCII single-tilde pairs per paragraph.
func (r MarkdownPrepResult) UnescapedTildePairs() int { return r.unescapedTildePairs }

// FixCodes returns a copy of deterministic anonymous fix codes applied during preparation.
func (r MarkdownPrepResult) FixCodes() []string { return slices.Clone(r.fixCodes) }

// WarningCodes returns a copy of deterministic anonymous non-blocking warning codes.
func (r MarkdownPrepResult) WarningCodes() []string { return slices.Clone(r.warningCodes) }

// PrepareMarkdown applies deterministic GFM single-tilde strikethrough-safe range normalization
// and abnormal duplicate full-width punctuation collapse outside protected Markdown spans, then
// runs non-blocking single-tilde-pair and exact rational ratio-threshold checks.
func PrepareMarkdown(text string) MarkdownPrepResult {
	out, tildeFixes := NormalizeTildeRanges(text)
	out, dupFixes := NormalizeDuplicatePunctuation(out)
	scan := scanProtected(out)
	tildePairs := countUnescapedSingleTildePairsWithScan(out, scan)
	ratioRes := checkRatioThresholdsWithScan(out, scan)

	var fixCodes []string
	if tildeFixes > 0 {
		fixCodes = append(fixCodes, FixCodeTildeRangeNormalized)
	}
	if dupFixes > 0 {
		fixCodes = append(fixCodes, FixCodeDupPunctCollapsed)
	}

	var warningCodes []string
	if ratioRes.HitCount() > 0 {
		warningCodes = append(warningCodes, WarningCodeRatioThresholdMismatch)
	}
	if tildePairs > 0 {
		warningCodes = append(warningCodes, WarningCodeUnescapedSingleTildePair)
	}

	return MarkdownPrepResult{
		text:                out,
		changed:             out != text,
		tildeRangeFixes:     tildeFixes,
		dupPunctFixes:       dupFixes,
		ratioChecked:        ratioRes.CheckedCount(),
		ratioWarnings:       ratioRes.Warnings(),
		unescapedTildePairs: tildePairs,
		fixCodes:            fixCodes,
		warningCodes:        warningCodes,
	}
}

// NormalizeTildeRanges converts isolated unescaped ASCII '~' and full-width U+FF5E outside
// protected spans to en-dash (U+2013) strictly when flanked by valid same-line range endpoints
// (allowing at most one ASCII space on each side). It returns the rewritten text and replacement count.
func NormalizeTildeRanges(text string) (string, int) {
	if text == "" || (!strings.ContainsRune(text, '~') && !strings.ContainsRune(text, '～')) { // i18n-ignore: full-width tilde fast path
		return text, 0
	}
	spans := findProtectedSpans(text)
	n := len(text)
	var b strings.Builder
	fixes := 0
	wrote := 0

	processGap := func(gapStart, gapEnd int) {
		for i := gapStart; i < gapEnd; {
			ch := text[i]
			if ch == '~' {
				if (i == 0 || text[i-1] != '~') && (i+1 == n || text[i+1] != '~') &&
					hasSameLineRangeEndpoints(text[gapStart:gapEnd], i-gapStart, i+1-gapStart) {
					if fixes == 0 {
						b.Grow(n + 16)
					}
					b.WriteString(text[wrote:i])
					b.WriteString(enDash)
					wrote = i + 1
					fixes++
				}
				i++
				continue
			}
			r, sz := utf8.DecodeRuneInString(text[i:gapEnd])
			if r == '～' { // i18n-ignore: full-width tilde U+FF5E range marker
				prevSame := false
				if i > 0 {
					pr, _ := utf8.DecodeLastRuneInString(text[:i])
					prevSame = pr == '～' // i18n-ignore: full-width tilde U+FF5E
				}
				nextSame := false
				if i+sz < n {
					nr, _ := utf8.DecodeRuneInString(text[i+sz:])
					nextSame = nr == '～' // i18n-ignore: full-width tilde U+FF5E
				}
				if !prevSame && !nextSame && hasSameLineRangeEndpoints(text[gapStart:gapEnd], i-gapStart, i+sz-gapStart) {
					if fixes == 0 {
						b.Grow(n + 16)
					}
					b.WriteString(text[wrote:i])
					b.WriteString(enDash)
					wrote = i + sz
					fixes++
				}
			}
			if sz <= 0 {
				sz = 1
			}
			i += sz
		}
	}

	pos := 0
	for _, sp := range spans {
		if sp.start > pos {
			processGap(pos, sp.start)
		}
		pos = sp.end
	}
	if pos < n {
		processGap(pos, n)
	}
	if fixes == 0 {
		return text, 0
	}
	b.WriteString(text[wrote:])
	return b.String(), fixes
}

// NormalizeDuplicatePunctuation collapses consecutive runs (length >= 2) of only
// U+3001 (、), U+FF0C (，), U+FF1B (；), and U+FF1A (：) outside protected spans to a single rune.
// All other repeated punctuation (ellipses, dashes, periods, ASCII operators, pipes, etc.) is preserved.
func NormalizeDuplicatePunctuation(text string) (string, int) {
	if text == "" {
		return text, 0
	}
	if !strings.ContainsAny(text, "、，；：") { // i18n-ignore: target full-width punctuation fast path
		return text, 0
	}
	spans := findProtectedSpans(text)
	n := len(text)
	var b strings.Builder
	fixes := 0
	wrote := 0

	processGap := func(gapStart, gapEnd int) {
		for i := gapStart; i < gapEnd; {
			r, sz := utf8.DecodeRuneInString(text[i:gapEnd])
			if sz <= 0 {
				i++
				continue
			}
			if !isCollapsibleFullWidthPunct(r) {
				i += sz
				continue
			}
			runEnd := i + sz
			count := 1
			for runEnd < gapEnd {
				nr, nsz := utf8.DecodeRuneInString(text[runEnd:gapEnd])
				if nsz <= 0 || nr != r {
					break
				}
				runEnd += nsz
				count++
			}
			if count >= 2 {
				if fixes == 0 {
					b.Grow(n)
				}
				b.WriteString(text[wrote : i+sz])
				wrote = runEnd
				fixes++
			}
			i = runEnd
		}
	}

	pos := 0
	for _, sp := range spans {
		if sp.start > pos {
			processGap(pos, sp.start)
		}
		pos = sp.end
	}
	if pos < n {
		processGap(pos, n)
	}
	if fixes == 0 {
		return text, 0
	}
	b.WriteString(text[wrote:])
	return b.String(), fixes
}

func isCollapsibleFullWidthPunct(r rune) bool {
	switch r {
	case '、', '，', '；', '：': // i18n-ignore: full-width punctuation eligible for duplicate collapse
		return true
	}
	return false
}

// isRangeEnDash reports whether the en-dash (U+2013) starting at byte index idx in text
// sits strictly between valid same-line range endpoints (with at most one ASCII space per side).
func isRangeEnDash(text string, idx int) bool {
	if idx < 0 || idx+len(enDash) > len(text) || !strings.HasPrefix(text[idx:], enDash) {
		return false
	}
	return hasSameLineRangeEndpoints(text, idx, idx+len(enDash))
}

func isATXHeading(cols int, rest string) bool {
	if cols > 3 || len(rest) == 0 || rest[0] != '#' {
		return false
	}
	k := 0
	for k < len(rest) && rest[k] == '#' {
		k++
	}
	return k >= 1 && k <= 6 && (k == len(rest) || rest[k] == ' ' || rest[k] == '\t')
}

func lineHasUnmaskedPipe(text string, start, end int, allMasked []bool) bool {
	for i := start; i < end; i++ {
		if text[i] == '|' && !allMasked[i] {
			return true
		}
	}
	return false
}

func countUnescapedSingleTildePairsWithScan(text string, scan protectedScan) int {
	if !strings.ContainsRune(text, '~') {
		return 0
	}
	n := len(text)
	totalPairs := 0
	paraTildes := 0
	prevBQ := -1
	flush := func() {
		totalPairs += paraTildes / 2
		paraTildes = 0
	}
	pos := 0
	for pos < n {
		lineStart, lineEnd, nextPos := nextLineBounds(text, pos)
		line := text[lineStart:lineEnd]
		if scan.blockMasked[lineStart] || isParagraphBreakLine(line) {
			flush()
			prevBQ = -1
			pos = nextPos
			continue
		}
		bq, off := stripBlockquotePrefix(line, -1)
		if prevBQ >= 0 && bq != prevBQ {
			flush()
		}
		prevBQ = bq
		inner := line[off:]
		cols, contentOff := measureLeadingIndent(inner)
		rest := inner[contentOff:]
		atx := isATXHeading(cols, rest)
		tbreak := cols <= 3 && isThematicBreak(rest)
		_, listStart := matchListMarkerAt(inner, cols, contentOff)
		if tbreak {
			listStart = false
		}
		hasPipe := lineHasUnmaskedPipe(text, lineStart+off, lineEnd, scan.allMasked)
		if atx || tbreak || listStart || hasPipe {
			flush()
		}
		for i := lineStart; i < lineEnd; i++ {
			if scan.allMasked[i] {
				continue
			}
			if hasPipe && text[i] == '|' {
				flush()
				continue
			}
			if text[i] != '~' {
				continue
			}
			if (i == 0 || text[i-1] != '~') && (i+1 == n || text[i+1] != '~') {
				paraTildes++
			}
		}
		if atx || tbreak || hasPipe {
			flush()
		}
		pos = nextPos
	}
	flush()
	return totalPairs
}

func isParagraphBreakLine(line string) bool {
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ', '\t', '\r', '>':
		default:
			return false
		}
	}
	return true
}

// findProtectedSpans returns sorted, non-overlapping [start, end) byte intervals for Markdown
// constructs that must not be mutated during range/punctuation normalization or ratio scanning.
func findProtectedSpans(text string) []byteSpan {
	if text == "" {
		return nil
	}
	return spansFromMask(scanProtected(text).allMasked)
}

func findFencedCodeBlocks(text string) []byteSpan {
	if text == "" {
		return nil
	}
	return scanProtected(text).fenced
}

func countDoubleTildeSpans(text string) int {
	if !strings.Contains(text, "~~") {
		return 0
	}
	return len(scanProtected(text).doubleTilde)
}

func scanProtected(text string) protectedScan {
	n := len(text)
	blockMasked := make([]bool, n)
	allMasked := make([]bool, n)
	if n == 0 {
		return protectedScan{blockMasked: blockMasked, allMasked: allMasked}
	}

	// Pass 1: block-level constructs (fenced code blocks, indented code blocks, reference definitions).
	fenced, refIDs := scanBlockProtected(text, blockMasked)
	copy(allMasked, blockMasked)

	// Pass 2: primary inline constructs in left-to-right precedence order.
	scanPrimaryInlineProtected(text, allMasked, refIDs)

	// Pass 3: email addresses and @mentions outside already-protected spans.
	maskMarkdownEmails(text, allMasked)
	for _, sp := range findMentionSpans(text) {
		if sp[0] > 0 && (isASCIIWordByte(text[sp[0]-1]) || text[sp[0]-1] == '@') {
			continue
		}
		if anyMasked(allMasked, sp[0], sp[1]) {
			continue
		}
		markRange(allMasked, sp[0], sp[1])
	}

	// Pass 4: intentional double-tilde strikethrough spans (~~...~~) and inline multi-tilde runs (~~, ~~~+).
	doubleTilde := scanMultiTildeProtected(text, blockMasked, allMasked)

	return protectedScan{
		blockMasked: blockMasked,
		allMasked:   allMasked,
		fenced:      fenced,
		doubleTilde: doubleTilde,
	}
}

func spansFromMask(masked []bool) []byteSpan {
	var spans []byteSpan
	for i := 0; i < len(masked); {
		if !masked[i] {
			i++
			continue
		}
		start := i
		for i < len(masked) && masked[i] {
			i++
		}
		spans = append(spans, byteSpan{start: start, end: i})
	}
	return spans
}

func nextLineBounds(s string, pos int) (lineStart, lineEnd, nextPos int) {
	lineStart = pos
	nl := strings.IndexByte(s[pos:], '\n')
	if nl < 0 {
		lineEnd = len(s)
		nextPos = len(s)
	} else {
		lineEnd = pos + nl
		nextPos = lineEnd + 1
	}
	if lineEnd > lineStart && s[lineEnd-1] == '\r' {
		lineEnd--
	}
	return lineStart, lineEnd, nextPos
}

// stripBlockquotePrefix strips leading CommonMark blockquote markers ('>' preceded by 0..3 spaces
// and followed by at most one optional space). It returns the blockquote depth and byte offset
// into line where the inner content begins.
func stripBlockquotePrefix(line string, maxDepth int) (depth, offset int) {
	i := 0
	for i < len(line) && (maxDepth < 0 || depth < maxDepth) {
		spaces := 0
		j := i
		for j < len(line) && line[j] == ' ' && spaces < 3 {
			spaces++
			j++
		}
		if j < len(line) && line[j] == '>' {
			depth++
			i = j + 1
			if i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			continue
		}
		break
	}
	return depth, i
}

func measureLeadingIndent(s string) (cols, offset int) {
	for offset < len(s) {
		switch s[offset] {
		case ' ':
			cols++
			offset++
		case '\t':
			cols += 4 - (cols % 4)
			offset++
		default:
			return cols, offset
		}
	}
	return cols, offset
}

// matchListMarkerAt reports whether s[offset:] begins an unordered or ordered Markdown list marker
// (and returns the content indentation column relative to line start).
func matchListMarkerAt(s string, baseCols, offset int) (contentCols int, ok bool) {
	if offset >= len(s) {
		return 0, false
	}
	ch := s[offset]
	if ch == '-' || ch == '*' || ch == '+' {
		if offset+1 == len(s) {
			return baseCols + 2, true
		}
		if s[offset+1] == ' ' || s[offset+1] == '\t' {
			afterCols, _ := measureLeadingIndent(s[offset+1:])
			if afterCols >= 5 {
				return baseCols + 2, true
			}
			return baseCols + 1 + afterCols, true
		}
		return 0, false
	}
	if isASCIIDigit(ch) {
		j := offset
		for j < len(s) && isASCIIDigit(s[j]) && j-offset < 9 {
			j++
		}
		if j < len(s) && (s[j] == '.' || s[j] == ')') {
			markerWidth := j - offset + 1
			if j+1 == len(s) {
				return baseCols + markerWidth + 1, true
			}
			if s[j+1] == ' ' || s[j+1] == '\t' {
				afterCols, _ := measureLeadingIndent(s[j+1:])
				if afterCols >= 5 {
					return baseCols + markerWidth + 1, true
				}
				return baseCols + markerWidth + afterCols, true
			}
		}
	}
	return 0, false
}

func isThematicBreak(s string) bool {
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ch {
			count++
		} else if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return count >= 3
}

func scanBlockProtected(s string, blockMasked []bool) ([]byteSpan, map[string]bool) {
	n := len(s)
	var fenced []byteSpan
	refIDs := map[string]bool{}

	inFence := false
	var fenceChar byte
	fenceLen := 0
	fenceBQ := 0
	fenceListCols := 0
	fenceStart := 0

	prevWasBlank := true
	inIndentedCode := false
	prevBQ := 0
	listContentCols := 0
	indentedMaskStart := -1
	indentedLastCodeEnd := -1

	flushIndented := func() {
		if indentedMaskStart >= 0 && indentedLastCodeEnd > indentedMaskStart {
			markRange(blockMasked, indentedMaskStart, indentedLastCodeEnd)
		}
		indentedMaskStart = -1
		indentedLastCodeEnd = -1
		inIndentedCode = false
	}

	pos := 0
	for pos < n {
		lineStart, lineEnd, nextPos := nextLineBounds(s, pos)
		line := s[lineStart:lineEnd]

		if inFence {
			bq, off := stripBlockquotePrefix(line, fenceBQ)
			if bq < fenceBQ {
				// Blockquote container closed; end fence right before this line and re-evaluate it.
				markRange(blockMasked, fenceStart, lineStart)
				fenced = append(fenced, byteSpan{start: fenceStart, end: lineStart})
				inFence = false
				fenceListCols = 0
				prevWasBlank = false
				continue
			}
			inner := line[off:]
			cols, contentOff := measureLeadingIndent(inner)
			rest := inner[contentOff:]
			if contentOff < len(inner) && fenceListCols > 0 && cols < fenceListCols {
				// List item container ended; close fence right before this line and re-evaluate it.
				markRange(blockMasked, fenceStart, lineStart)
				fenced = append(fenced, byteSpan{start: fenceStart, end: lineStart})
				inFence = false
				fenceListCols = 0
				listContentCols = 0
				prevWasBlank = false
				continue
			}
			if cols <= fenceListCols+3 && len(rest) >= fenceLen && rest[0] == fenceChar {
				run := 0
				for run < len(rest) && rest[run] == fenceChar {
					run++
				}
				if run >= fenceLen && strings.Trim(rest[run:], " \t") == "" {
					markRange(blockMasked, fenceStart, nextPos)
					fenced = append(fenced, byteSpan{start: fenceStart, end: nextPos})
					inFence = false
					fenceListCols = 0
					prevWasBlank = false
					pos = nextPos
					continue
				}
			}
			pos = nextPos
			continue
		}

		bq, off := stripBlockquotePrefix(line, -1)
		if bq != prevBQ {
			flushIndented()
			prevWasBlank = true
			listContentCols = 0
			prevBQ = bq
		}
		inner := line[off:]
		cols, contentOff := measureLeadingIndent(inner)
		if contentOff == len(inner) {
			prevWasBlank = true
			pos = nextPos
			continue
		}
		rest := inner[contentOff:]

		// 1. Check indented code block continuation / start (CommonMark §4.4).
		requiredIndent := 4
		if listContentCols > 0 {
			requiredIndent = listContentCols + 4
		}
		if (prevWasBlank || inIndentedCode) && cols >= requiredIndent {
			if !inIndentedCode {
				inIndentedCode = true
				indentedMaskStart = lineStart
			}
			indentedLastCodeEnd = nextPos
			prevWasBlank = false
			pos = nextPos
			continue
		}
		flushIndented()

		// 2. Check fenced code block opening (CommonMark §4.5).
		fenceIndentLimit := 3
		if listContentCols > 0 {
			fenceIndentLimit = listContentCols + 3
		}
		if cols <= fenceIndentLimit && len(rest) >= 3 && (rest[0] == '`' || rest[0] == '~') {
			ch := rest[0]
			run := 0
			for run < len(rest) && rest[run] == ch {
				run++
			}
			info := rest[run:]
			if run >= 3 && (ch != '`' || !strings.ContainsRune(info, '`')) {
				inFence = true
				fenceChar = ch
				fenceLen = run
				fenceBQ = bq
				fenceStart = lineStart
				prevWasBlank = false
				if cols >= listContentCols {
					fenceListCols = listContentCols
				} else {
					fenceListCols = 0
					listContentCols = 0
				}
				pos = nextPos
				continue
			}
		}

		// 3. Check list item marker / update list continuation indentation.
		if cols < listContentCols && listContentCols > 0 {
			listContentCols = 0
		}
		if listContentCols == 0 && cols <= 3 && !isThematicBreak(rest) {
			if lc, ok := matchListMarkerAt(inner, cols, contentOff); ok {
				listContentCols = lc
				prevWasBlank = false
				pos = nextPos
				continue
			}
		} else if listContentCols > 0 && cols >= listContentCols && cols <= listContentCols+3 && !isThematicBreak(rest) {
			if lc, ok := matchListMarkerAt(inner, cols, contentOff); ok {
				listContentCols = lc
				prevWasBlank = false
				pos = nextPos
				continue
			}
		}

		// 4. Check link reference definition [id]: dest (optional title).
		if cols <= 3 && rest[0] == '[' && !anyMasked(blockMasked, lineStart, lineEnd) {
			defStart := lineStart + off + contentOff
			if refEnd, normID, ok := matchLinkRefDef(s, defStart, bq); ok {
				markRange(blockMasked, defStart, refEnd)
				if normID != "" {
					refIDs[normID] = true
				}
				prevWasBlank = false
				pos = refEnd
				continue
			}
		}

		prevWasBlank = false
		pos = nextPos
	}

	flushIndented()
	if inFence {
		markRange(blockMasked, fenceStart, n)
		fenced = append(fenced, byteSpan{start: fenceStart, end: n})
	}
	return fenced, refIDs
}

func normalizeLinkLabel(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(strings.Join(fields, " "))
}

func matchLinkRefDef(s string, start, expectedBQ int) (int, string, bool) {
	n := len(s)
	if start >= n || s[start] != '[' {
		return 0, "", false
	}
	i := start + 1
	labelStart := i
	labelEnd := -1
	for i < n && i-labelStart <= 999 {
		ch := s[i]
		if ch == '\\' && i+1 < n && isASCIIPunct(s[i+1]) {
			i += 2
			continue
		}
		if ch == '[' {
			return 0, "", false
		}
		if ch == '\n' {
			// Single-line ref label avoids accidentally matching across containers.
			return 0, "", false
		}
		if ch == ']' {
			labelEnd = i
			break
		}
		i++
	}
	if labelEnd < 0 {
		return 0, "", false
	}
	normID := normalizeLinkLabel(s[labelStart:labelEnd])
	if normID == "" || labelEnd+1 >= n || s[labelEnd+1] != ':' {
		return 0, "", false
	}
	j := labelEnd + 2
	j = skipHorizontalSpaces(s, j)
	if j < n && (s[j] == '\n' || s[j] == '\r') {
		_, _, nextPos := nextLineBounds(s, j)
		_, lineEnd, _ := nextLineBounds(s, nextPos)
		bq, off := stripBlockquotePrefix(s[nextPos:lineEnd], expectedBQ)
		if bq != expectedBQ {
			return 0, "", false
		}
		j = skipHorizontalSpaces(s, nextPos+off)
	}
	destEnd, ok := scanLinkDestinationBody(s, j, true)
	if !ok || destEnd == j {
		return 0, "", false
	}
	afterDest := skipHorizontalSpaces(s, destEnd)
	if afterDest == n || s[afterDest] == '\n' || s[afterDest] == '\r' {
		_, _, nextPos := nextLineBounds(s, afterDest)
		return nextPos, normID, true
	}
	// Optional title on same line (requires whitespace after destination).
	if afterDest > destEnd {
		if titleEnd, ok := scanLinkTitle(s, afterDest); ok {
			tail := skipHorizontalSpaces(s, titleEnd)
			if tail == n || s[tail] == '\n' || s[tail] == '\r' {
				_, _, nextPos := nextLineBounds(s, tail)
				return nextPos, normID, true
			}
		}
	}
	return 0, "", false
}

func skipHorizontalSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

func scanPrimaryInlineProtected(s string, masked []bool, refIDs map[string]bool) {
	n := len(s)
	var noCloseTickUntil map[int]int
	noCloseCommentUntil := -1
	noCloseSlotLineEnd := -1
	noCloseInlineMathLineEnd := -1
	noCloseDisplayMathUntil := -1
	var noCloseRawUntil map[string]int
	var openBrackets []int

	for i := 0; i < n; {
		if masked[i] {
			openBrackets = openBrackets[:0]
			for i < n && masked[i] {
				i++
			}
			continue
		}
		ch := s[i]
		if ch == '\n' {
			// Reset open-bracket stack on blank lines.
			if i+1 < n {
				_, lineEnd, _ := nextLineBounds(s, i+1)
				if isParagraphBreakLine(s[i+1 : lineEnd]) {
					openBrackets = openBrackets[:0]
				}
			}
			i++
			continue
		}

		// 1. Backslash escapes (\~ and \\ etc.).
		if ch == '\\' {
			if i+1 < n && !masked[i+1] && isASCIIPunct(s[i+1]) {
				markRange(masked, i, i+2)
				i += 2
				continue
			}
			i++
			continue
		}

		// 2. Inline code spans (CommonMark §6.1, exact matching run of n backticks).
		if ch == '`' {
			openStart := i
			ticks := 0
			for i < n && !masked[i] && s[i] == '`' {
				ticks++
				i++
			}
			innerStart := i
			if noCloseTickUntil != nil && innerStart <= noCloseTickUntil[ticks] {
				continue
			}
			found, stopPos := findClosingBackticks(s, innerStart, ticks, masked)
			if found >= 0 {
				closeEnd := found + ticks
				markRange(masked, openStart, closeEnd)
				i = closeEnd
				continue
			}
			if noCloseTickUntil == nil {
				noCloseTickUntil = map[int]int{}
			}
			noCloseTickUntil[ticks] = stopPos
			continue
		}

		// 3. HTML/XML comments, raw-content tags, autolinks, and ordinary tags.
		if ch == '<' {
			if strings.HasPrefix(s[i:], "<!--") && !anyMasked(masked, i, i+4) {
				if i+4 > noCloseCommentUntil {
					end, stopPos := findClosingCommentUnmasked(s, i+4, masked)
					if end >= 0 {
						markRange(masked, i, end)
						i = end
						continue
					}
					noCloseCommentUntil = stopPos
				}
				i += 4
				continue
			}
			if end, ok := scanAngleAutolink(s, i, masked); ok {
				markRange(masked, i, end)
				i = end
				continue
			}
			if end, ok := scanHTMLRawOrTag(s, i, masked, &noCloseRawUntil); ok {
				markRange(masked, i, end)
				i = end
				continue
			}
			i++
			continue
		}

		// 4. Markdown link/image destinations: protect ONLY dest (and defined ref id), NOT label.
		if ch == '[' {
			openBrackets = append(openBrackets, i)
			i++
			continue
		}
		if ch == ']' {
			if len(openBrackets) > 0 {
				if i+1 < n && !masked[i+1] && s[i+1] == '(' {
					if end, ok := scanInlineLinkParens(s, i+1, masked); ok {
						openBrackets = openBrackets[:len(openBrackets)-1]
						markRange(masked, i+1, end)
						i = end
						continue
					}
				} else if i+1 < n && !masked[i+1] && s[i+1] == '[' && len(refIDs) > 0 {
					if end, ok := scanDefinedRefLinkTail(s, i+1, masked, refIDs); ok {
						openBrackets = openBrackets[:len(openBrackets)-1]
						markRange(masked, i+1, end)
						i = end
						continue
					}
				}
				openBrackets = openBrackets[:len(openBrackets)-1]
			}
			i++
			continue
		}

		// 5. Bare HTTP(S) URLs.
		if (ch == 'h' || ch == 'H') && (i == 0 || !isASCIIWordByte(s[i-1])) {
			if end, ok := scanBareHTTPURL(s, i, masked); ok {
				markRange(masked, i, end)
				i = end
				continue
			}
		}

		// 6. Math spans ($$...$$ and conservative single-line $...$).
		if ch == '$' {
			if i+1 < n && !masked[i+1] && s[i+1] == '$' {
				if i+2 > noCloseDisplayMathUntil {
					found, stopPos := findClosingDisplayMath(s, i+2, masked)
					if found >= 0 {
						markRange(masked, i, found+2)
						i = found + 2
						continue
					}
					noCloseDisplayMathUntil = stopPos
				}
				i += 2
				continue
			}
			if i >= noCloseInlineMathLineEnd && canOpenInlineMath(s, i, masked) {
				found, lineEnd := findClosingInlineMath(s, i+1, masked)
				if found >= 0 {
					markRange(masked, i, found+1)
					i = found + 1
					continue
				}
				noCloseInlineMathLineEnd = lineEnd
			}
			i++
			continue
		}

		// 7. Airlock slot placeholders: U+27E6 ... U+27E7.
		if ch == 0xe2 && strings.HasPrefix(s[i:], "\u27e6") {
			if i >= noCloseSlotLineEnd {
				_, lineEnd, _ := nextLineBounds(s, i)
				rel := strings.Index(s[i+3:lineEnd], "\u27e7")
				if rel >= 0 {
					end := i + 3 + rel + 3
					if !anyMasked(masked, i, end) && !strings.Contains(s[i+3:i+3+rel], "\u27e6") {
						markRange(masked, i, end)
						i = end
						continue
					}
				} else {
					noCloseSlotLineEnd = lineEnd
				}
			}
			i += 3
			continue
		}

		i++
	}
}

func findClosingBackticks(s string, from, ticks int, masked []bool) (found, stopPos int) {
	n := len(s)
	for j := from; j < n; {
		if masked[j] {
			return -1, j
		}
		if s[j] == '\n' {
			_, lineEnd, _ := nextLineBounds(s, j+1)
			if j+1 < n && isParagraphBreakLine(s[j+1:lineEnd]) {
				return -1, j
			}
			j++
			continue
		}
		if s[j] == '`' {
			closeStart := j
			ct := 0
			for j < n && !masked[j] && s[j] == '`' {
				ct++
				j++
			}
			if ct == ticks {
				return closeStart, closeStart
			}
			continue
		}
		j++
	}
	return -1, n
}

func scanAngleAutolink(s string, start int, masked []bool) (int, bool) {
	n := len(s)
	if start+3 >= n || s[start] != '<' {
		return 0, false
	}
	j := start + 1
	for j < n && !masked[j] {
		ch := s[j]
		if ch == '>' {
			break
		}
		if ch <= ' ' || ch == '<' || ch == 0x7f {
			return 0, false
		}
		j++
	}
	if j >= n || masked[j] || s[j] != '>' {
		return 0, false
	}
	inner := s[start+1 : j]
	if hasFoldPrefix(inner, "https://") || hasFoldPrefix(inner, "http://") ||
		hasFoldPrefix(inner, "mailto:") || hasFoldPrefix(inner, "ftp://") {
		return j + 1, true
	}
	if at := strings.IndexByte(inner, '@'); at > 0 && at < len(inner)-2 {
		domain := inner[at+1:]
		if !strings.ContainsRune(domain, '@') && strings.ContainsRune(domain, '.') &&
			!strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".") {
			return j + 1, true
		}
	}
	return 0, false
}

var rawHTMLPairedTags = map[string]bool{
	"pre":    true,
	"code":   true,
	"script": true,
	"style":  true,
	"at":     true,
}

func scanHTMLRawOrTag(s string, start int, masked []bool, noCloseRawUntil *map[string]int) (int, bool) {
	n := len(s)
	if start+2 >= n || s[start] != '<' {
		return 0, false
	}
	// Closing tag: </name>
	if s[start+1] == '/' {
		if start+3 >= n || !isASCIILetter(s[start+2]) {
			return 0, false
		}
		j := start + 3
		for j < n && !masked[j] && isHTMLTagNameByte(s[j]) {
			j++
		}
		j = skipHorizontalSpaces(s, j)
		if j < n && !masked[j] && s[j] == '>' {
			return j + 1, true
		}
		return 0, false
	}
	if !isASCIILetter(s[start+1]) {
		return 0, false
	}
	nameStart := start + 1
	j := nameStart + 1
	for j < n && !masked[j] && isHTMLTagNameByte(s[j]) {
		j++
	}
	if j >= n || masked[j] {
		return 0, false
	}
	if s[j] != '>' && s[j] != '/' && !isASCIISpace(s[j]) {
		return 0, false
	}
	tagName := strings.ToLower(s[nameStart:j])
	tagEnd, selfClosing, ok := scanHTMLTagClose(s, j, masked)
	if !ok {
		return 0, false
	}
	if !selfClosing && rawHTMLPairedTags[tagName] {
		if noCloseRawUntil != nil {
			if until, ok := (*noCloseRawUntil)[tagName]; ok && tagEnd <= until {
				return tagEnd, true
			}
		}
		stopOnBlank := tagName == "code" || tagName == "at"
		closeEnd, stopPos := findClosingHTMLTagUnmasked(s, tagEnd, tagName, masked, stopOnBlank)
		if closeEnd >= 0 {
			return closeEnd, true
		}
		if noCloseRawUntil != nil {
			if *noCloseRawUntil == nil {
				*noCloseRawUntil = map[string]int{}
			}
			(*noCloseRawUntil)[tagName] = stopPos
		}
	}
	return tagEnd, true
}

func isHTMLTagNameByte(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b) || b == '-' || b == ':' || b == '_'
}

func isHTMLAttrNameStart(b byte) bool {
	return isASCIILetter(b) || b == '_' || b == ':'
}

func isHTMLAttrNameByte(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b) || b == '_' || b == '.' || b == ':' || b == '-'
}

func isHTMLUnquotedAttrValByte(b byte) bool {
	return b > ' ' && b != '"' && b != '\'' && b != '=' && b != '<' && b != '>' && b != '`'
}

func skipHTMLTagSpace(s string, j int, masked []bool) (int, bool) {
	n := len(s)
	for j < n && !masked[j] {
		ch := s[j]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			j++
			continue
		}
		if ch == '\n' {
			if j+1 < n {
				_, lineEnd, _ := nextLineBounds(s, j+1)
				if isParagraphBreakLine(s[j+1 : lineEnd]) {
					return 0, false
				}
			}
			j++
			continue
		}
		break
	}
	return j, true
}

// scanHTMLTagClose validates CommonMark §6.6 open-tag attribute syntax after the tag name
// so non-HTML comparisons such as "a<b && 8~9 > c" are rejected.
func scanHTMLTagClose(s string, from int, masked []bool) (end int, selfClosing, ok bool) {
	n := len(s)
	j := from
	for j < n && !masked[j] {
		wsStart := j
		var okWS bool
		j, okWS = skipHTMLTagSpace(s, j, masked)
		if !okWS || j >= n || masked[j] {
			return 0, false, false
		}
		if s[j] == '>' {
			return j + 1, false, true
		}
		if s[j] == '/' {
			if j+1 < n && !masked[j+1] && s[j+1] == '>' {
				return j + 2, true, true
			}
			return 0, false, false
		}
		if j == wsStart || !isHTMLAttrNameStart(s[j]) {
			return 0, false, false
		}
		j++
		for j < n && !masked[j] && isHTMLAttrNameByte(s[j]) {
			j++
		}
		afterName := j
		j, okWS = skipHTMLTagSpace(s, j, masked)
		if !okWS || j >= n || masked[j] {
			return 0, false, false
		}
		if s[j] != '=' {
			j = afterName
			continue
		}
		j++
		j, okWS = skipHTMLTagSpace(s, j, masked)
		if !okWS || j >= n || masked[j] {
			return 0, false, false
		}
		if s[j] == '"' || s[j] == '\'' {
			quote := s[j]
			j++
			closed := false
			for j < n && !masked[j] {
				if s[j] == quote {
					j++
					closed = true
					break
				}
				if s[j] == '\n' && j+1 < n {
					_, lineEnd, _ := nextLineBounds(s, j+1)
					if isParagraphBreakLine(s[j+1 : lineEnd]) {
						return 0, false, false
					}
				}
				j++
			}
			if !closed {
				return 0, false, false
			}
			continue
		}
		valStart := j
		for j < n && !masked[j] && isHTMLUnquotedAttrValByte(s[j]) {
			j++
		}
		if j == valStart {
			return 0, false, false
		}
	}
	return 0, false, false
}

func findClosingCommentUnmasked(s string, from int, masked []bool) (closeEnd, stopPos int) {
	n := len(s)
	for j := from; j < n; j++ {
		if masked[j] {
			return -1, j
		}
		if j+2 < n && s[j] == '-' && s[j+1] == '-' && s[j+2] == '>' && !masked[j+1] && !masked[j+2] {
			return j + 3, j + 3
		}
	}
	return -1, n
}

func findClosingHTMLTagUnmasked(s string, from int, lowerName string, masked []bool, stopOnBlank bool) (closeEnd, stopPos int) {
	n := len(s)
	tLen := len(lowerName)
	for i := from; i < n; i++ {
		if masked[i] {
			return -1, i
		}
		if stopOnBlank && s[i] == '\n' && i+1 < n {
			_, lineEnd, _ := nextLineBounds(s, i+1)
			if isParagraphBreakLine(s[i+1 : lineEnd]) {
				return -1, i
			}
		}
		if i+tLen+2 < n && s[i] == '<' && s[i+1] == '/' && hasFoldPrefix(s[i+2:], lowerName) {
			j := skipHorizontalSpaces(s, i+2+tLen)
			if j < n && s[j] == '>' && !anyMasked(masked, i, j+1) {
				return j + 1, j + 1
			}
		}
	}
	return -1, n
}

func findClosingHTMLTag(s string, from int, lowerName string) int {
	n := len(s)
	tLen := len(lowerName)
	for i := from; i+tLen+2 < n; i++ {
		if s[i] != '<' || s[i+1] != '/' {
			continue
		}
		if !hasFoldPrefix(s[i+2:], lowerName) {
			continue
		}
		j := skipHorizontalSpaces(s, i+2+tLen)
		if j < n && s[j] == '>' {
			return j + 1
		}
	}
	return -1
}

func scanInlineLinkParens(s string, openParen int, masked []bool) (int, bool) {
	n := len(s)
	if openParen >= n || s[openParen] != '(' {
		return 0, false
	}
	j := skipOptionalSingleNewlineSpaces(s, openParen+1)
	if j >= n || masked[j] {
		return 0, false
	}
	if s[j] == ')' {
		return j + 1, true
	}
	destEnd, ok := scanLinkDestinationBody(s, j, false)
	if !ok || anyMasked(masked, openParen, destEnd) {
		return 0, false
	}
	afterDest := skipOptionalSingleNewlineSpaces(s, destEnd)
	if afterDest >= n || masked[afterDest] {
		return 0, false
	}
	if s[afterDest] == ')' {
		return afterDest + 1, true
	}
	if afterDest > destEnd {
		if titleEnd, ok := scanLinkTitle(s, afterDest); ok && !anyMasked(masked, afterDest, titleEnd) {
			tail := skipOptionalSingleNewlineSpaces(s, titleEnd)
			if tail < n && !masked[tail] && s[tail] == ')' {
				return tail + 1, true
			}
		}
	}
	return 0, false
}

func skipOptionalSingleNewlineSpaces(s string, i int) int {
	i = skipHorizontalSpaces(s, i)
	if i < len(s) && s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
		i += 2
		return skipHorizontalSpaces(s, i)
	}
	if i < len(s) && s[i] == '\n' {
		i++
		return skipHorizontalSpaces(s, i)
	}
	return i
}

func scanLinkDestinationBody(s string, start int, isRefDef bool) (int, bool) {
	n := len(s)
	if start >= n {
		return 0, false
	}
	if s[start] == '<' {
		for j := start + 1; j < n; j++ {
			ch := s[j]
			if ch == '\\' && j+1 < n && isASCIIPunct(s[j+1]) {
				j++
				continue
			}
			if ch == '\n' || ch == '\r' || ch == '<' {
				return 0, false
			}
			if ch == '>' {
				return j + 1, true
			}
		}
		return 0, false
	}
	depth := 0
	j := start
	for j < n {
		ch := s[j]
		if ch <= ' ' || ch == 0x7f {
			break
		}
		if ch == '\\' && j+1 < n && isASCIIPunct(s[j+1]) {
			j += 2
			continue
		}
		if ch == '(' {
			depth++
			if depth > 32 {
				return 0, false
			}
			j++
			continue
		}
		if ch == ')' {
			if depth == 0 {
				if isRefDef {
					return 0, false
				}
				break
			}
			depth--
			j++
			continue
		}
		j++
	}
	if depth != 0 || j == start {
		return 0, false
	}
	return j, true
}

func scanLinkTitle(s string, start int) (int, bool) {
	n := len(s)
	if start >= n {
		return 0, false
	}
	var closeCh byte
	switch s[start] {
	case '"':
		closeCh = '"'
	case '\'':
		closeCh = '\''
	case '(':
		closeCh = ')'
	default:
		return 0, false
	}
	for j := start + 1; j < n; j++ {
		ch := s[j]
		if ch == '\\' && j+1 < n && isASCIIPunct(s[j+1]) {
			j++
			continue
		}
		if ch == '\n' {
			_, lineEnd, _ := nextLineBounds(s, j+1)
			if j+1 < n && isParagraphBreakLine(s[j+1:lineEnd]) {
				return 0, false
			}
		}
		if closeCh == ')' && ch == '(' {
			return 0, false
		}
		if ch == closeCh {
			return j + 1, true
		}
	}
	return 0, false
}

func scanDefinedRefLinkTail(s string, openBracket int, masked []bool, refIDs map[string]bool) (int, bool) {
	n := len(s)
	j := openBracket + 1
	for j < n && !masked[j] && j-openBracket <= 999 {
		ch := s[j]
		if ch == '\\' && j+1 < n && isASCIIPunct(s[j+1]) {
			j += 2
			continue
		}
		if ch == '[' || ch == '\n' {
			return 0, false
		}
		if ch == ']' {
			if refIDs[normalizeLinkLabel(s[openBracket+1:j])] {
				return j + 1, true
			}
			return 0, false
		}
		j++
	}
	return 0, false
}

func scanBareHTTPURL(s string, start int, masked []bool) (int, bool) {
	schemeLen := 0
	if hasFoldPrefix(s[start:], "https://") {
		schemeLen = 8
	} else if hasFoldPrefix(s[start:], "http://") {
		schemeLen = 7
	}
	if schemeLen == 0 {
		return 0, false
	}
	n := len(s)
	j := start + schemeLen
	parenDepth := 0
	for j < n && !masked[j] {
		r, sz := utf8.DecodeRuneInString(s[j:])
		if unicode.IsSpace(r) || r < 0x21 || r >= 0x2000 {
			break
		}
		if r == '<' || r == '>' || r == '"' || r == '\'' || r == '`' || r == '{' || r == '}' || r == '[' || r == ']' || r == '|' || r == '\\' || r == '^' {
			break
		}
		if r == '(' {
			parenDepth++
		} else if r == ')' {
			if parenDepth == 0 {
				break
			}
			parenDepth--
		}
		j += sz
	}
	end := j
	for end > start+schemeLen {
		last := s[end-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
			end--
			continue
		}
		break
	}
	if end <= start+schemeLen {
		return 0, false
	}
	return end, true
}

func canOpenInlineMath(s string, i int, masked []bool) bool {
	if i+1 >= len(s) || masked[i+1] {
		return false
	}
	if i > 0 && isASCIIDigit(s[i-1]) {
		return false
	}
	next := s[i+1]
	if next == '$' || isASCIISpace(next) {
		return false
	}
	return true
}

func findClosingInlineMath(s string, from int, masked []bool) (found, lineEnd int) {
	_, lineEnd, _ = nextLineBounds(s, from)
	for j := from; j < lineEnd; j++ {
		if masked[j] {
			continue
		}
		if s[j] == '\\' && j+1 < lineEnd {
			j++
			continue
		}
		if s[j] == '$' {
			// Pandoc/GFM rule: closing '$' cannot follow whitespace or precede an ASCII digit
			// (prevents matching currency ranges such as "$100~$200").
			if j > from && !isASCIISpace(s[j-1]) && (j+1 >= len(s) || (!isASCIIDigit(s[j+1]) && s[j+1] != '$')) {
				return j, lineEnd
			}
		}
	}
	return -1, lineEnd
}

func findClosingDisplayMath(s string, from int, masked []bool) (found, stopPos int) {
	n := len(s)
	for j := from; j+1 < n; j++ {
		if masked[j] {
			return -1, j
		}
		if s[j] == '\n' {
			_, lineEnd, _ := nextLineBounds(s, j+1)
			if j+1 < n && isParagraphBreakLine(s[j+1:lineEnd]) {
				return -1, j
			}
			continue
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '$' && s[j+1] == '$' && !masked[j+1] {
			return j, j
		}
	}
	return -1, n
}

func maskMarkdownEmails(s string, masked []bool) {
	// Mask RFC 5322 email addresses whose local part contains '~' first (e.g. 1~2@example.com),
	// before maskEmails masks only the suffix after '~'.
	n := len(s)
	for i := 0; i < n; i++ {
		if masked[i] || s[i] != '@' {
			continue
		}
		l := i
		hasTilde := false
		for l > 0 && !masked[l-1] && (isEmailLocalByte(s[l-1]) || s[l-1] == '~') {
			if s[l-1] == '~' {
				hasTilde = true
			}
			l--
		}
		for l < i && s[l] == '~' {
			l++
		}
		if !hasTilde || l == i || s[i-1] == '~' {
			continue
		}
		r := i + 1
		for r < n && !masked[r] && isEmailDomainByte(s[r]) {
			r++
		}
		for r > i+1 && s[r-1] == '.' {
			r--
		}
		domain := s[i+1 : r]
		dot := strings.LastIndexByte(domain, '.')
		if dot < 1 || len(domain)-dot-1 < 2 || strings.Contains(domain, "..") {
			continue
		}
		tld := domain[dot+1:]
		allAlpha := true
		for k := 0; k < len(tld); k++ {
			if !isASCIILetter(tld[k]) {
				allAlpha = false
				break
			}
		}
		if allAlpha {
			markRange(masked, l, r)
			i = r - 1
		}
	}
	maskEmails(s, masked)
}

func scanMultiTildeProtected(s string, blockMasked, allMasked []bool) []byteSpan {
	n := len(s)
	var doubleSpans []byteSpan
	noCloseUntil := -1
	for i := 0; i < n; {
		if allMasked[i] || s[i] != '~' {
			i++
			continue
		}
		runStart := i
		for i < n && !allMasked[i] && s[i] == '~' {
			i++
		}
		run := i - runStart
		if run == 1 {
			continue
		}
		if run >= 3 {
			markRange(allMasked, runStart, i)
			continue
		}
		// run == 2: try to match an intentional closing ~~ in the same paragraph.
		markRange(allMasked, runStart, i)
		if i < n && !isASCIISpace(s[i]) && i > noCloseUntil {
			found, stopPos := findClosingDoubleTilde(s, i, blockMasked, allMasked)
			if found >= 0 {
				closeEnd := found + 2
				markRange(allMasked, runStart, closeEnd)
				doubleSpans = append(doubleSpans, byteSpan{start: runStart, end: closeEnd})
				i = closeEnd
				continue
			}
			noCloseUntil = stopPos
		}
	}
	return doubleSpans
}

func findClosingDoubleTilde(s string, from int, blockMasked, allMasked []bool) (found, stopPos int) {
	n := len(s)
	for j := from; j < n; {
		if blockMasked[j] {
			return -1, j
		}
		if allMasked[j] {
			j++
			continue
		}
		if s[j] == '\n' {
			_, lineEnd, _ := nextLineBounds(s, j+1)
			if j+1 < n && isParagraphBreakLine(s[j+1:lineEnd]) {
				return -1, j
			}
			j++
			continue
		}
		if s[j] == '~' {
			closeStart := j
			for j < n && !allMasked[j] && s[j] == '~' {
				j++
			}
			if j-closeStart == 2 && closeStart > from && !isASCIISpace(s[closeStart-1]) {
				return closeStart, closeStart
			}
			continue
		}
		j++
	}
	return -1, n
}

const (
	endpointNone   uint8 = 0
	endpointNumber uint8 = 1 << iota
	endpointTime
	endpointDate
	endpointWeekdayZH
	endpointWeekdayEN
)

func hasSameLineRangeEndpoints(text string, sepStart, sepEnd int) bool {
	leftEnd := sepStart
	leftSpaced := false
	if leftEnd > 0 && text[leftEnd-1] == ' ' {
		leftEnd--
		leftSpaced = true
	}
	rightStart := sepEnd
	rightSpaced := false
	if rightStart < len(text) && text[rightStart] == ' ' {
		rightStart++
		rightSpaced = true
	}
	if leftSpaced != rightSpaced {
		return false
	}
	if leftEnd <= 0 || rightStart >= len(text) {
		return false
	}
	lk := leftEndpointMask(text, leftEnd)
	if lk == endpointNone {
		return false
	}
	rk := rightEndpointMask(text, rightStart)
	if rk == endpointNone {
		return false
	}
	if lk&rk != 0 {
		return true
	}
	return lk&endpointDate != 0 && rk&endpointNumber != 0
}

// Sorted longest-first within each group so multi-byte units match before single-byte units.
var leftRangeUnits = []string{
	"KiB", "MiB", "GiB", "min",
	"ms", "us", "ns", "KB", "MB", "GB", "TB", "px", "pp",
	"°C", "℃", "°", // i18n-ignore: temperature and degree symbols
	"小时", "分钟", // i18n-ignore: Chinese duration units
	"元", "万", "亿", "人", "个", "条", "次", "天", "秒", "周", "月", "年", // i18n-ignore: Chinese quantity units
	"点", "日", "号", "楼", "层", "级", "折", "倍", "张", "跳", // i18n-ignore: Chinese count and unit suffixes
	"%", "s", "h", "d", "k", "K", "M", "B", "x", "X",
}

var rightRangeASCIIUnits = map[string]bool{
	"KiB": true, "MiB": true, "GiB": true, "min": true,
	"ms": true, "us": true, "ns": true, "KB": true, "MB": true, "GB": true, "TB": true, "px": true, "pp": true,
	"s": true, "h": true, "d": true, "k": true, "K": true, "M": true, "B": true, "x": true, "X": true,
}

var zhWeekdays = []string{
	"星期一", "星期二", "星期三", "星期四", "星期五", "星期六", "星期日", "星期天", // i18n-ignore: Chinese weekday names
	"周一", "周二", "周三", "周四", "周五", "周六", "周日", "周天", // i18n-ignore: Chinese short weekday names
}

var enWeekdays = map[string]bool{
	"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true,
}

func isRangeNumPrefix(b byte) bool {
	return b == 'v' || b == 'V' || b == 'Q' || b == 'P' || b == 'L'
}

func leftEndpointMask(s string, end int) uint8 {
	var m uint8
	if matchLeftZHWeekday(s, end) {
		m |= endpointWeekdayZH
	}
	if matchLeftENWeekday(s, end) {
		m |= endpointWeekdayEN
	}
	if matchLeftTime(s, end) {
		m |= endpointTime
	}
	if matchLeftDate(s, end) {
		m |= endpointDate
	}
	if matchLeftNumber(s, end) {
		m |= endpointNumber
	}
	return m
}

func rightEndpointMask(s string, start int) uint8 {
	var m uint8
	if matchRightZHWeekday(s, start) {
		m |= endpointWeekdayZH
	}
	if matchRightENWeekday(s, start) {
		m |= endpointWeekdayEN
	}
	if matchRightTime(s, start) {
		m |= endpointTime
	}
	if matchRightDate(s, start) {
		m |= endpointDate
	}
	if matchRightNumber(s, start) {
		m |= endpointNumber
	}
	return m
}

func matchLeftZHWeekday(s string, end int) bool {
	for _, wd := range zhWeekdays {
		if strings.HasSuffix(s[:end], wd) {
			return true
		}
	}
	return false
}

func matchRightZHWeekday(s string, start int) bool {
	for _, wd := range zhWeekdays {
		if strings.HasPrefix(s[start:], wd) {
			return true
		}
	}
	return false
}

func matchLeftENWeekday(s string, end int) bool {
	if end < 3 {
		return false
	}
	if !enWeekdays[strings.ToLower(s[end-3:end])] {
		return false
	}
	return end == 3 || !isASCIIWordByte(s[end-4])
}

func matchRightENWeekday(s string, start int) bool {
	if start+3 > len(s) {
		return false
	}
	if !enWeekdays[strings.ToLower(s[start:start+3])] {
		return false
	}
	return start+3 == len(s) || !isASCIIWordByte(s[start+3])
}

func matchLeftTime(s string, end int) bool {
	i := end
	// Seconds (optional) or minutes: must have exact 2 digits.
	if i < 2 || !isASCIIDigit(s[i-1]) || !isASCIIDigit(s[i-2]) {
		return false
	}
	i -= 2
	if i == 0 || s[i-1] != ':' {
		return false
	}
	i--
	// Either HH:MM or HH:MM:SS.
	dEnd := i
	for i > 0 && isASCIIDigit(s[i-1]) {
		i--
	}
	if dEnd-i == 2 && i > 0 && s[i-1] == ':' {
		// Try extending to HH:MM:SS.
		hEnd := i - 1
		hStart := hEnd
		for hStart > 0 && isASCIIDigit(s[hStart-1]) {
			hStart--
		}
		if hEnd-hStart == 1 || hEnd-hStart == 2 {
			i = hStart
		} else {
			return false
		}
	} else if dEnd-i != 1 && dEnd-i != 2 {
		return false
	}
	return i == 0 || (!isASCIIWordByte(s[i-1]) && s[i-1] != ':')
}

func matchRightTime(s string, start int) bool {
	n := len(s)
	i := start
	for i < n && isASCIIDigit(s[i]) {
		i++
	}
	if i-start != 1 && i-start != 2 {
		return false
	}
	if i+2 >= n || s[i] != ':' || !isASCIIDigit(s[i+1]) || !isASCIIDigit(s[i+2]) {
		return false
	}
	i += 3
	if i+2 < n && s[i] == ':' && isASCIIDigit(s[i+1]) && isASCIIDigit(s[i+2]) {
		i += 3
	}
	return i == n || (!isASCIIDigit(s[i]) && s[i] != ':')
}

func isDateSep(b byte) bool {
	return b == '-' || b == '/' || b == '.'
}

func matchLeftDate(s string, end int) bool {
	// CJK date: \d{1,2}月\d{1,2}[日号]?
	if matchLeftCJKDate(s, end) {
		return true
	}
	// Numeric date: \d{4}[-/.]\d{1,2}(?:[-/.]\d{1,2})? or \d{1,2}[-/.]\d{1,2}
	p3End := end
	p3Start := scanDigitsBack(s, p3End)
	p3Len := p3End - p3Start
	if p3Len < 1 || p3Len > 2 || p3Start == 0 || !isDateSep(s[p3Start-1]) {
		return false
	}
	sep := s[p3Start-1]
	p2End := p3Start - 1
	p2Start := scanDigitsBack(s, p2End)
	p2Len := p2End - p2Start
	if p2Len == 4 {
		return isSmallMonth(s[p3Start:p3End]) &&
			(p2Start == 0 || (!isASCIIWordByte(s[p2Start-1]) && !isDateSep(s[p2Start-1])))
	}
	if p2Len < 1 || p2Len > 2 {
		return false
	}
	if p2Start > 0 && s[p2Start-1] == sep {
		p1End := p2Start - 1
		p1Start := scanDigitsBack(s, p1End)
		if p1End-p1Start != 4 {
			return false
		}
		return isSmallMonthDay(s[p2Start:p2End], s[p3Start:p3End]) &&
			(p1Start == 0 || (!isASCIIWordByte(s[p1Start-1]) && !isDateSep(s[p1Start-1])))
	}
	return isSmallMonthDay(s[p2Start:p2End], s[p3Start:p3End]) &&
		(p2Start == 0 || (!isASCIIWordByte(s[p2Start-1]) && !isDateSep(s[p2Start-1])))
}

func matchRightDate(s string, start int) bool {
	if matchRightCJKDate(s, start) {
		return true
	}
	n := len(s)
	p1End := scanDigitsFwd(s, start)
	p1Len := p1End - start
	if p1End >= n || !isDateSep(s[p1End]) {
		return false
	}
	sep := s[p1End]
	p2Start := p1End + 1
	p2End := scanDigitsFwd(s, p2Start)
	p2Len := p2End - p2Start
	if p2Len < 1 || p2Len > 2 {
		return false
	}
	if p1Len == 4 {
		if p2End < n && s[p2End] == sep {
			p3Start := p2End + 1
			p3End := scanDigitsFwd(s, p3Start)
			if p3End-p3Start < 1 || p3End-p3Start > 2 {
				return false
			}
			return isSmallMonthDay(s[p2Start:p2End], s[p3Start:p3End]) &&
				(p3End == n || (!isASCIIWordByte(s[p3End]) && !(isDateSep(s[p3End]) && p3End+1 < n && isASCIIDigit(s[p3End+1]))))
		}
		return isSmallMonth(s[p2Start:p2End]) &&
			(p2End == n || (!isASCIIWordByte(s[p2End]) && !(isDateSep(s[p2End]) && p2End+1 < n && isASCIIDigit(s[p2End+1]))))
	}
	if p1Len == 1 || p1Len == 2 {
		return isSmallMonthDay(s[start:p1End], s[p2Start:p2End]) &&
			(p2End == n || (!isASCIIWordByte(s[p2End]) && !(isDateSep(s[p2End]) && p2End+1 < n && isASCIIDigit(s[p2End+1]))))
	}
	return false
}

func isSmallMonth(a string) bool {
	mv := parseSmallASCIIUint(a)
	return mv >= 1 && mv <= 12
}

func isSmallMonthDay(a, b string) bool {
	mv := parseSmallASCIIUint(a)
	dv := parseSmallASCIIUint(b)
	return mv >= 1 && mv <= 12 && dv >= 1 && dv <= 31
}

func parseSmallASCIIUint(s string) int {
	v := 0
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return -1
		}
		v = v*10 + int(s[i]-'0')
	}
	return v
}

func matchLeftCJKDate(s string, end int) bool {
	i := end
	const zhMonth = "月" // i18n-ignore: Chinese month marker
	const zhDay = "日"   // i18n-ignore: Chinese day marker
	const zhHao = "号"   // i18n-ignore: Chinese day number marker
	if strings.HasSuffix(s[:i], zhDay) {
		i -= len(zhDay)
	} else if strings.HasSuffix(s[:i], zhHao) {
		i -= len(zhHao)
	}
	dStart := scanDigitsBack(s, i)
	if i-dStart < 1 || i-dStart > 2 {
		return false
	}
	if !strings.HasSuffix(s[:dStart], zhMonth) {
		return false
	}
	mEnd := dStart - len(zhMonth)
	mStart := scanDigitsBack(s, mEnd)
	if mEnd-mStart < 1 || mEnd-mStart > 2 {
		return false
	}
	return mStart == 0 || !isASCIIWordByte(s[mStart-1])
}

func matchRightCJKDate(s string, start int) bool {
	const zhMonth = "月" // i18n-ignore: Chinese month marker
	mEnd := scanDigitsFwd(s, start)
	if mEnd-start < 1 || mEnd-start > 2 {
		return false
	}
	if !strings.HasPrefix(s[mEnd:], zhMonth) {
		return false
	}
	dStart := mEnd + len(zhMonth)
	dEnd := scanDigitsFwd(s, dStart)
	if dEnd-dStart < 1 || dEnd-dStart > 2 {
		return false
	}
	return dEnd == len(s) || !isASCIIWordByte(s[dEnd])
}

func scanDigitsBack(s string, end int) int {
	i := end
	for i > 0 && isASCIIDigit(s[i-1]) {
		i--
	}
	return i
}

func scanDigitsFwd(s string, start int) int {
	i := start
	for i < len(s) && isASCIIDigit(s[i]) {
		i++
	}
	return i
}

func matchLeftNumber(s string, end int) bool {
	numEnd := end
	if numEnd > 0 && !isASCIIDigit(s[numEnd-1]) {
		matchedUnit := false
		for _, u := range leftRangeUnits {
			if strings.HasSuffix(s[:numEnd], u) {
				numEnd -= len(u)
				matchedUnit = true
				break
			}
		}
		if !matchedUnit {
			return false
		}
	}
	if numEnd <= 0 || !isASCIIDigit(s[numEnd-1]) {
		return false
	}
	i := scanDigitsBack(s, numEnd)
	// Optional decimal point with digits before it.
	if i > 0 && s[i-1] == '.' {
		if i-1 == 0 || !isASCIIDigit(s[i-2]) {
			return false
		}
		i = scanDigitsBack(s, i-1)
	}
	// Optional thousands-separated 3-digit groups.
	groupLen := numEnd - i
	if strings.ContainsRune(s[i:numEnd], '.') {
		dotIdx := strings.IndexByte(s[i:numEnd], '.')
		groupLen = dotIdx
	}
	for groupLen == 3 && i > 0 && s[i-1] == ',' {
		prevEnd := i - 1
		prevStart := scanDigitsBack(s, prevEnd)
		if prevStart == prevEnd || prevEnd-prevStart > 3 {
			break
		}
		i = prevStart
		groupLen = prevEnd - prevStart
	}
	if i == 0 {
		return true
	}
	prev := s[i-1]
	if isRangeNumPrefix(prev) {
		return i-1 == 0 || !isASCIIWordByte(s[i-2])
	}
	if prev == '-' {
		return i-1 == 0 || !isASCIIWordByte(s[i-2])
	}
	if prev == ':' {
		return i-1 == 0 || !isASCIIDigit(s[i-2])
	}
	return !isASCIIWordByte(prev) && prev != '.'
}

func matchRightNumber(s string, start int) bool {
	n := len(s)
	i := start
	hadSignOrCurr := false
	if i < n && (s[i] == '+' || s[i] == '-') {
		i++
		hadSignOrCurr = true
	}
	if i < n && s[i] == '$' {
		i++
		hadSignOrCurr = true
	} else if strings.HasPrefix(s[i:], "￥") { // i18n-ignore: full-width currency symbol
		i += len("￥") // i18n-ignore: full-width currency symbol
		hadSignOrCurr = true
	} else if strings.HasPrefix(s[i:], "¥") { // i18n-ignore: currency symbol
		i += len("¥") // i18n-ignore: currency symbol
		hadSignOrCurr = true
	}
	if i < n && (s[i] == '+' || s[i] == '-') {
		i++
		hadSignOrCurr = true
	}
	if !hadSignOrCurr && i < n && isRangeNumPrefix(s[i]) {
		i++
	}
	if i >= n || !isASCIIDigit(s[i]) {
		return false
	}
	intEnd := scanDigitsFwd(s, i)
	if intEnd-i <= 3 {
		for intEnd+3 < n && s[intEnd] == ',' && isASCIIDigit(s[intEnd+1]) && isASCIIDigit(s[intEnd+2]) && isASCIIDigit(s[intEnd+3]) &&
			(intEnd+4 == n || !isASCIIDigit(s[intEnd+4])) {
			intEnd += 4
		}
	}
	end := intEnd
	if end < n && s[end] == '.' && end+1 < n && isASCIIDigit(s[end+1]) {
		end = scanDigitsFwd(s, end+1)
	}
	if end == n {
		return true
	}
	next := s[end]
	if (next == '.' || next == ':' || next == '-') && end+1 < n && isASCIIDigit(s[end+1]) {
		return false
	}
	if next == '_' {
		return false
	}
	if isASCIILetter(next) {
		uEnd := end
		for uEnd < n && isASCIILetter(s[uEnd]) {
			uEnd++
		}
		if uEnd < n && (isASCIIDigit(s[uEnd]) || s[uEnd] == '_') {
			return false
		}
		return rightRangeASCIIUnits[s[end:uEnd]]
	}
	return true
}
