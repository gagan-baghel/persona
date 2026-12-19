package codereview

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Deterministic diff-health thresholds and prompt caps.
const (
	LargeDiffAddedLinesThreshold = 300
	LargeDiffFilesAddedThreshold = 5
	DiffHealthMaxHits            = prompts.AgentReviewDiffHealthMaxHits
	DiffHealthMaxDirs            = prompts.AgentReviewDiffHealthMaxDirs

	sourceReadLookbackLines = 5
	sourceReadCallLookahead = 3
)

// DiffHealthHit and DiffHealth alias the prompt DTOs so codereview produces strongly typed diff-health summaries
// without duplicating record structs in the application layer.
type (
	DiffHealthHit = prompts.AgentReviewDiffHealthHit
	DiffHealth    = prompts.AgentReviewDiffHealth
)

var (
	// Quoted source file reference (excluding URLs via post-check) used by the source-text test sniffer.
	quotedSourcePathRe = lazyre.New(`["'\x60][^"'\x60\r\n]*\.(?:go|tsx?|jsx?|mjs|cjs|py|rs|swift|kt|java)["'\x60]`)
	quotedAnyLiteralRe = lazyre.New(`["'\x60][^"'\x60\r\n]*["'\x60]`)

	// File-read calls across Go, JS/TS, Python, and Rust.
	sourceReadCallRe    = lazyre.New(`\b(?:os\.ReadFile|ioutil\.ReadFile|readFileSync|readFile|read_to_string)\s*\(`)
	pythonReadTextRe    = lazyre.New(`\.\s*read_text\s*\(`)
	pythonWriteTextRe   = lazyre.New(`\.\s*write_text\s*\(`)
	pythonOpenCallRe    = lazyre.New(`(?:^|[^A-Za-z0-9_.])(?:(?:io|builtins)\.)?open\s*\(`)
	pythonModeLiteralRe = lazyre.New(`^[rRuUbB]?["'][waxr+bt]*[wax][waxr+bt]*["']$`)

	// Fixture, golden, and temporary-directory markers that indicate legitimate test reads.
	fixtureOrTempRe = lazyre.New(`(?i)(?:^|[^a-z0-9_])(?:testdata|__fixtures__|fixtures?|golden|__snapshots__|snapshots?|tempdir|mkdirtemp|createtemp|mkdtemp|mkdtempsync|namedtemporaryfile|temporarydirectory|tmp_path|tmpdir)(?:[^a-z0-9_]|$)|/tmp/`)
	testWriteFileRe = lazyre.New(`\b(?:os\.WriteFile|ioutil\.WriteFile|writeFileSync|writeFile)\s*\(`)

	// Assignment and top-level function-boundary patterns for bounded local variable tracking inside a hunk.
	assignLHSRe          = lazyre.New(`^\s*(?:(?:var|const|let)\s+)?([A-Za-z_$][A-Za-z0-9_$]*)(?:\s*,\s*[A-Za-z_$][A-Za-z0-9_$]*|\s*:\s*[^=:\r\n]+)?\s*(?::=|=)`)
	identTokenRe         = lazyre.New(`\b[A-Za-z_$][A-Za-z0-9_$]*\b`)
	topLevelFuncHeaderRe = lazyre.New(`^(?:export\s+)?(?:async\s+)?(?:func|function|def)\b`)

	// High-precision empty catch / except matchers for non-test source files.
	emptyCatchSingleRe          = lazyre.New(`(?:^|[};\s])catch\s*(?:\([^)]*\))?\s*\{\s*\}`)
	emptyPromiseCatchSingleRe   = lazyre.New(`\.catch\s*\(\s*(?:async\s+)?(?:\([^)]*\)\s*=>|[A-Za-z_$][A-Za-z0-9_$]*\s*=>|function\s*(?:[A-Za-z_$][A-Za-z0-9_$]*)?\s*\([^)]*\))\s*\{\s*\}\s*\)`)
	emptyCatchOpenRe            = lazyre.New(`(?:^|[};\s])catch\s*(?:\([^)]*\))?\s*\{\s*$`)
	emptyPromiseCatchOpenRe     = lazyre.New(`\.catch\s*\(\s*(?:async\s+)?(?:\([^)]*\)\s*=>|[A-Za-z_$][A-Za-z0-9_$]*\s*=>|function\s*(?:[A-Za-z_$][A-Za-z0-9_$]*)?\s*\([^)]*\))\s*\{\s*$`)
	promiseCatchCloseSameLineRe = lazyre.New(`^\}\s*\)`)
	emptySwiftCatchSingleRe     = lazyre.New(`(?:^|[};\s])catch(?:\s+[^{}]+)?\s*\{\s*\}`)
	emptySwiftCatchOpenRe       = lazyre.New(`(?:^|[};\s])catch(?:\s+[^{}]+)?\s*\{\s*$`)
	pythonExceptPassSingleRe    = lazyre.New(`^\s*except\*?(?:\s+[^:#]+)?\s*:\s*pass\s*$`)
	pythonExceptOpenRe          = lazyre.New(`^\s*except\*?(?:\s+[^:#]+)?\s*:\s*$`)
)

