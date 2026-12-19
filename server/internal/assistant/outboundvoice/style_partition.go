package outboundvoice

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"html"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

const (
	// StyleMinSampleRunes is the minimum rune length for a usable style sample.
	StyleMinSampleRunes = 2
	// StyleMaxSampleRunes caps a single extracted owner style sample.
	StyleMaxSampleRunes = 240
	// StyleMaxTotalBytes caps the combined byte budget of extracted style samples.
	StyleMaxTotalBytes = 4096
)

var (
	styleAttachmentLinkRe   = lazyre.New(`\[附件\]\([^)\n]*\)`)                                                                                                                                                     // i18n-ignore: KB archive attachment marker
	stylePlaceholderRe      = lazyre.New(`(?i)(?:\[(?:附件|图片|视频|文件|语音|表情|合并转发|卡片|系统消息|撤回了一条消息|已撤回|sticker|image|file|audio|video|voice|recalled|card|system)\]|【(?:附件|图片|视频|文件|语音|表情|合并转发|卡片|系统消息|撤回了一条消息|已撤回)】)`) // i18n-ignore: KB archive placeholders
	styleBareURLRe          = lazyre.New(`(?i)https?://\S+`)
	styleLogPrefixRe        = lazyre.New(`^(?:\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}|\d{2}:\d{2}:\d{2}|(?:INFO|WARN|ERROR|DEBUG|FATAL|TRACE)\b|\s*at\s+\S+|\s*File\s+"|goroutine\s+\d+)`)
	styleCodeBlockRe        = lazyre.New("(?s)```.*?```")
	styleInlineCodeRe       = lazyre.New("`[^`\n]+`")
	styleAtTagRe            = lazyre.New(`(?is)<at\b[^>]*>.*?</at>`)
	styleAngleTagRe         = lazyre.New(`</?[A-Za-z][^>\n]*>`)
	styleMentionRe          = lazyre.New(`(?:^|[\s,，:：;；(\[（【])@(?:[A-Za-z][A-Za-z0-9_.\-]*(?:\s+[A-Z][A-Za-z0-9_.\-]*)?|[\x{4e00}-\x{9fff}][\x{4e00}-\x{9fff}A-Za-z0-9_.\-]{0,15})`) // i18n-ignore: strips ASCII and CJK @mentions for language detection
	styleLineSenderPrefixRe = lazyre.New(`(?m)^[^\n:：]{1,20}[:：]\s+`)                                                                                                                 // i18n-ignore: strips transcript line sender prefix for language detection
	styleAskENRe            = lazyre.New(`(?i)\b(?:can you|could you|would you|do we|should we|please confirm|any update|let me know if)\b`)
	styleNotifyENRe         = lazyre.New(`(?i)\b(?:done|merged|shipped|deployed|fixed|updated|resolved|fyi|heads up|ready)\b`)
	styleReplyENRe          = lazyre.New(`(?i)\b(?:got it|sounds good|lgtm|sure|makes sense|thanks|will check|on it)\b`)
	styleHandoffENRe        = lazyre.New(`(?i)\b(?:over to you|handing off|please take|follow up|next step|take over)\b`)
	styleAnnounceENRe       = lazyre.New(`(?i)\b(?:summary|update:|recap|rollout|announcement)\b`)
)

func isStyleCJK(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff
}

func stripAngleTags(s string) string {
	return styleAngleTagRe.ReplaceAllString(s, " ")
}

func stripStyleLangProtected(s string) string {
	s = styleCodeBlockRe.ReplaceAllString(s, " ")
	s = styleInlineCodeRe.ReplaceAllString(s, " ")
	s = styleBareURLRe.ReplaceAllString(s, " ")
	s = styleAtTagRe.ReplaceAllString(s, " ")
	s = stripAngleTags(s)
	s = styleMentionRe.ReplaceAllString(s, " ")
	return s
}

func stripTranscriptSenderPrefixes(s string) string {
	stripped := strings.TrimSpace(styleLineSenderPrefixRe.ReplaceAllString(s, ""))
	if stripped == "" {
		return s
	}
	return stripped
}

func countStyleProseStats(s string) (cjk, lat, enWords int) {
	clean := stripStyleLangProtected(s)
	for _, r := range clean {
		if isStyleCJK(r) {
			cjk++
		} else if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			lat++
		}
	}
	for _, tok := range strings.Fields(clean) {
		letters := 0
		for _, r := range tok {
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
				letters++
			}
		}
		if letters >= 2 {
			enWords++
		}
	}
	return cjk, lat, enWords
}

