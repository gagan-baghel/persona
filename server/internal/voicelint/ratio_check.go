package voicelint

import (
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// RatioWarning describes a single exact-rational mismatch between a fraction and a threshold
// percentage assertion in the same clause. All fields are anonymous (no surrounding prose is stored).
type RatioWarning struct {
	operator    string
	claimed     string
	actual      string
	numerator   string
	denominator string
}

// Operator returns the normalized comparison operator (">=", ">", "<=", or "<").
func (w RatioWarning) Operator() string { return w.operator }

// Claimed returns the claimed percentage threshold string (without the trailing '%').
func (w RatioWarning) Claimed() string { return w.claimed }

// Actual returns the formatted actual percentage computed from Numerator/Denominator using exact arithmetic.
func (w RatioWarning) Actual() string { return w.actual }

// Numerator returns the exact numerator string of the fraction.
func (w RatioWarning) Numerator() string { return w.numerator }

// Denominator returns the exact denominator string of the fraction.
func (w RatioWarning) Denominator() string { return w.denominator }

// RatioCheckResult holds anonymous counts and mismatches from CheckRatioThresholds.
type RatioCheckResult struct {
	checkedCount int
	warnings     []RatioWarning
}

// CheckedCount returns the number of fraction-to-threshold pairs evaluated.
func (r RatioCheckResult) CheckedCount() int { return r.checkedCount }

// HitCount returns the number of mismatched ratio-threshold assertions.
func (r RatioCheckResult) HitCount() int { return len(r.warnings) }

// Warnings returns a copy of the anonymous mismatch entries.
func (r RatioCheckResult) Warnings() []RatioWarning {
	return slices.Clone(r.warnings)
}

// CheckRatioThresholds runs a standalone, exact-rational (math/big.Rat) self-consistency check
// pairing fractions with threshold percentage assertions in the same clause/table cell outside
// protected Markdown spans. It never mutates the input text.
func CheckRatioThresholds(text string) RatioCheckResult {
	if text == "" || !strings.ContainsRune(text, '/') || !strings.ContainsRune(text, '%') {
		return RatioCheckResult{}
	}
	return checkRatioThresholdsWithScan(text, scanProtected(text))
}

func checkRatioThresholdsWithScan(text string, scan protectedScan) RatioCheckResult {
	if text == "" || !strings.ContainsRune(text, '/') || !strings.ContainsRune(text, '%') {
		return RatioCheckResult{}
	}
	maskedText := replaceProtectedForRatio(text, scan)
	normalized := normalizeThousandsCommas(maskedText)

	var res RatioCheckResult
	for _, line := range strings.Split(normalized, "\n") {
		if !strings.ContainsRune(line, '/') || !strings.ContainsRune(line, '%') {
			continue
		}
		cells := []string{line}
		if strings.ContainsRune(line, '|') {
			cells = strings.Split(line, "|")
		}
		for _, cell := range cells {
			if !strings.ContainsRune(cell, '/') || !strings.ContainsRune(cell, '%') {
				continue
			}
			for _, clause := range clauseSplitRe.Split(cell, -1) {
				if !strings.ContainsRune(clause, '/') || !strings.ContainsRune(clause, '%') {
					continue
				}
				checkRatioClause(clause, &res)
			}
		}
	}
	return res
}

func replaceProtectedForRatio(text string, scan protectedScan) string {
	n := len(text)
	var b strings.Builder
	b.Grow(n)
	for i := 0; i < n; {
		if scan.blockMasked[i] {
			for i < n && scan.blockMasked[i] {
				i++
			}
			b.WriteByte('\n')
			continue
		}
		if scan.allMasked[i] {
			for i < n && scan.allMasked[i] && !scan.blockMasked[i] {
				i++
			}
			b.WriteByte('\x1f')
			continue
		}
		start := i
		for i < n && !scan.allMasked[i] {
			i++
		}
		b.WriteString(text[start:i])
	}
	return b.String()
}

type ratioFraction struct {
	start        int
	end          int
	outerStart   int
	outerEnd     int
	nStr         string
	dStr         string
	nRat         *big.Rat
	dRat         *big.Rat
	intDateShape bool
	hasQuant     bool
	inParens     bool
}

type ratioAssertion struct {
	start      int
	end        int
	op         string
	claimedStr string
	claimedRat *big.Rat
}

type thresholdOpSpec struct {
	token   string
	op      string
	isASCII bool
}

// Sorted strictly longest-first so compound phrases ("不低于", "未达到", "no less than", ">=")
// always take precedence over shorter substrings ("低于", "达到", "达", ">").
var thresholdOpSpecs = []thresholdOpSpec{
	{"no less than", ">=", true},
	{"greater than", ">", true},
	{"no more than", "<=", true},
	{"more than", ">", true},
	{"less than", "<", true},
	{"不低于", ">=", false}, // i18n-ignore: Chinese threshold operator >=
	{"不少于", ">=", false}, // i18n-ignore: Chinese threshold operator >=
	{"不超过", "<=", false}, // i18n-ignore: Chinese threshold operator <=
	{"不高于", "<=", false}, // i18n-ignore: Chinese threshold operator <=
	{"未达到", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"at least", ">=", true},
	{"exceeded", ">", true},
	{"reached", ">=", true},
	{"reaches", ">=", true},
	{"exceeds", ">", true},
	{"at most", "<=", true},
	{"达到", ">=", false}, // i18n-ignore: Chinese threshold operator >=
	{"至少", ">=", false}, // i18n-ignore: Chinese threshold operator >=
	{"超过", ">", false},  // i18n-ignore: Chinese threshold operator >
	{"高于", ">", false},  // i18n-ignore: Chinese threshold operator >
	{"大于", ">", false},  // i18n-ignore: Chinese threshold operator >
	{"突破", ">", false},  // i18n-ignore: Chinese threshold operator >
	{"至多", "<=", false}, // i18n-ignore: Chinese threshold operator <=
	{"最多", "<=", false}, // i18n-ignore: Chinese threshold operator <=
	{"低于", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"小于", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"不足", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"不到", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"未达", "<", false},  // i18n-ignore: Chinese threshold operator <
	{"未超", "<=", false}, // i18n-ignore: Chinese threshold operator <=
	{"meets", ">=", true},
	{"above", ">", true},
	{"below", "<", true},
	{"under", "<", true},
	{"over", ">", true},
	{"met", ">=", true},
	{"达", ">=", false}, // i18n-ignore: Chinese threshold operator >=
	{"超", ">", false},  // i18n-ignore: Chinese threshold operator >
	{"≥", ">=", false}, // i18n-ignore: Unicode greater-than-or-equal operator
	{"≤", "<=", false}, // i18n-ignore: Unicode less-than-or-equal operator
	{">=", ">=", false},
	{"<=", "<=", false},
	{">", ">", false},
	{"<", "<", false},
}

var ratioCJKQuantifiers = []string{
	"条", "个", "次", "例", "台", "人", "项", "起", "张", // i18n-ignore: Chinese sample/count quantifiers
}

var ratioENQuantifiers = map[string]bool{
	"cases": true, "items": true, "passed": true, "runs": true, "prs": true,
}

var ratioDatePrepsCJK = []string{
	"截至", "截止", "于", "在", "自", "从", // i18n-ignore: Chinese date prepositions
}

var ratioDatePrepsEN = []string{
	"as of", "before", "since", "on", "by",
}

var ratioStepPrefixesEN = []string{
	"phase", "stage", "slide", "batch", "shard", "step", "page", "part", "p.",
}

var ratioStepSuffixesCJK = []string{
	"阶段", "步", "页", "轮", // i18n-ignore: Chinese step/page suffixes
}

var ratioModalExclusionsCJK = []string{
	"未曾", "目标", "要求", "需要", "预期", "预计", "计划", "力争", "希望", // i18n-ignore: Chinese goal/hypothetical markers
	"如果", "才能", "接近", "左右", "大约", // i18n-ignore: Chinese hypothetical/approximate markers
	"未", "没", "不", "非", "需", "若", "以", "约", "近", // i18n-ignore: Chinese negation/goal/approximate markers
}

var ratioNonGoalYiCompounds = []string{
	"以上", "以下", "以来", "以后", "以前", "所以", "可以", // i18n-ignore: non-goal Chinese compounds containing U+4EE5
}

const maxRatioDigits = 64

var ratioModalExclusionsEN = []string{
	"threshold", "to reach", "shouldn't", "shouldn’t", "wouldn't", "wouldn’t", // i18n-ignore: ratio modal exclusions
	"couldn't", "couldn’t", "doesn't", "doesn’t", "expected", "require", // i18n-ignore: ratio modal exclusions
	"haven't", "haven’t", "weren't", "weren’t", "should", "target", "approx", // i18n-ignore: ratio modal exclusions
	"nearly", "almost", "around", "cannot", "didn't", "didn’t", "wasn't", "wasn’t", // i18n-ignore: ratio modal exclusions
	"aren't", "aren’t", "hasn't", "hasn’t", "hadn't", "hadn’t", "never", "about", // i18n-ignore: ratio modal exclusions
	"isn't", "isn’t", "can't", "can’t", "won't", "won’t", "don't", "don’t", // i18n-ignore: ratio modal exclusions
	"goal", "must", "plan", "not", "aim", "slo", "sla", "kpi", "if",
}

func checkRatioClause(clause string, res *RatioCheckResult) {
	asserts := extractRatioAssertions(clause)
	if len(asserts) == 0 {
		return
	}
	rawFracs := extractRatioFractions(clause)
	if len(rawFracs) == 0 {
		return
	}

	// Keep date-shaped integers only when they carry a quantifier or sit in parens directly adjacent to an assertion.
	fracs := rawFracs[:0]
	for _, f := range rawFracs {
		if f.intDateShape && !f.hasQuant && !isParenAdjacentToAny(clause, f, asserts) {
			continue
		}
		fracs = append(fracs, f)
	}
	if len(fracs) == 0 {
		return
	}

	hundred := big.NewRat(100, 1)
	for ai, a := range asserts {
		chosen, ok := pairFractionForAssertion(clause, fracs, asserts, ai, hundred)
		if !ok {
			continue
		}
		res.checkedCount++
		actual := new(big.Rat).Mul(chosen.nRat, hundred)
		actual.Quo(actual, chosen.dRat)
		cmp := actual.Cmp(a.claimedRat)
		satisfied := false
		switch a.op {
		case ">=":
			satisfied = cmp >= 0
		case ">":
			satisfied = cmp > 0
		case "<=":
			satisfied = cmp <= 0
		case "<":
			satisfied = cmp < 0
		}
		if !satisfied {
			res.warnings = append(res.warnings, RatioWarning{
				operator:    a.op,
				claimed:     a.claimedStr,
				actual:      formatActualPercent(actual, a.claimedRat),
				numerator:   chosen.nStr,
				denominator: chosen.dStr,
			})
		}
	}
}

func isParenAdjacentTo(clause string, f ratioFraction, a ratioAssertion) bool {
	if !f.inParens {
		return false
	}
	var gap string
	if a.end <= f.outerStart {
		gap = clause[a.end:f.outerStart]
	} else if f.outerEnd <= a.start {
		gap = clause[f.outerEnd:a.start]
	} else {
		return false
	}
	trimmed := strings.TrimSpace(gap)
	return trimmed == "" && utf8.RuneCountInString(gap) <= 2
}

func isParenAdjacentToAny(clause string, f ratioFraction, asserts []ratioAssertion) bool {
	for _, a := range asserts {
		if isParenAdjacentTo(clause, f, a) {
			return true
		}
	}
	return false
}

func hasInterveningAssertion(f ratioFraction, asserts []ratioAssertion, ai int) bool {
	a := asserts[ai]
	lo, hi := f.end, a.start
	if a.end <= f.start {
		lo, hi = a.end, f.start
	}
	for i, other := range asserts {
		if i == ai {
			continue
		}
		if other.start >= lo && other.end <= hi {
			return true
		}
	}
	return false
}

func runeDistanceBetween(clause string, f ratioFraction, a ratioAssertion) int {
	if a.end <= f.start {
		return utf8.RuneCountInString(clause[a.end:f.start])
	}
	if f.end <= a.start {
		return utf8.RuneCountInString(clause[f.end:a.start])
	}
	return 0
}

func pairFractionForAssertion(clause string, fracs []ratioFraction, asserts []ratioAssertion, ai int, hundred *big.Rat) (ratioFraction, bool) {
	a := asserts[ai]
	type cand struct {
		f    ratioFraction
		dist int
		padj bool
	}
	var cands []cand
	for _, f := range fracs {
		if a.claimedRat.Cmp(hundred) <= 0 && f.nRat.Cmp(f.dRat) > 0 {
			continue
		}
		if hasInterveningAssertion(f, asserts, ai) {
			continue
		}
		d := runeDistanceBetween(clause, f, a)
		if d > 60 {
			continue
		}
		cands = append(cands, cand{f: f, dist: d, padj: isParenAdjacentTo(clause, f, a)})
	}
	if len(cands) == 0 {
		return ratioFraction{}, false
	}
	if len(cands) == 1 {
		return cands[0].f, true
	}
	// Multiple candidate fractions: require unambiguous adjacency (prefer FN over FP).
	parenIdx := -1
	for i, c := range cands {
		if c.padj {
			if parenIdx >= 0 {
				return ratioFraction{}, false
			}
			parenIdx = i
		}
	}
	if parenIdx >= 0 {
		return cands[parenIdx].f, true
	}
	slices.SortFunc(cands, func(x, y cand) int {
		return x.dist - y.dist
	})
	if cands[0].dist <= 2 && cands[1].dist >= 12 {
		return cands[0].f, true
	}
	return ratioFraction{}, false
}

func extractRatioFractions(clause string) []ratioFraction {
	n := len(clause)
	var out []ratioFraction
	for i := 0; i < n; i++ {
		if clause[i] != '/' {
			continue
		}
		nEnd := i
		if nEnd > 0 && clause[nEnd-1] == ' ' {
			nEnd--
		}
		dStart := i + 1
		if dStart < n && clause[dStart] == ' ' {
			dStart++
		}
		if nEnd == 0 || dStart >= n || !isASCIIDigit(clause[nEnd-1]) || !isASCIIDigit(clause[dStart]) {
			continue
		}
		nStart := scanDecimalBack(clause, nEnd)
		dEnd := scanDecimalFwd(clause, dStart)
		if nStart > 0 && isInvalidFractionNeighbor(clause[nStart-1], false) {
			continue
		}
		if dEnd < n && isInvalidFractionNeighbor(clause[dEnd], true) {
			continue
		}
		nStr := clause[nStart:nEnd]
		dStr := clause[dStart:dEnd]
		if len(nStr) > maxRatioDigits || len(dStr) > maxRatioDigits {
			i = dEnd - 1
			continue
		}
		nRat, okN := new(big.Rat).SetString(nStr)
		dRat, okD := new(big.Rat).SetString(dStr)
		if !okN || !okD || dRat.Sign() <= 0 || nRat.Sign() < 0 {
			continue
		}
		if isStepOrPageFraction(clause, nStart, dEnd) {
			continue
		}
		intDateShape, dayMonthShape := classifyDateShape(nStr, dStr)
		hasQuant, quantEnd := matchFractionQuantifier(clause, dEnd)
		inParens, outerStart, outerEnd := detectSurroundingParens(clause, nStart, quantEnd)

		if intDateShape || dayMonthShape {
			if hasImmediateDatePrep(clause[:nStart]) {
				continue
			}
			if !hasQuant && !inParens && hasDatePrepWithin12(clause[:nStart]) {
				continue
			}
		}
		out = append(out, ratioFraction{
			start:        nStart,
			end:          dEnd,
			outerStart:   outerStart,
			outerEnd:     outerEnd,
			nStr:         nStr,
			dStr:         dStr,
			nRat:         nRat,
			dRat:         dRat,
			intDateShape: intDateShape,
			hasQuant:     hasQuant,
			inParens:     inParens,
		})
		i = dEnd - 1
	}
	return out
}

func scanDecimalBack(s string, end int) int {
	i := scanDigitsBack(s, end)
	if i > 1 && s[i-1] == '.' && isASCIIDigit(s[i-2]) {
		i = scanDigitsBack(s, i-1)
	}
	return i
}

func scanDecimalFwd(s string, start int) int {
	i := scanDigitsFwd(s, start)
	if i+1 < len(s) && s[i] == '.' && isASCIIDigit(s[i+1]) {
		i = scanDigitsFwd(s, i+1)
	}
	return i
}

func isInvalidFractionNeighbor(b byte, isRight bool) bool {
	if isASCIILetter(b) || isASCIIDigit(b) {
		return true
	}
	switch b {
	case '/', '_', '.', '-', ':', '\x1f':
		return true
	case '%':
		return isRight
	}
	return false
}

func classifyDateShape(nStr, dStr string) (intDateShape, dayMonthShape bool) {
	if strings.ContainsRune(nStr, '.') || strings.ContainsRune(dStr, '.') {
		return false, false
	}
	if len(nStr) > 4 || len(dStr) > 2 {
		return false, false
	}
	nv, errN := strconv.Atoi(nStr)
	dv, errD := strconv.Atoi(dStr)
	if errN != nil || errD != nil {
		return false, false
	}
	if (nv >= 1 && nv <= 12 && dv >= 1 && dv <= 31) || (nv >= 1900 && nv <= 2099 && dv >= 1 && dv <= 12) {
		intDateShape = true
	}
	if nv >= 1 && nv <= 31 && dv >= 1 && dv <= 12 {
		dayMonthShape = true
	}
	return intDateShape, dayMonthShape
}

func isStepOrPageFraction(clause string, nStart, dEnd int) bool {
	before := strings.TrimRight(clause[:nStart], " \t:#：") // i18n-ignore: separators after step/page label
	if strings.HasSuffix(before, "第") {                    // i18n-ignore: Chinese ordinal prefix
		return true
	}
	lowBefore := strings.ToLower(before)
	for _, kw := range ratioStepPrefixesEN {
		if strings.HasSuffix(lowBefore, kw) {
			idx := len(lowBefore) - len(kw)
			if idx == 0 || !isASCIIWordByte(lowBefore[idx-1]) {
				return true
			}
		}
	}
	after := strings.TrimLeft(clause[dEnd:], " \t")
	for _, suf := range ratioStepSuffixesCJK {
		if strings.HasPrefix(after, suf) {
			return true
		}
	}
	return false
}

func matchFractionQuantifier(clause string, dEnd int) (bool, int) {
	j := skipHorizontalSpaces(clause, dEnd)
	if j >= len(clause) {
		return false, dEnd
	}
	for _, q := range ratioCJKQuantifiers {
		if strings.HasPrefix(clause[j:], q) {
			return true, j + len(q)
		}
	}
	if isASCIILetter(clause[j]) {
		k := j
		for k < len(clause) && isASCIILetter(clause[k]) {
			k++
		}
		if k == len(clause) || !isASCIIWordByte(clause[k]) {
			if ratioENQuantifiers[strings.ToLower(clause[j:k])] {
				return true, k
			}
		}
	}
	return false, dEnd
}

func detectSurroundingParens(clause string, start, end int) (bool, int, int) {
	l := start
	for l > 0 && clause[l-1] == ' ' {
		l--
	}
	r := end
	for r < len(clause) && clause[r] == ' ' {
		r++
	}
	if l > 0 && clause[l-1] == '(' && r < len(clause) && clause[r] == ')' {
		return true, l - 1, r + 1
	}
	const openFull = "（"  // i18n-ignore: full-width opening parenthesis
	const closeFull = "）" // i18n-ignore: full-width closing parenthesis
	if strings.HasSuffix(clause[:l], openFull) && strings.HasPrefix(clause[r:], closeFull) {
		return true, l - len(openFull), r + len(closeFull)
	}
	return false, start, end
}

func hasImmediateDatePrep(before string) bool {
	trimmed := strings.TrimRight(before, " \t:：") // i18n-ignore: separators after date preposition
	if trimmed == "" {
		return false
	}
	for _, p := range ratioDatePrepsCJK {
		if strings.HasSuffix(trimmed, p) {
			return true
		}
	}
	low := strings.ToLower(trimmed)
	for _, p := range ratioDatePrepsEN {
		if strings.HasSuffix(low, p) {
			idx := len(low) - len(p)
			if idx == 0 || !isASCIIWordByte(low[idx-1]) {
				return true
			}
		}
	}
	return false
}

func hasDatePrepWithin12(before string) bool {
	win := tailRunes(before, 12)
	for _, p := range ratioDatePrepsCJK {
		if strings.Contains(win, p) {
			return true
		}
	}
	low := strings.ToLower(win)
	for _, p := range ratioDatePrepsEN {
		if containsASCIIPhrase(low, p) {
			return true
		}
	}
	return false
}

func extractRatioAssertions(clause string) []ratioAssertion {
	n := len(clause)
	var out []ratioAssertion
	for i := 0; i < n; {
		matchedSpec := false
		for _, spec := range thresholdOpSpecs {
			tLen := len(spec.token)
			if i+tLen > n {
				continue
			}
			if spec.isASCII {
				if !hasFoldPrefix(clause[i:], spec.token) {
					continue
				}
				if i > 0 && isASCIIWordByte(clause[i-1]) {
					continue
				}
				if i+tLen < n && isASCIIWordByte(clause[i+tLen]) {
					continue
				}
			} else if !strings.HasPrefix(clause[i:], spec.token) {
				continue
			}
			afterOp := i + tLen
			// Avoid matching single '>' or '<' inside '>=' / '<=' / '->' / '<-' / '>>' / '<<'.
			if (spec.token == ">" || spec.token == "<") &&
				((i > 0 && (clause[i-1] == '-' || clause[i-1] == '=' || clause[i-1] == '>' || clause[i-1] == '<')) ||
					(afterOp < n && (clause[afterOp] == '=' || clause[afterOp] == '>' || clause[afterOp] == '<' || clause[afterOp] == '-'))) {
				continue
			}
			// ASCII alphabetic operators require at least one horizontal space before the percentage.
			j := afterOp
			spaces := 0
			for j < n && isHorizontalSpace(clause[j]) && spaces < 4 {
				j++
				spaces++
			}
			if spec.isASCII && spaces == 0 {
				continue
			}
			if j >= n || !isASCIIDigit(clause[j]) {
				continue
			}
			numStart := j
			numEnd := scanDecimalFwd(clause, numStart)
			pctPos := numEnd
			if pctPos < n && clause[pctPos] == ' ' {
				pctPos++
			}
			if pctPos >= n || clause[pctPos] != '%' {
				continue
			}
			assertEnd := pctPos + 1
			// Skip approximate trailing "左右" (e.g. "达95%左右").
			tailAfter := strings.TrimLeft(clause[assertEnd:], " \t")
			if strings.HasPrefix(tailAfter, "左右") { // i18n-ignore: Chinese approximate suffix
				i = assertEnd
				matchedSpec = true
				break
			}
			// Check negation / goal / hypothetical / approximate markers strictly before opStart.
			if !hasModalExclusionBefore(clause[:i]) {
				claimedStr := clause[numStart:numEnd]
				if len(claimedStr) <= maxRatioDigits {
					if claimedRat, ok := new(big.Rat).SetString(claimedStr); ok && claimedRat.Sign() >= 0 {
						out = append(out, ratioAssertion{
							start:      i,
							end:        assertEnd,
							op:         spec.op,
							claimedStr: claimedStr,
							claimedRat: claimedRat,
						})
					}
				}
			}
			i = assertEnd
			matchedSpec = true
			break
		}
		if matchedSpec {
			continue
		}
		_, sz := utf8.DecodeRuneInString(clause[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
	}
	return out
}

func hasModalExclusionBefore(before string) bool {
	if before == "" {
		return false
	}
	win := tailRunes(before, 12)
	if strings.ContainsRune(win, '~') {
		return true
	}
	masked := maskLexicalNonNeg(win)
	for _, comp := range ratioNonGoalYiCompounds {
		if strings.Contains(masked, comp) {
			masked = strings.ReplaceAll(masked, comp, strings.Repeat(" ", len(comp)))
		}
	}
	for _, kw := range ratioModalExclusionsCJK {
		if strings.Contains(masked, kw) {
			return true
		}
	}
	low := strings.ToLower(win)
	for _, kw := range ratioModalExclusionsEN {
		if containsASCIIPhrase(low, kw) {
			return true
		}
	}
	return false
}

func tailRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	count := 0
	for i := len(s); i > 0; {
		_, sz := utf8.DecodeLastRuneInString(s[:i])
		if sz <= 0 {
			break
		}
		i -= sz
		count++
		if count == maxRunes {
			return s[i:]
		}
	}
	return s
}

func containsASCIIPhrase(low, phrase string) bool {
	pLen := len(phrase)
	for off := 0; off+pLen <= len(low); {
		rel := strings.Index(low[off:], phrase)
		if rel < 0 {
			return false
		}
		idx := off + rel
		leftOK := idx == 0 || !isASCIIWordByte(low[idx-1])
		rightOK := idx+pLen == len(low) || !isASCIIWordByte(low[idx+pLen])
		if leftOK && rightOK {
			return true
		}
		off = idx + 1
	}
	return false
}

func formatActualPercent(actual, claimed *big.Rat) string {
	if actual.IsInt() {
		return actual.Num().String()
	}
	claimedTrim := trimDecimalZeros(claimed.FloatString(12))
	for _, prec := range []int{4, 6, 8, 12} {
		formatted := trimDecimalZeros(actual.FloatString(prec))
		if actual.Cmp(claimed) != 0 && formatted == claimedTrim {
			continue
		}
		return formatted
	}
	return actual.RatString()
}

func trimDecimalZeros(s string) string {
	if !strings.ContainsRune(s, '.') {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}
