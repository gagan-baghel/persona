package kb

import (
	"slices"
	"strings"
	"unicode"
)

// CJK-aware query tokenization and paragraph/nearby-line proximity matching for kb_search (#26414).
//
// Whitespace-only splitting (words) keeps exact same-line AND semantics for Find, Matches and the primary
// tier of kb_search. When an exact same-line match returns zero hits, kb_search decomposes mixed CJK/ASCII
// spans, punctuation-separated phrases and unspaced CJK compounds (length >= 3 runes -> overlapping CJK
// bigrams), then tries paragraph/nearby-line proximity AND before falling back to ranked OR.

const (
	// proximityWindow bounds how many consecutive non-empty, non-skipped lines form a proximity block
	// (e.g. a heading + bullets, adjacent bullets, or consecutive messages in one conversation burst).
	proximityWindow = 4
	// relaxedWindowRadius is how many non-empty lines on each side contribute to a relaxed hit's
	// surrounding-context coverage score.
	relaxedWindowRadius = 2
)

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

func isCJKQuerySeparator(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '、', '，', '。', '：', '；', '！', '？', '（', '）', '【', '】', '「', '」', '『', '』', '《', '》', '·', '—', '～', '\u3000':
		return true
	}
	return false
}

// scriptTokens splits a folded query on whitespace, CJK punctuation, and boundaries between CJK and
// non-CJK scripts (e.g. "iOS卡顿" -> ["ios", "卡顿"], "发布、灰度" -> ["发布", "灰度"]). Pure ASCII
// tokens with hyphens/dots/slashes (e.g. "2026-01-15", "zzz-absent-one") stay intact.
func scriptTokens(query string) []string {
	folded := fold(query)
	var out []string
	var cur strings.Builder
	curKind := 0 // 0=none, 1=cjk, 2=other
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		cur.Reset()
		curKind = 0
		if !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	for _, r := range folded {
		if isCJKQuerySeparator(r) {
			flush()
			continue
		}
		kind := 2
		if isCJKRune(r) {
			kind = 1
		}
		if curKind != 0 && curKind != kind {
			flush()
		}
		cur.WriteRune(r)
		curKind = kind
	}
	flush()
	return out
}

func isAllCJK(s string) bool {
	hasAny := false
	for _, r := range s {
		hasAny = true
		if !isCJKRune(r) {
			return false
		}
	}
	return hasAny
}

// expandCJKTerms expands any pure CJK token of 3 or more runes into overlapping 2-rune bigrams
// (e.g. "知识库检索" -> ["知识", "识库", "库检", "检索"]), while keeping 1-2 rune CJK tokens and
// non-CJK tokens intact. Deduplicated in order.
func expandCJKTerms(tokens []string) []string {
	var out []string
	add := func(t string) {
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	for _, tok := range tokens {
		if isAllCJK(tok) {
			rs := []rune(tok)
			if len(rs) >= 3 {
				for i := 0; i+1 < len(rs); i++ {
					add(string(rs[i : i+2]))
				}
				continue
			}
		}
		add(tok)
	}
	return out
}

// cjkAnchorTerms returns non-overlapping 2-rune boundary anchors for a single unspaced CJK compound
// of 4+ runes (e.g. "知识库检索" -> ["知识", "检索"], "性能瓶颈" -> ["性能", "瓶颈"]), so exact-phrase
// misses can try same-line/paragraph proximity AND before degrading to loose bigram OR.
func cjkAnchorTerms(tokens []string) []string {
	if len(tokens) != 1 || !isAllCJK(tokens[0]) {
		return nil
	}
	rs := []rune(tokens[0])
	if len(rs) < 4 {
		return nil
	}
	first := string(rs[:2])
	last := string(rs[len(rs)-2:])
	if first == last {
		return nil
	}
	return []string{first, last}
}

type scannedLine struct {
	trimmed string
	folded  string
}

// nonEmptyLines collects trimmed, non-empty, non-skipped lines of t along with their folded text.
func nonEmptyLines(t *findText, skips []func(line string) bool) []scannedLine {
	rawLines := strings.Split(t.raw, "\n")
	lines := make([]scannedLine, 0, len(rawLines))
	for _, l := range rawLines {
		tr := strings.TrimSpace(l)
		if tr == "" || lineSkipped(l, skips) {
			continue
		}
		fl := tr
		if !t.same {
			fl = fold(tr)
		}
		lines = append(lines, scannedLine{trimmed: tr, folded: fl})
	}
	return lines
}

// proximitySnippets finds minimal windows of at most proximityWindow consecutive non-empty lines that
// together contain every term in terms. Each matching window yields one compact snippet combining the
// contributing lines (" | "), clipped to 300 runes.
func proximitySnippets(t *findText, terms []string, skips []func(line string) bool, maxHits int) []string {
	if len(terms) < 2 || maxHits <= 0 {
		return nil
	}
	lines := nonEmptyLines(t, skips)
	if len(lines) < 2 {
		return nil
	}
	lineHits := make([][]int, len(lines))
	for i, ln := range lines {
		for ti, term := range terms {
			if strings.Contains(ln.folded, term) {
				lineHits[i] = append(lineHits[i], ti)
			}
		}
	}

	var out []string
	counts := make([]int, len(terms))
	covered := 0
	start := 0

	addLine := func(idx int) {
		for _, ti := range lineHits[idx] {
			if counts[ti] == 0 {
				covered++
			}
			counts[ti]++
		}
	}
	removeLine := func(idx int) {
		for _, ti := range lineHits[idx] {
			counts[ti]--
			if counts[ti] == 0 {
				covered--
			}
		}
	}

	for end := range lines {
		addLine(end)
		for end-start+1 > proximityWindow {
			removeLine(start)
			start++
		}
		if covered < len(terms) {
			continue
		}
		// Tighten the left edge to the minimal covering span inside the window.
		for start < end {
			canDrop := true
			for _, ti := range lineHits[start] {
				if counts[ti] <= 1 {
					canDrop = false
					break
				}
			}
			if !canDrop {
				break
			}
			removeLine(start)
			start++
		}
		// Emit the contributing lines of [start..end].
		var parts []string
		for k := start; k <= end; k++ {
			if len(lineHits[k]) > 0 {
				parts = append(parts, lines[k].trimmed)
			}
		}
		if len(parts) > 0 {
			out = append(out, clip(strings.Join(parts, " | "), 300))
			if len(out) >= maxHits {
				return out
			}
		}
		// Advance past this matched window to avoid emitting overlapping duplicates.
		for start <= end {
			removeLine(start)
			start++
		}
	}
	return out
}

// windowWordHits counts how many distinct terms appear across lines[lo..hi].
func windowWordHits(lines []scannedLine, center int, terms []string) int {
	lo := max(0, center-relaxedWindowRadius)
	hi := min(len(lines)-1, center+relaxedWindowRadius)
	n := 0
	for _, term := range terms {
		for i := lo; i <= hi; i++ {
			if strings.Contains(lines[i].folded, term) {
				n++
				break
			}
		}
	}
	return n
}