func countStyleProseRunes(s string) (cjk, lat int) {
	cjk, lat, _ = countStyleProseStats(s)
	return cjk, lat
}

func hasRawCJK(s string) bool {
	for _, r := range s {
		if isStyleCJK(r) {
			return true
		}
	}
	return false
}

// InferTargetLang infers the intended outbound language ("zh" or "en") from ordered
// context/draft hints, returning "" when all inputs are empty or too ambiguous.
func InferTargetLang(texts ...string) proto.VoiceLintLang {
	// Pass 1: strong signal in priority order (after stripping per-line transcript sender prefixes).
	for _, raw := range texts {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		cjk, lat, enWords := countStyleProseStats(stripTranscriptSenderPrefixes(s))
		if (cjk == 0 && lat >= 15) || (cjk <= 2 && lat >= 40 && enWords >= 3) {
			return proto.VoiceLintLangEn
		}
		if cjk >= 1 {
			return proto.VoiceLintLangZh
		}
	}
	// Pass 2: moderate signal for concise single-line English phrases (e.g. "Sounds good").
	for _, raw := range texts {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		norm := stripTranscriptSenderPrefixes(s)
		cjk, lat, enWords := countStyleProseStats(norm)
		if cjk > 0 {
			return proto.VoiceLintLangZh
		}
		if lat >= 6 || (lat >= 4 && enWords >= 2) {
			return proto.VoiceLintLangEn
		}
	}
	return ""
}

// SampleMatchesTargetLang reports whether a candidate style sample matches targetLang.
// When targetLang is empty, all samples pass. When explicitLang is valid (e.g. ledger row.Lang),
// it takes precedence; otherwise language is detected from text with strict zero-CJK enforcement for English.
func SampleMatchesTargetLang(explicitLang proto.VoiceLintLang, text string, targetLang proto.VoiceLintLang) bool {
	if !targetLang.Valid() {
		return true
	}
	cjk, lat := countStyleProseRunes(text)
	if targetLang == proto.VoiceLintLangEn {
		if cjk > 0 || hasRawCJK(text) {
			return false
		}
		if explicitLang.Valid() {
			return explicitLang == proto.VoiceLintLangEn
		}
		return voicelint.DetectLanguage(text) == proto.VoiceLintLangEn || lat >= 4
	}
	if explicitLang.Valid() {
		return explicitLang == proto.VoiceLintLangZh
	}
	if cjk > 0 {
		return true
	}
	return voicelint.DetectLanguage(stripAngleTags(text)) == proto.VoiceLintLangZh
}

// ProfileMatchesTargetLang reports whether a KB communication_style profile matches targetLang.
// Chinese profiles are never injected into English drafts and vice versa.
func ProfileMatchesTargetLang(profile string, targetLang proto.VoiceLintLang) bool {
	if !targetLang.Valid() {
		return true
	}
	cjk, lat := countStyleProseRunes(profile)
	if targetLang == proto.VoiceLintLangEn {
		return cjk == 0 && !hasRawCJK(profile) && (voicelint.DetectLanguage(profile) == proto.VoiceLintLangEn || lat >= 4)
	}
	return cjk > 0 || voicelint.DetectLanguage(stripAngleTags(profile)) == proto.VoiceLintLangZh
}

// ENTechnicalSyncSkeleton returns a concise English technical-sync cold-start style skeleton
// used when an English target has fewer than 3 pure EN samples and no matching EN KB profile.
func ENTechnicalSyncSkeleton(msgType string) string {
	switch strings.TrimSpace(msgType) {
	case "notify":
		return "Direct English status update. State the outcome and relevant link/scope first, keep under 120 words, no trailing confirmation ask, no filler phrases, em-dashes, or emoji."
	case "ask":
		return "Direct English technical question. Lead with the single concrete ask and minimal context, keep under 120 words, no filler phrases, em-dashes, or emoji."
	case "handoff":
		return "Direct English handoff note. State current status, next owner/action, and key links cleanly in short lines; avoid filler phrases, em-dashes, and emoji."
	case "announce":
		return "Structured English technical update. Lead with the summary and key facts in concise bullets; avoid filler phrases, em-dashes, and emoji."
	default:
		return "Direct, concise English technical reply. Lead with the answer or status, keep under 120 words, avoid filler ('just wanted to', 'hope this helps', 'feel free to'), em-dashes, and emoji."
	}
}

