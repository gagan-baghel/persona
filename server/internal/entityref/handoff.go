package entityref

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const minLeakCheckRunes = 4

// HandoffPayload is a two-layer sub-agent handoff separating outcome-oriented human prose
// (human_summary) from structured dual-channel entity references (refs).
//
// Human-facing aggregators read FormatForHumanAggregator so opaque internal keys do not leak
// into briefings, reports, or messages; worker and verification agents read
// FormatForMachineConsumer to retain exact machine identifiers and provenance.
type HandoffPayload struct {
	summary string
	refs    []Ref
}

// NewHandoff validates and builds an immutable HandoffPayload.
// It normalizes surrounding whitespace on humanSummary, validates every Ref, deduplicates
// identical ref aliases, and rejects conflicting duplicate aliases.
func NewHandoff(humanSummary string, refs []Ref) (HandoffPayload, error) {
	summary := normalizeHandoffSummary(humanSummary)
	if summary == "" {
		return HandoffPayload{}, errors.New("entityref: human_summary is required")
	}

	var cloned []Ref
	if len(refs) > 0 {
		cloned = make([]Ref, 0, len(refs))
		byAlias := make(map[string]Ref, len(refs))
		for i, r := range refs {
			if !r.Valid() {
				return HandoffPayload{}, fmt.Errorf("entityref: refs[%d] is invalid", i)
			}
			alias := r.Ref()
			if prev, exists := byAlias[alias]; exists {
				if prev != r {
					return HandoffPayload{}, fmt.Errorf("entityref: conflicting duplicate ref alias %q", alias)
				}
				continue
			}
			byAlias[alias] = r
			cloned = append(cloned, r)
		}
	}

	return HandoffPayload{
		summary: summary,
		refs:    cloned,
	}, nil
}

// Valid reports whether h holds a non-empty summary and only valid refs.
func (h HandoffPayload) Valid() bool {
	if strings.TrimSpace(h.summary) == "" {
		return false
	}
	for _, r := range h.refs {
		if !r.Valid() {
			return false
		}
	}
	return true
}

// HumanSummary returns the normalized human-facing prose summary.
func (h HandoffPayload) HumanSummary() string { return h.summary }

// Refs returns a defensive copy of the structured entity references.
func (h HandoffPayload) Refs() []Ref { return slices.Clone(h.refs) }

// FormatForHumanAggregator renders human_summary followed by a display-first "Links / References:"
// section. When any ref has a display name, URL, or human_reference role, opaque internal_key
// refs lacking both name and URL are omitted; when no ref has a display name, URL, or
// human_reference role, unnamed internal_key refs are listed transparently as
// "unnamed <kind>, id <id>".
func (h HandoffPayload) FormatForHumanAggregator() string {
	if h.summary == "" {
		return ""
	}
	if len(h.refs) == 0 {
		return h.summary
	}

	displayable := make([]Ref, 0, len(h.refs))
	for _, r := range h.refs {
		if r.HasDisplayName() || r.HasDisplayURL() || r.Role().IsHumanReference() {
			displayable = append(displayable, r)
		}
	}
	chosen := displayable
	if len(chosen) == 0 {
		chosen = h.refs
	}

	var b strings.Builder
	b.WriteString(h.summary)
	b.WriteString("\n\nLinks / References:")
	for _, r := range chosen {
		b.WriteString("\n- ")
		b.WriteString(r.ProjectHuman())
	}
	return b.String()
}

