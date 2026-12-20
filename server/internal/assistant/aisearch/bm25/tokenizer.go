// Package bm25 implements Okapi BM25F multi-field lexical ranking and retrieval
// evaluation helpers for Persona session search.
//
//persona:layer library
package bm25

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const maxFoldedQueryRunes = 512

// Query holds the normalized lexical features extracted from a raw search string.
type Query struct {
	folded             string
	tokens             []string
	prefixEligible     []string
	cjkRuns            []string
	singleCJKRune      []string
	hasSingleWordToken bool
	needLeftBoundary   bool
	needRightBoundary  bool
	expanded           []string
}

// Folded returns the NFKC-normalized, lowercased, trimmed query string.
func (q Query) Folded() string { return q.folded }

// Tokens returns a copy of the deduplicated primary query tokens.
func (q Query) Tokens() []string { return slices.Clone(q.tokens) }

// Expanded returns a copy of the synonym-expanded tokens for the query.
func (q Query) Expanded() []string { return slices.Clone(q.expanded) }

var enrichStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"this": true, "that": true, "are": true, "was": true, "were": true,
	"you": true, "your": true, "not": true, "but": true, "can": true,
	"all": true, "has": true, "have": true, "had": true, "its": true,
	"our": true, "out": true, "into": true, "about": true, "will": true,
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func nfkcFast(s string) string {
	if isPureASCII(s) {
		return s
	}
	return norm.NFKC.String(s)
}

func truncateRunes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	count := 0
	for idx := range s {
		if count == limit {
			return s[:idx]
		}
		count++
	}
	return s
}

// Fold applies NFKC normalization, lowercasing, and outer whitespace trimming.
func Fold(s string) string {
	return strings.TrimSpace(strings.ToLower(nfkcFast(s)))
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		r == 'ー' || // Japanese prolonged sound mark (U+30FC)
		r == '々' // CJK ideographic iteration mark (U+3005)
}

func isCJKToken(tok string) bool {
	r, _ := utf8.DecodeRuneInString(tok)
	return r != utf8.RuneError && isCJK(r)
}

func isNonCJKWordRune(r rune) bool {
	return (unicode.IsLetter(r) && !isCJK(r)) || unicode.IsDigit(r)
}

func isASCIIAlphaNumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// splitCamel splits an NFKC-normalized word run along genuine camelCase / acronym
// letter boundaries (e.g. "SearchAssistantItems" -> ["Search", "Assistant", "Items"],
// "HTTPServer" -> ["HTTP", "Server"]) while keeping alphanumeric identifiers like
// "k8s", "a2a", "i18n", "http2", and "bm25" intact.
func splitCamel(run []rune) []string {
	if len(run) <= 1 {
		return []string{string(run)}
	}
	var parts []string
	start := 0
	for i := 1; i < len(run); i++ {
		prev := run[i-1]
		cur := run[i]
		split := false
		switch {
		case unicode.IsLower(prev) && unicode.IsUpper(cur):
			split = true
		case unicode.IsUpper(prev) && unicode.IsUpper(cur) && i+1 < len(run) && unicode.IsLower(run[i+1]):
			split = true
		}
		if split {
			parts = append(parts, string(run[start:i]))
			start = i
		}
	}
	parts = append(parts, string(run[start:]))
	return parts
}

type tokenizedField struct {
	folded   string
	tokens   []string
	compound []string // full lowercased camelCase compounds (matched without inflating field length)
	cjkRuns  []string
}