// AnalyzeDiffHealth inspects a GitReview deterministically (pure, zero I/O, zero model calls) and computes scale
// metrics plus high-precision anti-bloat precheck signals over added lines only.
func AnalyzeDiffHealth(r proto.GitReview, omitted int) DiffHealth {
	omitted = max(omitted, 0)
	h := DiffHealth{
		FilesChanged: len(r.Files),
		Omitted:      omitted,
		Truncated:    r.Truncated,
	}
	dirSet := make(map[string]struct{})
	sourceRegexHits := make(map[string]int)
	emptyCatchHits := make(map[string]int)

	for _, f := range r.Files {
		added := max(f.Added, 0)
		deleted := max(f.Deleted, 0)
		h.TotalAdded += added
		h.TotalDeleted += deleted
		if f.Status == "added" || f.Untracked || (f.Status == "" && r.Base.Empty) {
			h.FilesAdded++
		}
		if dir := topLevelDir(f.Path); dir != "" {
			dirSet[dir] = struct{}{}
		}
		testFile := isTestFile(f.Path)
		if testFile {
			h.TestAdded += added
		} else {
			h.CodeAdded += added
		}
		if f.Binary || f.Refused || f.Generated || f.Status == "deleted" || len(f.Hunks) == 0 {
			continue
		}
		safePath := prompts.SanitizeDiffHealthLabel(f.Path)
		if safePath == "" {
			continue
		}
		if testFile {
			if n := countSourceRegexTestHits(f); n > 0 {
				sourceRegexHits[safePath] += n
			}
		} else {
			if n := countEmptyCatchHits(f); n > 0 {
				emptyCatchHits[safePath] += n
			}
		}
	}

	if len(dirSet) > 0 {
		dirs := make([]string, 0, len(dirSet))
		for d := range dirSet {
			dirs = append(dirs, d)
		}
		slices.Sort(dirs)
		h.TopLevelDirsTotal = len(dirs)
		if len(dirs) > DiffHealthMaxDirs {
			dirs = dirs[:DiffHealthMaxDirs]
		}
		h.TopLevelDirs = dirs
	}
	h.LargeDiff = h.TotalAdded >= LargeDiffAddedLinesThreshold ||
		h.FilesAdded >= LargeDiffFilesAddedThreshold ||
		omitted > 0 ||
		r.Truncated
	h.SourceRegexTestHits = topDiffHealthHits(sourceRegexHits, DiffHealthMaxHits)
	h.EmptyCatchHits = topDiffHealthHits(emptyCatchHits, DiffHealthMaxHits)
	return h
}

// PromptDiffHealth analyzes r and returns nil when no walkthrough or precheck signal fired, ensuring zero prompt
// overhead on small clean diffs.
func PromptDiffHealth(r proto.GitReview, omitted int) *prompts.AgentReviewDiffHealth {
	h := AnalyzeDiffHealth(r, omitted)
	if !h.HasSignals() {
		return nil
	}
	return &h
}

func normalizeDiffPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	for {
		p = strings.TrimSpace(p)
		switch {
		case strings.HasPrefix(p, "./"):
			p = p[2:]
		case strings.HasPrefix(p, "../"):
			p = p[3:]
		case strings.HasPrefix(p, "/"):
			p = p[1:]
		case p == "." || p == "..":
			return ""
		default:
			return p
		}
	}
}

func topLevelDir(p string) string {
	n := normalizeDiffPath(p)
	if n == "" {
		return ""
	}
	if dir, _, ok := strings.Cut(n, "/"); ok {
		dir = strings.TrimSpace(dir)
		if dir == "" || dir == ".." {
			return ""
		}
		return prompts.SanitizeDiffHealthLabel(dir)
	}
	return "."
}

func isTestFile(p string) bool {
	n := normalizeDiffPath(p)
	if n == "" {
		return false
	}
	parts := strings.Split(n, "/")
	for _, seg := range parts[:len(parts)-1] {
		switch strings.ToLower(seg) {
		case "__tests__", "tests":
			return true
		}
	}
	base := parts[len(parts)-1]
	lowerBase := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lowerBase, "_test.go"),
		strings.HasSuffix(lowerBase, "_test.rs"),
		strings.HasSuffix(lowerBase, "_test.py"),
		strings.HasPrefix(lowerBase, "test_") && strings.HasSuffix(lowerBase, ".py"),
		strings.HasSuffix(lowerBase, "_spec.rb"),
		strings.HasSuffix(lowerBase, "_test.dart"):
		return true
	}
	for _, ext := range []string{".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(lowerBase, ".test"+ext) || strings.HasSuffix(lowerBase, ".spec"+ext) {
			return true
		}
	}
	for _, suffix := range []string{
		"Test.java", "Tests.java", "IT.java",
		"Test.kt", "Tests.kt",
		"Test.swift", "Tests.swift",
		"Test.cs", "Tests.cs",
	} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func isSourceCodeTestExt(ext string) bool {
	switch ext {
	case ".go", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".py", ".rs", ".java", ".kt", ".kts", ".swift", ".cs":
		return true
	default:
		return false
	}
}

func isAddedLine(line string) (string, bool) {
	if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
		return "", false
	}
	return line[1:], true
}

func isContextLine(line string) (string, bool) {
	if !strings.HasPrefix(line, " ") {
		return "", false
	}
	return line[1:], true
}

func isDeclHeaderLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "func ") ||
		strings.HasPrefix(trimmed, "function ") ||
		strings.HasPrefix(trimmed, "async function ") ||
		strings.HasPrefix(trimmed, "def ")
}

type recentReadLine struct {
	lhs       string
	rawRHS    string
	maskedRHS string
}

func countSourceRegexTestHits(f proto.GitReviewFile) int {
	ext := strings.ToLower(path.Ext(normalizeDiffPath(f.Path)))
	if !isSourceCodeTestExt(ext) {
		return 0
	}
	isPython := ext == ".py"
	hits := 0
	for _, hk := range f.Hunks {
		var recent []recentReadLine
		taintedVars := map[string]bool{}
		inBlockComment := false

		for i := 0; i < len(hk.Lines); i++ {
			body, isAdded := isAddedLine(hk.Lines[i])
			if !isAdded {
				var isCtx bool
				body, isCtx = isContextLine(hk.Lines[i])
				if !isCtx {
					continue
				}
			}
			masked, commentStart := maskCodeLine(body, isPython, &inBlockComment)
			rawCode := body[:commentStart]
			maskedCode := masked[:commentStart]
			trimmedMasked := strings.TrimSpace(maskedCode)
			if trimmedMasked == "" {
				continue
			}
			if topLevelFuncHeaderRe.MatchString(maskedCode) {
				recent = recent[:0]
				clear(taintedVars)
			}

			// Evaluate read calls on added lines BEFORE updating LHS taint on the same line,
			// matching evaluation order (RHS runs before LHS is overwritten).
			if isAdded && !isDeclHeaderLine(trimmedMasked) {
				if rawExpr, maskedExpr, matched := extractReadPathExpr(hk.Lines, i, isPython, rawCode, maskedCode); matched {
					if matchesRepoSourceRead(rawExpr, maskedExpr, recent, taintedVars) {
						hits++
					}
				}
			}

			// Update local temp/fixture taint and bounded recent bindings on both context and added lines.
			if loc := assignLHSRe.FindStringSubmatchIndex(maskedCode); loc != nil && (loc[1] >= len(maskedCode) || maskedCode[loc[1]] != '=') {
				lhs := maskedCode[loc[2]:loc[3]]
				rawRHS := rawCode[loc[1]:]
				maskedRHS := maskedCode[loc[1]:]
				if fixtureOrTempRe.MatchString(rawRHS) || referencesAnyIdent(maskedRHS, taintedVars) {
					taintedVars[lhs] = true
				} else {
					delete(taintedVars, lhs)
				}
				recent = append(recent, recentReadLine{lhs: lhs, rawRHS: rawRHS, maskedRHS: maskedRHS})
				if len(recent) > sourceReadLookbackLines {
					recent = recent[len(recent)-sourceReadLookbackLines:]
				}
			}
			taintWrittenPathVars(rawCode, maskedCode, isPython, taintedVars)
		}
	}
	return hits
}

