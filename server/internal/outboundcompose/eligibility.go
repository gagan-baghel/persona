package outboundcompose

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// CheckEligibility and the trivial-ack/verbatim closure kept for the hook
// enforce route and the retained doc-brief/precheck path. The IM composer
// itself was removed in Tracking #34534.

func CheckEligibility(env visiblewrite.Envelope, verbatim, userEdited bool) (eligible bool, reason string) {
	if !env.Audience().IsHumanExternal() {
		return false, "non_external_audience"
	}
	if userEdited {
		return false, "user_edited"
	}
	if verbatim || hasVerbatimSignal(env.Ask()) {
		return false, "verbatim_requested"
	}
	draft := strings.TrimSpace(normalizeLF(env.Draft()))
	if draft == "" {
		return false, "empty_draft"
	}
	if isRawCodeOrLogBlock(draft) {
		return false, "raw_code_block"
	}
	if isStructuredAck(draft) {
		return false, "trivial_ack"
	}
	return true, ""
}

var trivialAcks = map[string]struct{}{
	"ok": {}, "okay": {}, "k": {}, "kk": {}, "got it": {}, "roger": {}, "ack": {},
	"thanks": {}, "thank you": {}, "thx": {}, "ty": {}, "lgtm": {}, "+1": {},
	"sgtm": {}, "sounds good": {}, "done": {}, "noted": {},
	"sure": {}, "yes": {}, "yep": {}, "no": {}, "nope": {}, "np": {},
	"收到": {}, "好的": {}, "好": {}, "行": {}, "嗯": {}, "嗯嗯": {}, "明白": {},
	"知道了": {}, "了解了": {}, "没问题": {}, "谢谢": {}, "感谢": {}, "辛苦了": {},
	"已收到": {}, "好嘞": {}, "可以": {}, "好的谢谢": {}, "收到谢谢": {},
}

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
	// Require send/forward/post/quote/draft context around "verbatim" or "as-is"/"as is" so
	// normal engineering asks ("keep retry cap as is", "logged verbatim") stay eligible.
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

func isStructuredAck(draft string) bool {
	if strings.ContainsAny(draft, "?？\n") ||
		strings.Contains(draft, "http://") || strings.Contains(draft, "https://") ||
		strings.Contains(strings.ToLower(draft), "www.") {
		return false
	}
	clean := stripAckFraming(draft)
	if clean == "" || utf8.RuneCountInString(clean) > 24 {
		return false
	}
	if strings.ContainsAny(clean, "?？\n") ||
		strings.Contains(clean, visiblewrite.SlotOpenDelim) ||
		strings.Contains(clean, visiblewrite.SlotCloseDelim) {
		return false
	}
	if containsAckTechnicalSymbol(clean) || containsAckCommitmentWord(clean) {
		return false
	}
	norm := normalizeAckClause(clean)
	if norm == "" {
		return false
	}
	if _, ok := trivialAcks[norm]; ok {
		return true
	}
	// Check 1–2 short clauses separated by punctuation (e.g. "收到，谢谢", "好的，没问题", "OK, thanks").
	clauses := splitAckClauses(clean)
	if len(clauses) >= 1 && len(clauses) <= 2 {
		allAck := true
		for _, cl := range clauses {
			if _, ok := trivialAcks[cl]; !ok {
				allAck = false
				break
			}
		}
		if allAck {
			return true
		}
	}
	// Check 2 space-separated ack clauses without punctuation (e.g. "收到 谢谢", "OK thanks", "got it thanks").
	if len(clauses) == 1 {
		fields := strings.Fields(clauses[0])
		if len(fields) >= 2 && len(fields) <= 4 {
			for split := 1; split < len(fields); split++ {
				left := strings.Join(fields[:split], " ")
				right := strings.Join(fields[split:], " ")
				if _, okL := trivialAcks[left]; okL {
					if _, okR := trivialAcks[right]; okR {
						return true
					}
				}
			}
		}
	}
	return false
}