func tokenizeField(raw string, keepSingleWord bool) tokenizedField {
	nfkc := nfkcFast(raw)
	folded := strings.TrimSpace(strings.ToLower(nfkc))
	if folded == "" {
		return tokenizedField{}
	}
	var tokens []string
	var compound []string
	var cjkRuns []string

	var wordRun []rune
	var cjkRun []rune

	flushWord := func() {
		if len(wordRun) == 0 {
			return
		}
		parts := splitCamel(wordRun)
		full := strings.ToLower(string(wordRun))
		if len(parts) > 1 {
			emittedSub := 0
			for _, p := range parts {
				low := strings.ToLower(p)
				if len([]rune(low)) >= 2 || isAllDigits(low) || keepSingleWord {
					tokens = append(tokens, low)
					emittedSub++
				}
			}
			if emittedSub == 0 && (len([]rune(full)) >= 2 || isAllDigits(full) || keepSingleWord) {
				tokens = append(tokens, full)
			} else if len(parts) <= 6 && len([]rune(full)) >= 2 {
				compound = append(compound, full)
			}
		} else if len([]rune(full)) >= 2 || isAllDigits(full) || keepSingleWord {
			tokens = append(tokens, full)
		}
		wordRun = wordRun[:0]
	}

	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		runStr := string(cjkRun)
		cjkRuns = append(cjkRuns, runStr)
		if len(cjkRun) == 1 {
			tokens = append(tokens, runStr)
		} else {
			for i := 0; i < len(cjkRun)-1; i++ {
				tokens = append(tokens, string(cjkRun[i:i+2]))
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range nfkc {
		switch {
		case isCJK(r):
			flushWord()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			wordRun = append(wordRun, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()

	return tokenizedField{
		folded:   folded,
		tokens:   tokens,
		compound: compound,
		cjkRuns:  cjkRuns,
	}
}

// scanField streams normalized tokens from raw directly into emit (avoiding
// per-field token slice allocations during bulk corpus ranking), returning the
// NFKC+lowercased field text and canonical token count.
func scanField(raw string, keepSingleWord bool, emit func(tok string, isCompound bool)) (folded string, dl int) {
	if raw == "" {
		return "", 0
	}
	// Fast path for pure ASCII text: scan byte-by-byte with stack buffers.
	if isPureASCII(raw) {
		folded = strings.TrimSpace(strings.ToLower(raw))
		if folded == "" {
			return "", 0
		}
		var buf [64]byte
		i := 0
		n := len(raw)
		for i < n {
			if !isASCIIAlphaNumByte(raw[i]) {
				i++
				continue
			}
			start := i
			hasCamel := false
			for i < n && isASCIIAlphaNumByte(raw[i]) {
				if i > start {
					p, cur := raw[i-1], raw[i]
					if (p >= 'a' && p <= 'z' && cur >= 'A' && cur <= 'Z') ||
						(p >= 'A' && p <= 'Z' && cur >= 'A' && cur <= 'Z' && i+1 < n && raw[i+1] >= 'a' && raw[i+1] <= 'z') {
						hasCamel = true
					}
				}
				i++
			}
			seg := raw[start:i]
			if !hasCamel {
				if len(seg) >= 2 || isAllDigits(seg) || keepSingleWord {
					var low string
					if len(seg) <= len(buf) {
						allLow := true
						for k := 0; k < len(seg); k++ {
							b := seg[k]
							if b >= 'A' && b <= 'Z' {
								b += 'a' - 'A'
								allLow = false
							}
							buf[k] = b
						}
						if allLow {
							low = seg
						} else {
							low = string(buf[:len(seg)])
						}
					} else {
						low = strings.ToLower(seg)
					}
					dl++
					emit(low, false)
				}
				continue
			}
			parts := splitCamel([]rune(seg))
			emittedSub := 0
			for _, p := range parts {
				low := strings.ToLower(p)
				if len(low) >= 2 || isAllDigits(low) || keepSingleWord {
					dl++
					emit(low, false)
					emittedSub++
				}
			}
			full := strings.ToLower(seg)
			if emittedSub == 0 && (len(full) >= 2 || isAllDigits(full) || keepSingleWord) {
				dl++
				emit(full, false)
			} else if len(parts) <= 6 && len(full) >= 2 {
				emit(full, true)
			}
		}
		if dl == 0 {
			dl = 1
		}
		return folded, dl
	}

	// General Unicode / CJK path.
	tf := tokenizeField(raw, keepSingleWord)
	if tf.folded == "" {
		return "", 0
	}
	for _, tok := range tf.tokens {
		dl++
		emit(tok, false)
	}
	for _, comp := range tf.compound {
		emit(comp, true)
	}
	if dl == 0 {
		dl = 1
	}
	return tf.folded, dl
}

// Tokenize extracts normalized whole-word and CJK bigram tokens from text.
func Tokenize(text string) []string {
	return tokenizeField(text, false).tokens
}

// ExtractQuery parses a raw query string into deduplicated BM25F terms,
// prefix-eligible tokens (>=4 runes non-CJK), contiguous CJK runs, and
// token-boundary-aware synonym expansions.
func ExtractQuery(raw string, synonymGroups [][]string) Query {
	boundedRaw := truncateRunes(nfkcFast(raw), maxFoldedQueryRunes)
	tf := tokenizeField(boundedRaw, false)
	if tf.folded == "" {
		return Query{}
	}
	hasSingleWord := false
	if len(tf.tokens) == 0 {
		tf = tokenizeField(boundedRaw, true)
		for _, tok := range tf.tokens {
			if !isCJKToken(tok) && len([]rune(tok)) == 1 {
				hasSingleWord = true
				break
			}
		}
	}

	seenTok := make(map[string]bool, len(tf.tokens))
	tokens := make([]string, 0, len(tf.tokens))
	var prefixEligible []string
	var singleCJK []string
	for _, tok := range tf.tokens {
		if seenTok[tok] {
			continue
		}
		seenTok[tok] = true
		tokens = append(tokens, tok)
		if isCJKToken(tok) {
			if len([]rune(tok)) == 1 {
				singleCJK = append(singleCJK, tok)
			}
		} else if len([]rune(tok)) >= 4 && !isAllDigits(tok) {
			prefixEligible = append(prefixEligible, tok)
		}
	}

	seenRun := make(map[string]bool, len(tf.cjkRuns))
	var cjkRuns []string
	for _, run := range tf.cjkRuns {
		if len([]rune(run)) >= 3 && !seenRun[run] {
			seenRun[run] = true
			cjkRuns = append(cjkRuns, run)
		}
	}

	// Precompute word-boundary flags once per query (zero per-document rune allocations).
	firstRune, _ := utf8.DecodeRuneInString(tf.folded)
	lastRune, _ := utf8.DecodeLastRuneInString(tf.folded)
	needLeft := firstRune != utf8.RuneError && isNonCJKWordRune(firstRune)
	needRight := lastRune != utf8.RuneError && isNonCJKWordRune(lastRune)

	// Expand synonyms only on whole token matches for Latin/ASCII terms (avoiding
	// false hits like "im" matching inside "limit" or "time") and substring matches
	// for CJK synonym entries.
	seenExp := make(map[string]bool)
	var expanded []string
	for _, group := range synonymGroups {
		matched := false
		for _, w := range group {
			fw := Fold(w)
			if fw == "" {
				continue
			}
			if isCJKToken(fw) {
				if strings.Contains(tf.folded, fw) {
					matched = true
					break
				}
			} else if seenTok[fw] {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, w := range group {
			for _, et := range Tokenize(w) {
				if !seenTok[et] && !seenExp[et] {
					seenExp[et] = true
					expanded = append(expanded, et)
				}
			}
		}
	}

	return Query{
		folded:             tf.folded,
		tokens:             tokens,
		prefixEligible:     prefixEligible,
		cjkRuns:            cjkRuns,
		singleCJKRune:      singleCJK,
		hasSingleWordToken: hasSingleWord,
		needLeftBoundary:   needLeft,
		needRightBoundary:  needRight,
		expanded:           expanded,
	}
}

// EnrichTerms selects up to maxTerms high-signal folded substrings from raw for
// multi-term OR transcript lookup when strict-AND matching yields too few hits.
// Longer Latin/numeric identifiers and non-overlapping CJK bigrams are prioritized
// ahead of short tokens so discriminative terms are never crowded out.
func EnrichTerms(raw string, maxTerms int) []string {
	if maxTerms <= 0 {
		return nil
	}
	tf := tokenizeField(truncateRunes(nfkcFast(raw), maxFoldedQueryRunes), false)
	if tf.folded == "" {
		return nil
	}

	type scoredTerm struct {
		term     string
		priority int
		order    int
	}
	seen := make(map[string]bool)
	var pool []scoredTerm
	add := func(term string, priority int) {
		term = strings.TrimSpace(term)
		if term == "" || seen[term] {
			return
		}
		seen[term] = true
		pool = append(pool, scoredTerm{term: term, priority: priority, order: len(pool)})
	}

	// 1. Collect non-CJK tokens from the query, filtering English stopwords when other terms exist.
	var latin []string
	for _, tok := range tf.tokens {
		if isCJKToken(tok) {
			continue
		}
		latin = append(latin, tok)
	}
	hasNonStopLatin := false
	for _, tok := range latin {
		if !enrichStopwords[tok] {
			hasNonStopLatin = true
			break
		}
	}
	for _, tok := range latin {
		if hasNonStopLatin && enrichStopwords[tok] {
			continue
		}
		rlen := len([]rune(tok))
		switch {
		case isAllDigits(tok) && rlen >= 3:
			add(tok, 100+rlen)
		case rlen >= 4:
			add(tok, 80+min(rlen, 16))
		case rlen == 3:
			add(tok, 60)
		case rlen >= 2:
			add(tok, 40)
		}
	}

	// 2. Collect CJK runs and non-overlapping bigrams (higher semantic coherence than overlapping cross-word bigrams).
	for _, run := range tf.cjkRuns {
		runes := []rune(run)
		n := len(runes)
		switch {
		case n == 1:
			add(run, 30)
		case n <= 3:
			add(run, 90)
			if n == 3 {
				add(string(runes[0:2]), 70)
				add(string(runes[1:3]), 65)
			}
		default:
			for i := 0; i+1 < n; i += 2 {
				add(string(runes[i:i+2]), 85)
			}
			if n%2 == 1 {
				add(string(runes[n-2:n]), 82)
			}
			if n <= 6 {
				add(run, 75)
			}
			for i := 1; i+1 < n; i += 2 {
				add(string(runes[i:i+2]), 50)
			}
		}
	}

	slices.SortStableFunc(pool, func(a, b scoredTerm) int {
		if a.priority != b.priority {
			return b.priority - a.priority
		}
		return a.order - b.order
	})

	if len(pool) > maxTerms {
		pool = pool[:maxTerms]
	}
	out := make([]string, len(pool))
	for i, item := range pool {
		out[i] = item.term
	}
	return out
}

// HasBoundaryTerm reports whether already-folded haystack contains already-folded term
// under the same word-boundary semantics as BM25F (exact substring for CJK terms,
// non-word boundaries around non-CJK alphanumeric terms, with prefix allowance only
// for >=4-rune non-digit Latin terms).
func HasBoundaryTerm(foldedHaystack, foldedTerm string) bool {
	if foldedHaystack == "" || foldedTerm == "" || len(foldedHaystack) < len(foldedTerm) {
		return false
	}
	first, _ := utf8.DecodeRuneInString(foldedTerm)
	last, _ := utf8.DecodeLastRuneInString(foldedTerm)
	needLeft := first != utf8.RuneError && isNonCJKWordRune(first)
	needRight := last != utf8.RuneError && isNonCJKWordRune(last)
	if hasBoundaryMatch(foldedHaystack, foldedTerm, needLeft, needRight) {
		return true
	}
	// Mirror BM25F's prefix match allowance for >=4-rune non-CJK, non-digit tokens.
	if needLeft && !isAllDigits(foldedTerm) && utf8.RuneCountInString(foldedTerm) >= 4 {
		return hasBoundaryMatch(foldedHaystack, foldedTerm, true, false)
	}
	return false
}

// hasBoundaryMatch reports whether needle occurs inside haystack with optional Unicode
// non-CJK word boundary enforcement on its left and/or right edges.
func hasBoundaryMatch(haystack, needle string, needLeft, needRight bool) bool {
	if haystack == "" || needle == "" || len(haystack) < len(needle) {
		return false
	}
	if !needLeft && !needRight {
		return strings.Contains(haystack, needle)
	}
	for offset := 0; offset <= len(haystack)-len(needle); {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		leftOK := true
		if needLeft && pos > 0 {
			prev, _ := utf8.DecodeLastRuneInString(haystack[:pos])
			leftOK = !isNonCJKWordRune(prev)
		}
		rightOK := true
		end := pos + len(needle)
		if needRight && end < len(haystack) {
			next, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !isNonCJKWordRune(next)
		}
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
	return false
}