// FormatForMachineConsumer renders human_summary together with a deterministic JSON block of
// structured refs so downstream workers and verification agents retain exact machine IDs and
// provenance. If human_summary contains an unclosed code fence, it is closed cleanly first;
// the JSON fence length dynamically exceeds any backtick run in the summary or JSON payload.
func (h HandoffPayload) FormatForMachineConsumer() string {
	if h.summary == "" {
		return ""
	}
	refs := h.refs
	if refs == nil {
		refs = []Ref{}
	}
	raw, err := marshalIndentedNoEscape(refs)
	if err != nil {
		return h.summary
	}
	fenceRun := max(maxBacktickRun(h.summary), maxBacktickRun(string(raw)))
	fence := strings.Repeat("`", max(3, fenceRun+1))

	var b strings.Builder
	b.WriteString(h.summary)
	if ch, n, open := unclosedFence(h.summary); open {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat(string(ch), n))
	}
	b.WriteString("\n\nEntity Refs (JSON):\n")
	b.WriteString(fence)
	b.WriteString("json\n")
	b.Write(raw)
	b.WriteByte('\n')
	b.WriteString(fence)
	return b.String()
}

// ValidateNoInternalKeyLeak scans human_summary (ignoring fenced code blocks and URL spans)
// for any internal_key Ref whose machine.id (length >= 4 runes) appears verbatim as a
// standalone token, with CJK-adjacent boundary awareness. Returns leaked Refs in order, or an
// empty slice when clean.
func (h HandoffPayload) ValidateNoInternalKeyLeak() []Ref {
	if h.summary == "" || len(h.refs) == 0 {
		return nil
	}
	scrubbed := stripURLSpans(stripFencedCodeBlocks(h.summary))
	var leaked []Ref
	for _, r := range h.refs {
		if !r.Role().IsInternalKey() {
			continue
		}
		key := r.MachineKey()
		if utf8.RuneCountInString(key) < minLeakCheckRunes {
			continue
		}
		if containsStandaloneToken(scrubbed, key) {
			leaked = append(leaked, r)
		}
	}
	return leaked
}

type wireHandoffPayload struct {
	Summary string `json:"human_summary"`
	Refs    []Ref  `json:"refs"`
}

// MarshalJSON encodes h into {"human_summary":"...","refs":[...]}.
func (h HandoffPayload) MarshalJSON() ([]byte, error) {
	if !h.Valid() {
		return nil, errors.New("entityref: cannot marshal invalid HandoffPayload")
	}
	refs := h.refs
	if refs == nil {
		refs = []Ref{}
	}
	return marshalCompactNoEscape(wireHandoffPayload{
		Summary: h.summary,
		Refs:    refs,
	})
}

// UnmarshalJSON decodes and validates a two-layer HandoffPayload from JSON.
func (h *HandoffPayload) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("entityref: HandoffPayload cannot be null")
	}
	var wire wireHandoffPayload
	if err := json.Unmarshal(trimmed, &wire); err != nil {
		return fmt.Errorf("entityref: decode HandoffPayload: %w", err)
	}
	built, err := NewHandoff(wire.Summary, wire.Refs)
	if err != nil {
		return err
	}
	*h = built
	return nil
}

func normalizeHandoffSummary(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// stripFencedCodeBlocks removes closed CommonMark backtick and tilde fenced code blocks so
// machine JSON/log blocks embedded in code fences do not trigger prose leak false positives.
// Unclosed fences fail closed: their buffered lines are returned to the scanned text so an
// unclosed fence cannot silence leak detection through EOF.
func stripFencedCodeBlocks(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))

	inFence := false
	var fenceChar byte
	fenceLen := 0
	var fenceBuf []string

	for _, line := range lines {
		if !inFence {
			if ch, n, ok := openingFence(line); ok {
				inFence = true
				fenceChar = ch
				fenceLen = n
				fenceBuf = append(fenceBuf[:0], line)
				continue
			}
			out = append(out, line)
			continue
		}
		if isClosingFence(line, fenceChar, fenceLen) {
			inFence = false
			fenceChar = 0
			fenceLen = 0
			fenceBuf = fenceBuf[:0]
			out = append(out, "")
			continue
		}
		fenceBuf = append(fenceBuf, line)
	}
	if inFence {
		out = append(out, fenceBuf...)
	}
	return strings.Join(out, "\n")
}