// RankStyleSamplesForMsgType stably orders style samples so examples matching msgType appear
// earlier without dropping any valid samples.
func RankStyleSamplesForMsgType(samples []string, msgType string) []string {
	if len(samples) == 0 {
		return nil
	}
	out := append([]string(nil), samples...)
	mt := strings.TrimSpace(msgType)
	if len(out) <= 1 || mt == "" {
		return out
	}
	sort.SliceStable(out, func(i, j int) bool {
		return sampleMatchesMsgType(out[i], mt) && !sampleMatchesMsgType(out[j], mt)
	})
	return out
}

func sampleMatchesMsgType(sample, msgType string) bool {
	s := strings.TrimSpace(sample)
	if s == "" {
		return false
	}
	hasQuestion := strings.ContainsAny(s, "?？") // i18n-ignore: matches question punctuation
	switch msgType {
	case "ask":
		if hasQuestion || styleAskENRe.MatchString(s) {
			return true
		}
		for _, kw := range []string{"能不能", "是否", "方便", "确认", "请问"} { // i18n-ignore: Chinese ask markers
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	case "notify":
		if hasQuestion {
			return false
		}
		if styleNotifyENRe.MatchString(s) {
			return true
		}
		for _, kw := range []string{"已", "搞定", "完成", "好了", "上线", "合了", "修好了"} { // i18n-ignore: Chinese status markers
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	case "reply":
		if styleReplyENRe.MatchString(s) {
			return true
		}
		for _, kw := range []string{"收到", "好的", "行", "没问题", "可以", "了解", "明白"} { // i18n-ignore: Chinese acknowledgement markers
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	case "handoff":
		if styleHandoffENRe.MatchString(s) {
			return true
		}
		for _, kw := range []string{"交给你", "你来", "麻烦", "跟进", "接手", "同步你"} { // i18n-ignore: Chinese handoff markers
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	case "announce":
		if strings.Contains(s, "\n") || styleAnnounceENRe.MatchString(s) {
			return true
		}
		for _, kw := range []string{"同步一下", "公告", "汇总"} { // i18n-ignore: Chinese announcement markers
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// StripStyleAttachments removes KB archive attachment links and media placeholder tokens.
func StripStyleAttachments(s string) string {
	s = styleAttachmentLinkRe.ReplaceAllString(s, " ")
	s = stylePlaceholderRe.ReplaceAllString(s, " ")
	return s
}

// ClipStyleBudget truncates s to fit within maxRunes and maxBytes, appending an ellipsis when clipped.
func ClipStyleBudget(s string, maxRunes, maxBytes int) string {
	const ellipsis = "…"
	if maxRunes <= 1 || maxBytes <= len(ellipsis) {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes && len(s) <= maxBytes {
		return s
	}
	limitBytes := maxBytes - len(ellipsis)
	cut := 0
	runes := 0
	for i, r := range s {
		rLen := utf8.RuneLen(r)
		if runes >= maxRunes-1 || i+rLen > limitBytes {
			break
		}
		cut = i + rLen
		runes++
	}
	if cut == 0 {
		return ""
	}
	return strings.TrimSpace(s[:cut]) + ellipsis
}

// StyleDedupKey normalizes whitespace and case for sample deduplication.
func StyleDedupKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// StyleMatchKey strips all whitespace for archive-vs-ledger text matching.
func StyleMatchKey(s string) string {
	return strings.Join(strings.Fields(s), "")
}

// TrimStyleEllipsis strips a trailing Unicode ellipsis ("…") and reports whether it was present.
func TrimStyleEllipsis(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if before, ok := strings.CutSuffix(s, "…"); ok {
		return strings.TrimSpace(before), true
	}
	return s, false
}

// ParseArchiveDayMessage parses a KB day-log line ("HH:MM Sender: body") into timestamp, sender, and body.
func ParseArchiveDayMessage(text, day string, zone *time.Location) (time.Time, string, string, bool) {
	if len(text) < 7 || text[5] != ' ' {
		return time.Time{}, "", "", false
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+text[:5], zone)
	if err != nil || at.In(zone).Format("2006-01-02 15:04") != day+" "+text[:5] {
		return time.Time{}, "", "", false
	}
	sender, body, ok := strings.Cut(text[6:], ": ")
	if !ok {
		return time.Time{}, "", "", false
	}
	return at, sender, body, true
}

// RepeatedLocalMinute reports whether at falls on a DST rollback repeated wall-clock minute in zone.
func RepeatedLocalMinute(at time.Time, zone *time.Location) bool {
	if zone == nil {
		zone = time.UTC
	}
	local := at.In(zone)
	clock := local.Format("2006-01-02 15:04")
	start, end := local.ZoneBounds()
	_, offset := local.Zone()
	for _, edge := range []time.Time{start, end} {
		if edge.IsZero() {
			continue
		}
		for _, near := range []time.Time{edge.Add(-time.Second), edge} {
			_, other := near.In(zone).Zone()
			if other == offset {
				continue
			}
			shifted := at.Add(time.Duration(offset-other) * time.Second)
			if shifted.In(zone).Format("2006-01-02 15:04") == clock && !shifted.Equal(at) {
				return true
			}
		}
	}
	return false
}

// NormalizeStylePrivacyText unescapes HTML entities and folds fullwidth ASCII punctuation/alphanumerics for PII checks.
func NormalizeStylePrivacyText(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' { // i18n-ignore: ASCII fullwidth normalization for PII screening
			return r - '！' + '!' // i18n-ignore: ASCII fullwidth normalization for PII screening
		}
		return r
	}, html.UnescapeString(s))
}

// IsStyleNoisePayload reports whether s is link-only, raw JSON, a fenced code dump without
// meaningful surrounding prose, or a multi-line log/stack-trace dump.
func IsStyleNoisePayload(s string, checkFence func(string) bool) bool {
	if s == "" {
		return true
	}
	if withoutURLs := strings.TrimSpace(styleBareURLRe.ReplaceAllString(s, " ")); !styleContainsLetter(withoutURLs) {
		return true
	}
	if (s[0] == '{' || s[0] == '[') && json.Valid([]byte(s)) {
		return true
	}
	if checkFence != nil && (strings.Contains(s, "```") || strings.Contains(s, "~~~")) && !checkFence(s) {
		return true
	}
	lines := strings.Split(s, "\n")
	if len(lines) >= 5 {
		logLike := 0
		for _, l := range lines {
			if styleLogPrefixRe.MatchString(l) || strings.HasPrefix(l, "panic:") || strings.HasPrefix(l, "Traceback (") {
				logLike++
			}
		}
		if logLike*2 >= len(lines) {
			return true
		}
	}
	return false
}

// CleanStyleSample normalizes an archive message and filters out links-only, raw JSON, log dumps,
// private profile lines, and privacy/PII payloads via caller-provided checks.
func CleanStyleSample(raw string, isPrivateLine, hasPrivacySignal func(string) bool, checkFence func(string) bool) (string, bool) {
	s := StripUnsafeToneControls(NormalizeToneNewlines(raw))
	s = StripStyleAttachments(s)
	rawLines := strings.Split(s, "\n")
	cleanedLines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if compact := strings.Join(strings.Fields(line), " "); compact != "" {
			cleanedLines = append(cleanedLines, compact)
		}
	}
	if len(cleanedLines) == 0 {
		return "", false
	}
	s = strings.Join(cleanedLines, "\n")
	if utf8.RuneCountInString(s) < StyleMinSampleRunes || !styleContainsLetter(s) {
		return "", false
	}
	if IsStyleNoisePayload(s, checkFence) {
		return "", false
	}
	if isPrivateLine != nil && isPrivateLine(s) {
		return "", false
	}
	if hasPrivacySignal != nil && hasPrivacySignal(NormalizeStylePrivacyText(s)) {
		return "", false
	}
	if utf8.RuneCountInString(s) > StyleMaxSampleRunes {
		s = ClipStyleBudget(s, StyleMaxSampleRunes, StyleMaxTotalBytes)
	}
	if utf8.RuneCountInString(s) < StyleMinSampleRunes || !styleContainsLetter(s) {
		return "", false
	}
	return s, true
}

func styleContainsLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// NewIsolatedStyleNonceTag generates a random nonce tag with prefix distinct from avoid and absent from texts.
func NewIsolatedStyleNonceTag(prefix string, avoid []string, texts []string) string {
	lowerAvoid := make([]string, 0, len(avoid))
	for _, a := range avoid {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			lowerAvoid = append(lowerAvoid, a)
		}
	}
	lowerTexts := make([]string, len(texts))
	for i, t := range texts {
		lowerTexts[i] = strings.ToLower(t)
	}
	var raw [8]byte
	for range 8 {
		_, _ = rand.Read(raw[:])
		tag := prefix + hex.EncodeToString(raw[:])
		low := strings.ToLower(tag)
		if slices.Contains(lowerAvoid, low) {
			continue
		}
		if !slices.ContainsFunc(lowerTexts, func(s string) bool { return strings.Contains(s, low) }) {
			return tag
		}
	}
	return prefix + hex.EncodeToString(raw[:])
}