func taintWrittenPathVars(rawCode, maskedCode string, isPython bool, taintedVars map[string]bool) {
	if isPython {
		if loc := pythonWriteTextRe.FindStringIndex(maskedCode); loc != nil {
			_, maskedRecv := extractDotReceiver(rawCode, maskedCode, loc[0])
			for _, id := range bareValueIdents(maskedRecv) {
				taintedVars[id] = true
			}
		}
	}
	if loc := testWriteFileRe.FindStringIndex(maskedCode); loc != nil {
		start, end := firstCallArgSpan(maskedCode, loc[1])
		if start < end {
			for _, id := range bareValueIdents(maskedCode[start:end]) {
				taintedVars[id] = true
			}
		}
	}
}

func extractReadPathExpr(lines []string, idx int, isPython bool, rawCode, maskedCode string) (rawExpr, maskedExpr string, ok bool) {
	if loc := sourceReadCallRe.FindStringIndex(maskedCode); loc != nil {
		rawCall, maskedCall := gatherCallText(lines, idx, rawCode[loc[0]:], maskedCode[loc[0]:], isPython)
		openIdx := strings.IndexByte(maskedCall, '(')
		if openIdx < 0 {
			return "", "", false
		}
		start, end := firstCallArgSpan(maskedCall, openIdx+1)
		return strings.TrimSpace(rawCall[start:end]), strings.TrimSpace(maskedCall[start:end]), true
	}
	if isPython {
		if loc := pythonReadTextRe.FindStringIndex(maskedCode); loc != nil {
			rawRecv, maskedRecv := extractDotReceiver(rawCode, maskedCode, loc[0])
			return rawRecv, maskedRecv, rawRecv != ""
		}
		if loc := pythonOpenCallRe.FindStringIndex(maskedCode); loc != nil {
			rawCall, maskedCall := gatherCallText(lines, idx, rawCode[loc[0]:], maskedCode[loc[0]:], true)
			openIdx := strings.IndexByte(maskedCall, '(')
			if openIdx < 0 {
				return "", "", false
			}
			spans := splitCallArgSpans(maskedCall, openIdx+1)
			if len(spans) == 0 || isPythonOpenWriteMode(rawCall, maskedCall, spans) {
				return "", "", false
			}
			return strings.TrimSpace(rawCall[spans[0][0]:spans[0][1]]), strings.TrimSpace(maskedCall[spans[0][0]:spans[0][1]]), true
		}
	}
	return "", "", false
}

func isPythonOpenWriteMode(rawCall, maskedCall string, spans [][2]int) bool {
	if len(spans) >= 2 {
		arg1Raw := strings.TrimSpace(rawCall[spans[1][0]:spans[1][1]])
		arg1Masked := strings.TrimSpace(maskedCall[spans[1][0]:spans[1][1]])
		if !strings.Contains(arg1Masked, "=") && pythonModeLiteralRe.MatchString(arg1Raw) {
			return true
		}
	}
	for _, sp := range spans[1:] {
		argRaw := rawCall[sp[0]:sp[1]]
		argMasked := maskedCall[sp[0]:sp[1]]
		if eq := strings.IndexByte(argMasked, '='); eq >= 0 {
			if strings.TrimSpace(argMasked[:eq]) == "mode" && pythonModeLiteralRe.MatchString(strings.TrimSpace(argRaw[eq+1:])) {
				return true
			}
		}
	}
	return false
}

