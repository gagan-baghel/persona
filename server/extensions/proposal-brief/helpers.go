package proposalbrief

// Shared pure text helpers for the migrated document brief engine. They are
// copied from the Core outboundcompose package with no server/internal
// dependency: the hub's visible-write airlock remains the authoritative
// integrity boundary, so only the small deterministic helpers the document
// rules need live here.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// normalizeLF folds CRLF/CR line endings to LF so every rule sees one shape.
func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// asciiLower folds only ASCII A-Z to a-z so byte indices stay 1:1 identical
// with s (avoiding UTF-8 length expansion from Unicode case folding).
func asciiLower(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			if b.Len() == 0 {
				b.Grow(len(s))
				b.WriteString(s[:i])
			}
			b.WriteByte(c + ('a' - 'A'))
		} else if b.Len() > 0 {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

func isASCIIIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isAllDigits(s string) bool {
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

func isURLTerminatorRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '<', '>', '"', '\'', '(', ')', '[', ']', '{', '}', '`', ',', ';',
		'。', '，', '、', '；', '：', '！', '？', '（', '）', '【', '】', '《', '》', '「', '」':
		return true
	}
	return false
}

func hasASCIIWord(lowerHaystack, lowerWord string) bool {
	if lowerWord == "" {
		return false
	}
	for offset := 0; offset < len(lowerHaystack); {
		idx := strings.Index(lowerHaystack[offset:], lowerWord)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(lowerWord)
		beforeOK := start == 0 || !isASCIIIdentChar(lowerHaystack[start-1])
		afterOK := end == len(lowerHaystack) || !isASCIIIdentChar(lowerHaystack[end])
		if beforeOK && afterOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func hasASCIIPhraseWordBounded(lowerHaystack, lowerPhrase string) bool {
	if lowerPhrase == "" {
		return false
	}
	for offset := 0; offset < len(lowerHaystack); {
		idx := strings.Index(lowerHaystack[offset:], lowerPhrase)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(lowerPhrase)
		beforeOK := start == 0 || !isASCIIIdentChar(lowerHaystack[start-1])
		afterOK := end == len(lowerHaystack) || !isASCIIIdentChar(lowerHaystack[end])
		if beforeOK && afterOK {
			return true
		}
		offset = start + 1
	}
	return false
}

// sanitizeText collapses whitespace and truncates to at most maxRunes. The
// wire already carries a desensitized document; this keeps findings and
// prompt fields bounded.
func sanitizeText(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 200
	}
	collapsed := strings.Join(strings.Fields(normalizeLF(raw)), " ")
	if collapsed == "" {
		return ""
	}
	if utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}
	if maxRunes == 1 {
		return "…"
	}
	runes := []rune(collapsed)
	trimmed := strings.TrimRightFunc(string(runes[:maxRunes-1]), unicode.IsSpace)
	if trimmed == "" {
		return string(runes[:maxRunes])
	}
	return trimmed + "…"
}

// hasVerbatimSignal detects an explicit request to keep the document verbatim.
func hasVerbatimSignal(ask string) bool {
	trimmed := strings.TrimSpace(ask)
	if trimmed == "" {
		return false
	}
	if trimmed == "原样" {
		return true
	}
	for _, cue := range []string{
		"原样发", "原样转", "原样输出", "原样保留原文", "原样保留文案", "按原文", "原文发送", "逐字发",
		"不要改写", "别改写", "勿改写", "不要润色", "别润色",
	} {
		if strings.Contains(trimmed, cue) {
			return true
		}
	}
	low := strings.ToLower(trimmed)
	if low == "verbatim" || low == "as-is" || low == "as is" {
		return true
	}
	for _, explicit := range []string{"do not rewrite", "don't rewrite", "no rewrite", "verbatim only"} {
		if hasASCIIPhraseWordBounded(low, explicit) {
			return true
		}
	}
	hasDirectiveTerm := hasASCIIWord(low, "verbatim") ||
		hasASCIIPhraseWordBounded(low, "as-is") ||
		hasASCIIPhraseWordBounded(low, "as is")
	if !hasDirectiveTerm {
		return false
	}
	for _, verb := range []string{"send", "forward", "post", "quote", "copy", "reply", "deliver", "publish"} {
		if hasASCIIWord(low, verb) {
			return true
		}
	}
	if hasASCIIWord(low, "keep") {
		for _, noun := range []string{"draft", "text", "message", "wording", "copy", "original"} {
			if hasASCIIWord(low, noun) {
				return true
			}
		}
	}
	return false
}

func containsFencedCodeBlock(s string) bool {
	for _, line := range strings.Split(normalizeLF(s), "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) < 3 {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			return true
		}
	}
	return false
}

// hasDisallowedInvisibleOrControl reports a new Cf/control rune in the
// candidate that was not already present in the draft.
func hasDisallowedInvisibleOrControl(draft, candidate string) bool {
	isDisallowed := func(r rune) bool {
		if unicode.Is(unicode.Cf, r) {
			return true
		}
		return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f
	}
	var allowed map[rune]struct{}
	for _, r := range draft {
		if isDisallowed(r) {
			if allowed == nil {
				allowed = make(map[rune]struct{}, 4)
			}
			allowed[r] = struct{}{}
		}
	}
	for _, r := range candidate {
		if isDisallowed(r) {
			if _, ok := allowed[r]; !ok {
				return true
			}
		}
	}
	return false
}

func looksLikeCommandOrLogLine(line string) bool {
	for _, prefix := range []string{
		"$ ", ">>> ", "panic:", "fatal error:", "goroutine ", "Traceback ", "File \"",
		"at ", "Caused by:", "ERROR ", "WARN ", "INFO ", "DEBUG ", "FATAL ",
		"[ERROR]", "[WARN]", "[INFO]", "[DEBUG]", "exit status ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	if len(line) >= 16 &&
		line[4] == '-' && line[7] == '-' && (line[10] == ' ' || line[10] == 'T') &&
		line[13] == ':' &&
		line[0] >= '0' && line[0] <= '9' && line[1] >= '0' && line[1] <= '9' {
		return true
	}
	return false
}

// hashAnonymous16 returns the first 16 lowercase hex chars of SHA-256 of the
// trimmed lower-cased input, or "" for empty input.
func hashAnonymous16(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(trimmed)))
	return hex.EncodeToString(sum[:])[:16]
}

// --- Closed enum JSON codecs (the engine keeps its stable wire codes) ---

func marshalClosedEnum(typeName string, valid bool, wire string) ([]byte, error) {
	if !valid {
		return nil, fmt.Errorf("proposalbrief: cannot marshal invalid %s", typeName)
	}
	return json.Marshal(wire)
}

func unmarshalClosedEnum[T any](typeName string, data []byte, parse func(string) (T, bool), dst *T) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("proposalbrief: decode %s: %w", typeName, err)
	}
	parsed, ok := parse(raw)
	if !ok {
		return fmt.Errorf("proposalbrief: unknown %s %q", typeName, raw)
	}
	*dst = parsed
	return nil
}