func unclosedFence(s string) (byte, int, bool) {
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range strings.Split(s, "\n") {
		if !inFence {
			if ch, n, ok := openingFence(line); ok {
				inFence = true
				fenceChar = ch
				fenceLen = n
			}
			continue
		}
		if isClosingFence(line, fenceChar, fenceLen) {
			inFence = false
			fenceChar = 0
			fenceLen = 0
		}
	}
	return fenceChar, fenceLen, inFence
}

func maxBacktickRun(s string) int {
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

func openingFence(line string) (byte, int, bool) {
	pos := skipUpToThreeSpaces(line)
	if pos >= len(line) {
		return 0, 0, false
	}
	ch := line[pos]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	end := pos
	for end < len(line) && line[end] == ch {
		end++
	}
	n := end - pos
	if n < 3 {
		return 0, 0, false
	}
	// Reject inline/single-line delimiters (e.g. ```id``` or ~~~id~~~) as block fences.
	if strings.IndexByte(line[end:], ch) >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func isClosingFence(line string, ch byte, minLen int) bool {
	pos := skipUpToThreeSpaces(line)
	if pos >= len(line) || line[pos] != ch {
		return false
	}
	end := pos
	for end < len(line) && line[end] == ch {
		end++
	}
	if end-pos < minLen {
		return false
	}
	return strings.Trim(line[end:], " \t") == ""
}

func skipUpToThreeSpaces(line string) int {
	pos := 0
	for pos < len(line) && pos < 3 && line[pos] == ' ' {
		pos++
	}
	return pos
}

// stripURLSpans replaces http:// and https:// URL spans with a single space while preserving
// surrounding prose (including Markdown link labels).
func stripURLSpans(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	i := 0
	for i < len(s) {
		if (i == 0 || !isASCIILetter(s[i-1])) && hasHTTPPrefix(s[i:]) {
			end := scanURLEnd(s, i)
			b.WriteByte(' ')
			i = end
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func hasHTTPPrefix(s string) bool {
	if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		return true
	}
	if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		return true
	}
	return false
}

func scanURLEnd(s string, start int) int {
	i := start
	parenDepth := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) || unicode.IsControl(r) || isCJK(r) {
			break
		}
		if r >= utf8.RuneSelf && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			break
		}
		switch r {
		case '<', '>', '"', '\'', '`', '[', ']', '{', '}':
			return i
		case '(':
			parenDepth++
		case ')':
			if parenDepth == 0 {
				return i
			}
			parenDepth--
		}
		i += size
	}
	return i
}

// containsStandaloneToken reports whether needle appears verbatim in haystack at a
// CJK-adjacent-aware word boundary.
func containsStandaloneToken(haystack, needle string) bool {
	if needle == "" || len(needle) > len(haystack) {
		return false
	}
	firstRune, _ := utf8.DecodeRuneInString(needle)
	lastRune, _ := utf8.DecodeLastRuneInString(needle)
	checkLeft := isWordContinuation(firstRune)
	checkRight := isWordContinuation(lastRune)

	offset := 0
	for offset <= len(haystack)-len(needle) {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)

		leftOK := true
		if checkLeft && start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(haystack[:start])
			leftOK = !isWordContinuation(prev)
		}
		rightOK := true
		if checkRight && end < len(haystack) {
			next, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !isWordContinuation(next)
		}
		if leftOK && rightOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(haystack[start:])
		offset = start + max(step, 1)
	}
	return false
}

// isWordContinuation reports whether r continues an ASCII/alphabetic/numeric identifier token.
// CJK scripts return false so raw numeric or alphanumeric keys adjacent to Chinese/Japanese/Korean
// text (e.g. "集群501410382已恢复") are detected as standalone leaks rather than fused words.
func isWordContinuation(r rune) bool {
	if r == '_' {
		return true
	}
	if unicode.IsDigit(r) {
		return true
	}
	if unicode.IsLetter(r) && !isCJK(r) {
		return true
	}
	return false
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}