func gatherCallText(lines []string, idx int, rawStart, maskedStart string, isPython bool) (string, string) {
	var rawB, maskedB strings.Builder
	rawB.WriteString(rawStart)
	maskedB.WriteString(maskedStart)
	depth := parenDeltaMasked(maskedStart)
	inBlock := false
	for step := 1; depth > 0 && step <= sourceReadCallLookahead && idx+step < len(lines); step++ {
		l := lines[idx+step]
		if strings.HasPrefix(l, "-") || strings.HasPrefix(l, `\`) {
			continue
		}
		nextBody, ok := isAddedLine(l)
		if !ok {
			nextBody, ok = isContextLine(l)
			if !ok {
				break
			}
		}
		nextMasked, nextComment := maskCodeLine(nextBody, isPython, &inBlock)
		rawPart := nextBody[:nextComment]
		maskedPart := nextMasked[:nextComment]
		if strings.TrimSpace(maskedPart) == "" {
			continue
		}
		rawB.WriteByte(' ')
		rawB.WriteString(rawPart)
		maskedB.WriteByte(' ')
		maskedB.WriteString(maskedPart)
		depth += parenDeltaMasked(maskedPart)
	}
	return rawB.String(), maskedB.String()
}

func parenDeltaMasked(masked string) int {
	delta := 0
	for i := 0; i < len(masked); i++ {
		switch masked[i] {
		case '(':
			delta++
		case ')':
			delta--
		}
	}
	return delta
}

func firstCallArgSpan(masked string, start int) (int, int) {
	if start >= len(masked) {
		return start, start
	}
	depth := 0
	for i := start; i < len(masked); i++ {
		switch masked[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return start, i
			}
			depth--
		case ',':
			if depth == 0 {
				return start, i
			}
		}
	}
	return start, len(masked)
}

func splitCallArgSpans(masked string, start int) [][2]int {
	if start >= len(masked) {
		return nil
	}
	var spans [][2]int
	depth := 0
	argStart := start
	for i := start; i < len(masked); i++ {
		switch masked[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				if strings.TrimSpace(masked[argStart:i]) != "" {
					spans = append(spans, [2]int{argStart, i})
				}
				return spans
			}
			depth--
		case ',':
			if depth == 0 {
				spans = append(spans, [2]int{argStart, i})
				argStart = i + 1
			}
		}
	}
	if strings.TrimSpace(masked[argStart:]) != "" {
		spans = append(spans, [2]int{argStart, len(masked)})
	}
	return spans
}

func extractDotReceiver(rawLine, maskedLine string, dotIdx int) (string, string) {
	end := dotIdx
	for end > 0 && isSpaceByte(maskedLine[end-1]) {
		end--
	}
	start := end
	for start > 0 {
		ch := maskedLine[start-1]
		switch {
		case ch == ')' || ch == ']':
			closeCh := ch
			openCh := byte('(')
			if closeCh == ']' {
				openCh = '['
			}
			depth := 1
			j := start - 2
			for j >= 0 && depth > 0 {
				if maskedLine[j] == closeCh {
					depth++
				} else if maskedLine[j] == openCh {
					depth--
				}
				j--
			}
			if depth != 0 {
				return strings.TrimSpace(rawLine[start:end]), strings.TrimSpace(maskedLine[start:end])
			}
			start = j + 1
		case isIdentByte(ch) || ch == '.':
			start--
		default:
			return strings.TrimSpace(rawLine[start:end]), strings.TrimSpace(maskedLine[start:end])
		}
	}
	return strings.TrimSpace(rawLine[start:end]), strings.TrimSpace(maskedLine[start:end])
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func bareValueIdents(masked string) []string {
	var out []string
	for _, loc := range identTokenRe.FindAllStringIndex(masked, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && masked[start-1] == '.' {
			continue
		}
		j := end
		for j < len(masked) && isSpaceByte(masked[j]) {
			j++
		}
		if j < len(masked) && (masked[j] == '(' || masked[j] == '.') {
			continue
		}
		tok := masked[start:end]
		if isIgnoredValueIdent(tok) {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func isIgnoredValueIdent(tok string) bool {
	switch tok {
	case "true", "false", "nil", "null", "undefined", "None", "True", "False",
		"new", "await", "return", "const", "let", "var", "func", "function", "def",
		"with", "as", "in", "if", "else", "for", "__dirname", "__filename":
		return true
	default:
		return false
	}
}

func hasQuotedSourcePath(s string) bool {
	for _, m := range quotedSourcePathRe.FindAllString(s, -1) {
		lower := strings.ToLower(m)
		if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") {
			continue
		}
		return true
	}
	return false
}

func referencesAnyIdent(masked string, set map[string]bool) bool {
	if len(set) == 0 {
		return false
	}
	for _, id := range identTokenRe.FindAllString(masked, -1) {
		if set[id] {
			return true
		}
	}
	return false
}

func matchesRepoSourceRead(rawExpr, maskedExpr string, recent []recentReadLine, taintedVars map[string]bool) bool {
	if rawExpr == "" {
		return false
	}
	if fixtureOrTempRe.MatchString(rawExpr) || referencesAnyIdent(maskedExpr, taintedVars) {
		return false
	}
	if hasQuotedSourcePath(rawExpr) {
		return true
	}
	// If the path expression itself contains a string literal that is not a source path (e.g. "config.json"),
	// do not attribute an unrelated source filename from an earlier line.
	if quotedAnyLiteralRe.MatchString(rawExpr) {
		return false
	}
	exprIdents := make(map[string]bool)
	for _, id := range identTokenRe.FindAllString(maskedExpr, -1) {
		exprIdents[id] = true
	}
	if len(exprIdents) == 0 {
		return false
	}
	seen := make(map[string]bool, len(exprIdents))
	foundSource := false
	for i := len(recent) - 1; i >= 0; i-- {
		r := recent[i]
		if r.lhs == "" || !exprIdents[r.lhs] || seen[r.lhs] {
			continue
		}
		seen[r.lhs] = true
		if fixtureOrTempRe.MatchString(r.rawRHS) || referencesAnyIdent(r.maskedRHS, taintedVars) {
			return false
		}
		if hasQuotedSourcePath(r.rawRHS) {
			foundSource = true
		}
	}
	return foundSource
}

// maskCodeLine returns a same-byte-length copy of s whose string interiors and comments are replaced with spaces,
// preserving 1:1 byte offsets for slicing the original s, plus the starting offset of any trailing line comment.
func maskCodeLine(s string, isPython bool, inBlockComment *bool) (string, int) {
	out := []byte(s)
	commentStart := len(s)
	var quote byte
	var tripleQuote byte
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if tripleQuote != 0 {
			if escaped {
				out[i] = ' '
				escaped = false
				continue
			}
			if ch == '\\' {
				out[i] = ' '
				escaped = true
				continue
			}
			if ch == tripleQuote && i+2 < len(s) && s[i+1] == tripleQuote && s[i+2] == tripleQuote {
				i += 2
				tripleQuote = 0
				continue
			}
			out[i] = ' '
			continue
		}
		if quote != 0 {
			if escaped {
				out[i] = ' '
				escaped = false
				continue
			}
			if ch == '\\' && quote != '`' {
				out[i] = ' '
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			out[i] = ' '
			continue
		}
		if !isPython && *inBlockComment {
			out[i] = ' '
			if ch == '*' && i+1 < len(s) && s[i+1] == '/' {
				out[i+1] = ' '
				i++
				*inBlockComment = false
			}
			continue
		}
		if isPython {
			if ch == '#' {
				commentStart = i
				for j := i; j < len(out); j++ {
					out[j] = ' '
				}
				break
			}
			if (ch == '"' || ch == '\'') && i+2 < len(s) && s[i+1] == ch && s[i+2] == ch {
				tripleQuote = ch
				i += 2
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				continue
			}
			continue
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '/' {
			commentStart = i
			for j := i; j < len(out); j++ {
				out[j] = ' '
			}
			break
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			out[i] = ' '
			out[i+1] = ' '
			i++
			*inBlockComment = true
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			quote = ch
		}
	}
	return string(out), commentStart
}

func emptyCatchLanguage(filePath string) string {
	switch strings.ToLower(path.Ext(normalizeDiffPath(filePath))) {
	case ".py":
		return "python"
	case ".swift":
		return "swift"
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".java", ".kt", ".kts", ".cs", ".cpp", ".cc", ".cxx", ".hpp", ".h", ".php", ".dart", ".scala":
		return "brace"
	default:
		return ""
	}
}

func countEmptyCatchHits(f proto.GitReviewFile) int {
	lang := emptyCatchLanguage(f.Path)
	if lang == "" {
		return 0
	}
	hits := 0
	for _, hk := range f.Hunks {
		if lang == "python" {
			hits += countPythonEmptyExceptHits(hk.Lines)
		} else {
			hits += countBraceEmptyCatchHits(hk.Lines, lang == "swift")
		}
	}
	return hits
}

func countBraceEmptyCatchHits(lines []string, isSwift bool) int {
	hits := 0
	inBlockComment := false
	for i := 0; i < len(lines); i++ {
		body, isAdded := isAddedLine(lines[i])
		if !isAdded {
			if ctxBody, isCtx := isContextLine(lines[i]); isCtx {
				_, _ = sanitizeBraceLine(ctxBody, &inBlockComment)
			}
			continue
		}
		sanitized, hasLineComment := sanitizeBraceLine(body, &inBlockComment)
		if strings.TrimSpace(sanitized) == "" {
			continue
		}
		if isSwift {
			if emptySwiftCatchSingleRe.MatchString(sanitized) {
				if !hasLineComment {
					hits++
				}
				continue
			}
		} else if emptyCatchSingleRe.MatchString(sanitized) || emptyPromiseCatchSingleRe.MatchString(sanitized) {
			if !hasLineComment {
				hits++
			}
			continue
		}

		isPromiseOpen := !isSwift && emptyPromiseCatchOpenRe.MatchString(sanitized)
		isCatchOpen := false
		if isSwift {
			isCatchOpen = emptySwiftCatchOpenRe.MatchString(sanitized)
		} else if !isPromiseOpen {
			isCatchOpen = emptyCatchOpenRe.MatchString(sanitized)
		}
		if (!isCatchOpen && !isPromiseOpen) || hasLineComment {
			continue
		}
		nextIdx, nextAdded, found := nextEffectiveAddedLineWithIndex(lines, i+1)
		if !found {
			continue
		}
		nextBlock := inBlockComment
		nextSan, nextHasComment := sanitizeBraceLine(nextAdded, &nextBlock)
		if nextHasComment {
			continue
		}
		nextTrim := strings.TrimSpace(nextSan)
		if isPromiseOpen {
			if promiseCatchCloseSameLineRe.MatchString(nextTrim) {
				hits++
			} else if nextTrim == "}" {
				if _, afterAdded, okAfter := nextEffectiveAddedLineWithIndex(lines, nextIdx+1); okAfter {
					afterBlock := nextBlock
					afterSan, afterHasComment := sanitizeBraceLine(afterAdded, &afterBlock)
					if !afterHasComment && strings.HasPrefix(strings.TrimSpace(afterSan), ")") {
						hits++
					}
				}
			}
		} else if nextTrim == "}" || nextTrim == "};" || strings.HasPrefix(nextTrim, "} ") {
			hits++
		}
	}
	return hits
}

func countPythonEmptyExceptHits(lines []string) int {
	hits := 0
	for i := 0; i < len(lines); i++ {
		body, ok := isAddedLine(lines[i])
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(body)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		sanitized := stripStringContents(body, true)
		if pythonExceptPassSingleRe.MatchString(sanitized) {
			hits++
			continue
		}
		if !pythonExceptOpenRe.MatchString(sanitized) {
			continue
		}
		exceptIndent := leadingIndentWidth(body)
		passIdx, passBody, found := nextEffectiveAddedLineWithIndex(lines, i+1)
		if !found {
			continue
		}
		if leadingIndentWidth(passBody) <= exceptIndent {
			continue
		}
		if strings.TrimSpace(stripStringContents(passBody, true)) != "pass" {
			continue
		}
		// Loop past indented # comment lines to verify no executable statement follows pass in the except block.
		hasTrailingStmt := false
		for nextIdx := passIdx + 1; ; {
			foundIdx, afterBody, hasAfter := nextEffectiveNewFileLine(lines, nextIdx)
			if !hasAfter || leadingIndentWidth(afterBody) <= exceptIndent {
				break
			}
			if strings.HasPrefix(strings.TrimSpace(afterBody), "#") {
				nextIdx = foundIdx + 1
				continue
			}
			hasTrailingStmt = true
			break
		}
		if !hasTrailingStmt {
			hits++
		}
	}
	return hits
}

func nextEffectiveAddedLineWithIndex(lines []string, start int) (int, string, bool) {
	for i := start; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "-") || strings.HasPrefix(l, `\`) {
			continue
		}
		if body, ok := isAddedLine(l); ok {
			if strings.TrimSpace(body) == "" {
				continue
			}
			return i, body, true
		}
		// Context line: block body contains pre-existing content (or closes in pre-existing context).
		if strings.HasPrefix(l, " ") && strings.TrimSpace(l[1:]) == "" {
			continue
		}
		return -1, "", false
	}
	return -1, "", false
}

func nextEffectiveNewFileLine(lines []string, start int) (int, string, bool) {
	for i := start; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "-") || strings.HasPrefix(l, `\`) {
			continue
		}
		if body, ok := isAddedLine(l); ok {
			if strings.TrimSpace(body) == "" {
				continue
			}
			return i, body, true
		}
		if body, ok := isContextLine(l); ok {
			if strings.TrimSpace(body) == "" {
				continue
			}
			return i, body, true
		}
	}
	return -1, "", false
}

func leadingIndentWidth(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// sanitizeBraceLine blanks out string literal contents, tracks /* ... */ block comments (preserving delimiters on
// single-line block comments so catch (e) { /* intentional */ } stays non-empty while ignoring apostrophes inside
// block comments and masking multi-line block comment interiors), and strips trailing // comments outside strings.
// hasLineComment reports whether a non-empty trailing // comment appeared on the line.
func sanitizeBraceLine(s string, inBlockComment *bool) (sanitized string, hasLineComment bool) {
	var b strings.Builder
	b.Grow(len(s))
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if ch == quote {
				b.WriteByte(quote)
				quote = 0
			}
			continue
		}
		if *inBlockComment {
			if ch == '*' && i+1 < len(s) && s[i+1] == '/' {
				b.WriteString("*/")
				i++
				*inBlockComment = false
			} else {
				b.WriteByte(' ')
			}
			continue
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '/' {
			hasLineComment = strings.TrimSpace(s[i+2:]) != ""
			break
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			b.WriteString("/*")
			i++
			*inBlockComment = true
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			quote = ch
			b.WriteByte(ch)
			continue
		}
		b.WriteByte(ch)
	}
	return b.String(), hasLineComment
}

func stripStringContents(s string, isPython bool) string {
	var b strings.Builder
	b.Grow(len(s))
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if ch == quote {
				b.WriteByte(quote)
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' || (!isPython && ch == '`') {
			quote = ch
			b.WriteByte(ch)
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func topDiffHealthHits(counts map[string]int, limit int) []DiffHealthHit {
	if len(counts) == 0 || limit <= 0 {
		return nil
	}
	hits := make([]DiffHealthHit, 0, len(counts))
	for p, n := range counts {
		if n > 0 {
			hits = append(hits, DiffHealthHit{Path: p, Count: n})
		}
	}
	slices.SortFunc(hits, func(a, b DiffHealthHit) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return cmp.Compare(a.Path, b.Path)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