func stripAckFraming(s string) string {
	s = strings.TrimSpace(s)
	for s != "" {
		before := s
		s = strings.TrimLeftFunc(s, isAckTrimLeadingRune)
		if rest, ok := trimLeadingAtTag(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		if rest, ok := trimLeadingSlotPlaceholder(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		if rest, ok := trimLeadingAtMention(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		s = strings.TrimRightFunc(s, isAckTrimTrailingRune)
		if rest, ok := trimTrailingAtTag(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		if rest, ok := trimTrailingSlotPlaceholder(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		if rest, ok := trimTrailingAtMention(s); ok {
			s = strings.TrimSpace(rest)
			continue
		}
		if s == before {
			break
		}
	}
	return strings.TrimSpace(s)
}

func isAckTrimLeadingRune(r rune) bool {
	return unicode.IsSpace(r) || isAckEmojiRune(r) || r == ',' || r == '，' || r == ':' || r == '：' || r == '、'
}

func isAckTrimTrailingRune(r rune) bool {
	return unicode.IsSpace(r) || isAckEmojiRune(r)
}

func isAckEmojiRune(r rune) bool {
	if r == 0xFE0F || r == 0xFE0E || r == 0x200D || r == 0x20E3 {
		return true
	}
	if (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x1F1E6 && r <= 0x1F1FF) {
		return true
	}
	return unicode.Is(unicode.So, r)
}

// asciiLower folds only ASCII A-Z to a-z so byte indices remain 1:1 identical with s
// (avoiding UTF-8 byte-length expansion/contraction from Unicode case folding like Ⱥ or İ).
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

const maxAckAtTagBodyBytes = 128

func trimLeadingAtTag(s string) (string, bool) {
	low := asciiLower(s)
	if !strings.HasPrefix(low, "<at ") {
		return s, false
	}
	gt := strings.IndexByte(low, '>')
	if gt <= 0 || strings.ContainsRune(low[1:gt], '<') {
		return s, false
	}
	endRel := strings.Index(low[gt+1:], "</at>")
	if endRel < 0 || endRel > maxAckAtTagBodyBytes || strings.ContainsRune(low[gt+1:gt+1+endRel], '<') {
		return s, false
	}
	return s[gt+1+endRel+len("</at>"):], true
}

func trimTrailingAtTag(s string) (string, bool) {
	low := asciiLower(s)
	if !strings.HasSuffix(low, "</at>") {
		return s, false
	}
	closeStart := len(low) - len("</at>")
	start := strings.LastIndex(low[:closeStart], "<at ")
	if start < 0 {
		return s, false
	}
	gtRel := strings.IndexByte(low[start:closeStart], '>')
	if gtRel <= 0 {
		return s, false
	}
	gt := start + gtRel
	if strings.ContainsRune(low[start+1:gt], '<') ||
		closeStart-(gt+1) > maxAckAtTagBodyBytes ||
		strings.ContainsRune(low[gt+1:closeStart], '<') {
		return s, false
	}
	return s[:start], true
}

func trimLeadingSlotPlaceholder(s string) (string, bool) {
	if !strings.HasPrefix(s, visiblewrite.SlotOpenDelim+"r") {
		return s, false
	}
	end := strings.Index(s, visiblewrite.SlotCloseDelim)
	if end < 0 {
		return s, false
	}
	digits := s[len(visiblewrite.SlotOpenDelim)+1 : end]
	if digits == "" || !isAllDigits(digits) {
		return s, false
	}
	return s[end+len(visiblewrite.SlotCloseDelim):], true
}

func trimTrailingSlotPlaceholder(s string) (string, bool) {
	if !strings.HasSuffix(s, visiblewrite.SlotCloseDelim) {
		return s, false
	}
	start := strings.LastIndex(s, visiblewrite.SlotOpenDelim+"r")
	if start < 0 {
		return s, false
	}
	digits := s[start+len(visiblewrite.SlotOpenDelim)+1 : len(s)-len(visiblewrite.SlotCloseDelim)]
	if digits == "" || !isAllDigits(digits) {
		return s, false
	}
	return s[:start], true
}

func isASCIIHandleByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '-'
}

func isAtMentionBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == ',' || r == '，' || r == ':' || r == '：' || r == '、' || r == '!' || r == '！' || r == '.' || r == '。'
}

func trimLeadingAtMention(s string) (string, bool) {
	if !strings.HasPrefix(s, "@") && !strings.HasPrefix(s, "＠") {
		return s, false
	}
	_, prefixLen := utf8.DecodeRuneInString(s)
	rest := s[prefixLen:]
	if rest == "" {
		return s, false
	}
	first, _ := utf8.DecodeRuneInString(rest)
	i := 0
	switch {
	case first < utf8.RuneSelf && isASCIIHandleByte(byte(first)):
		for i < len(rest) && isASCIIHandleByte(rest[i]) {
			i++
		}
		if i == 0 || i > 32 {
			return s, false
		}
	case unicode.Is(unicode.Han, first):
		hanCount := 0
		for i < len(rest) {
			r, size := utf8.DecodeRuneInString(rest[i:])
			if !unicode.Is(unicode.Han, r) {
				break
			}
			hanCount++
			if hanCount > 4 {
				return s, false
			}
			i += size
		}
	default:
		return s, false
	}
	if i < len(rest) {
		nextR, _ := utf8.DecodeRuneInString(rest[i:])
		if !isAtMentionBoundary(nextR) {
			return s, false
		}
	}
	return rest[i:], true
}

func trimTrailingAtMention(s string) (string, bool) {
	idx := strings.LastIndexAny(s, "@＠")
	if idx <= 0 {
		return s, false
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:idx])
	if !unicode.IsSpace(prev) && prev != ',' && prev != '，' && prev != '、' {
		return s, false
	}
	_, prefixLen := utf8.DecodeRuneInString(s[idx:])
	tail := s[idx+prefixLen:]
	if tail == "" || strings.ContainsAny(tail, " \t\n,，:：、!！.。?？;；") {
		return s, false
	}
	first, _ := utf8.DecodeRuneInString(tail)
	switch {
	case first < utf8.RuneSelf && isASCIIHandleByte(byte(first)):
		if len(tail) > 32 {
			return s, false
		}
		for i := 0; i < len(tail); i++ {
			if !isASCIIHandleByte(tail[i]) {
				return s, false
			}
		}
	case unicode.Is(unicode.Han, first):
		hanCount := 0
		for _, r := range tail {
			if !unicode.Is(unicode.Han, r) {
				return s, false
			}
			hanCount++
			if hanCount > 4 {
				return s, false
			}
		}
	default:
		return s, false
	}
	return s[:idx], true
}

func containsAckTechnicalSymbol(clean string) bool {
	if strings.TrimSpace(clean) == "+1" {
		return false
	}
	if strings.ContainsAny(clean, "`<>{}[]()=/\\_|$@#%^&*") {
		return true
	}
	for _, run := range visiblewrite.ExtractASCIIRuns(clean) {
		if _, isAck := trivialAcks[strings.ToLower(strings.TrimSpace(run))]; !isAck {
			return true
		}
	}
	return false
}

func containsAckCommitmentWord(clean string) bool {
	for _, cue := range []string{
		"稍后", "等下", "等会", "回头", "明天", "今晚", "今天", "下周",
		"我来", "我去", "我先", "我看", "我改", "我查", "我跟", "安排", "处理", "跟进", "看下", "看一下",
	} {
		if strings.Contains(clean, cue) {
			return true
		}
	}
	low := strings.ToLower(clean)
	for _, w := range []string{"later", "tomorrow", "tonight", "today", "will", "check", "fix", "update", "send", "follow"} {
		if hasASCIIWord(low, w) {
			return true
		}
	}
	return strings.Contains(low, "i'll")
}

func normalizeAckClause(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || isAckEmojiRune(r) ||
			r == '.' || r == '!' || r == '~' || r == '。' || r == '！' || r == '～' ||
			r == ',' || r == '，' || r == '、' || r == ';' || r == '；'
	})
	return s
}

func splitAckClauses(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', '，', '、', ';', '；', '.', '。', '!', '！', '~', '～':
			return true
		}
		return false
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if norm := normalizeAckClause(p); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

func isRawCodeOrLogBlock(draft string) bool {
	if containsFencedCodeBlock(draft) {
		return true
	}
	lines := strings.Split(draft, "\n")
	nonEmpty := 0
	logOrCmd := 0
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		nonEmpty++
		if looksLikeCommandOrLogLine(line) {
			logOrCmd++
		}
	}
	return nonEmpty >= 3 && logOrCmd*5 >= nonEmpty*4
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
	// Timestamp-prefixed log lines (YYYY-MM-DD HH:MM or YYYY-MM-DDTHH:MM).
	if len(line) >= 16 &&
		line[4] == '-' && line[7] == '-' && (line[10] == ' ' || line[10] == 'T') &&
		line[13] == ':' &&
		line[0] >= '0' && line[0] <= '9' && line[1] >= '0' && line[1] <= '9' {
		return true
	}
	return false
}
