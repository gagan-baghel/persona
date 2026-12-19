// Package voicelint provides deterministic, model-free outbound message voice, fact, polarity, and commitment linting.
//
//persona:layer library
package voicelint

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// Option configures LintMessage behavior without exposing an exported option record.
type Option func(*lintOptions)

type lintOptions struct {
	draft           string
	source          string
	sourceOnlyFacts bool
	tier            string
	msgType         string
	pureSamples     []string
	hardBlocksOnly  bool
	allowLong       bool
}

// WithDraft sets the original draft whose URLs, mentions, incident times, and polarity are checked against out.
func WithDraft(draft string) Option {
	return func(o *lintOptions) { o.draft = draft }
}

// WithSource sets reference materials or brief facts used by the polarity, number, entity, status, and commitment guards.
func WithSource(source string) Option {
	return func(o *lintOptions) { o.source = source }
}

// WithSourceOnlyFacts treats source as background context for polarity/entity/status/commitment checks without
// requiring out to repeat every historical URL, mention, or timestamp from source (only draft is checked for those).
func WithSourceOnlyFacts() Option {
	return func(o *lintOptions) { o.sourceOnlyFacts = true }
}

// WithTier sets the relationship tier ("A".."F") used for stratified greeting and length budgets.
func WithTier(tier string) Option {
	return func(o *lintOptions) { o.tier = tier }
}

// WithMsgType sets the outbound message kind ("notify", "ask", "reply", "handoff", "announce").
func WithMsgType(msgType string) Option {
	return func(o *lintOptions) { o.msgType = msgType }
}

// WithPureSamples supplies pure hand-typed owner message samples used for stratified greeting checks.
func WithPureSamples(samples []string) Option {
	return func(o *lintOptions) { o.pureSamples = samples }
}

// WithHardBlocksOnly disables non-blocking style and length soft_hints, running only hard_blocks.
func WithHardBlocksOnly() Option {
	return func(o *lintOptions) { o.hardBlocksOnly = true }
}

// WithAllowLong suppresses ZH (>120/>260 chars) and EN (>120/>220 words) length soft hints
// while keeping all hard blocks and all other soft hints active.
func WithAllowLong(allow bool) Option {
	return func(o *lintOptions) { o.allowLong = allow }
}

// DraftSHA256 returns the canonical lowercase hex SHA-256 digest of text (CRLF/CR normalized to LF).
func DraftSHA256(text string) string {
	return proto.DraftSHA256(text)
}

var (
	codeBlockRe  = lazyre.New("(?s)```.*?```")
	inlineCodeRe = lazyre.New("`[^`\n]+`")
	atTagRe      = lazyre.New(`(?s)<at\b[^>]*>(.*?)</at>`)
	urlRe        = lazyre.New(`https?://[A-Za-z0-9\-._~:/?#@!$&'*+,;=%]+`)

	// Emoji pictographs (deliberately excludes ★ ✓ © ™ # 0-9) and common IM shortcodes.
	emojiRe = lazyre.New("[\U0001F300-\U0001F5FF\U0001F600-\U0001F64F\U0001F680-\U0001F6FF" +
		"\U0001F700-\U0001F77F\U0001F780-\U0001F7FF\U0001F800-\U0001F8FF" +
		"\U0001F900-\U0001F9FF\U0001FA00-\U0001FA6F\U0001FA70-\U0001FAFF]")
	imShortcodeRe = lazyre.New(`\[(?:微笑|呲牙|偷笑|捂脸|破涕为笑|笑哭|赞|握手|抱拳|玫瑰|加油|流泪|尴尬|害羞|比心|鼓掌|打call|机智|汗)\]`) // i18n-ignore: matches Chinese IM emoji shortcodes

	zhForbiddenMsgSymRe = lazyre.New(`[；「」“”—–！!]`) // i18n-ignore: matches discouraged Chinese chat punctuation
	enForbiddenMsgSymRe = lazyre.New(`[—–]`)

	zhHiPrefixRe    = lazyre.New(`^(?:Hi|hi)\s*\S{1,8}[，,]`) // i18n-ignore: matches Chinese greeting prefix
	zhHiSampleRe    = lazyre.New(`^(?:Hi|hi)`)
	notifyAskTailRe = lazyre.New(`(?:你看下行吗|你看行吗|可以吗|行吗)[？?]?$`) // i18n-ignore: matches trailing confirmation ask on Chinese notify

	clauseSplitRe = lazyre.New(`[。！？!?；;\n]+|[,，]\s*`) // i18n-ignore: clause delimiter punctuation
	slashDateRe   = lazyre.New(`\b(\d{1,2})/(\d{1,2})\b`)
	numTokenRe    = lazyre.New(`\d+(?:\.\d+)?`)
	zhCountUnitRe = lazyre.New(`(?:台|个|条|张|行|次|%|min|小时|天)`) // i18n-ignore: matches Chinese quantity units
	clockTimeRe   = lazyre.New(`\b\d{1,2}:\d{2}\b`)

	enTermRe       = lazyre.New(`[A-Za-z][A-Za-z0-9_.\-]{1,30}`)
	zhParticleRe   = lazyre.New(`[的地得了着过呢吧吗呀啊哈就像只都也还又再很太更最把被让给向往对和与及或]`) // i18n-ignore: strips Chinese particles for term extraction
	zhTermRe       = lazyre.New(`[\x{4e00}-\x{9fff}]{2,8}`)
	zhNegRe        = lazyre.New(`(?:并不是|不是|并非|没有|不存|不含|不涉及|不走|不用|不能|不会|不可|不需|不需要|不要|不再|无法|未能|尚未|未|无|没|非|别|不)`) // i18n-ignore: matches Chinese negation markers
	enNegRe        = lazyre.New(`(?i)(?:\b(?:not|no|never|none|without|cannot|unable|neither|nor)\b|[a-z]+n['’]t\b)`)
	clauseEntityRe = lazyre.New(`(?:[A-Za-z][A-Za-z0-9_.\-]{1,24}|[\x{4e00}-\x{9fff}]{1,4}[A-Za-z]\b|[A-Za-z][\x{4e00}-\x{9fff}]{1,4})`)
	zhEntityTrimRe = lazyre.New(`(?:影响|缩容|延迟|流量|覆盖|扫描|挂了|失败了?|共有?|约|时间|为|是|有|的)$`) // i18n-ignore: strips trailing Chinese verb/connector before numeric value

	unpromptedCommitmentPatterns = []*lazyre.Regexp{
		lazyre.New(`要不我先(?:帮你|替你|去|把)`),            // i18n-ignore: matches unprompted Chinese offer
		lazyre.New(`我先(?:帮你|替你)(?:把|改|替换|处理|删|清)`), // i18n-ignore: matches unprompted Chinese offer
		lazyre.New(`我来帮你(?:改|替换|处理|操作|删)`),         // i18n-ignore: matches unprompted Chinese offer
		lazyre.New(`我直接帮你`),                        // i18n-ignore: matches unprompted Chinese offer
		lazyre.New(`(?i)\b(?:i['’]?ll|i will|let me)\s+(?:go ahead and\s+)?(?:update|replace|modify|edit|delete|fix|change)\s+(?:your|the)\b`),
	}
)

const urlTrailChars = ".,;:!?'\")]"

var zhMsgCliches = []string{
	"还有问题随时叫我", "如有需要随时联系", "有任何问题随时", // i18n-ignore: Chinese chat cliché list
	"非常感谢", "太感谢了", "感谢！", "谢谢！", // i18n-ignore: Chinese chat cliché list
	"您好", "方便的话", "麻烦帮忙确认一下", // i18n-ignore: Chinese chat cliché list
	"核对", "实测", "闭环", // i18n-ignore: Chinese chat cliché list
}

var enMsgFillers = []string{
	"just wanted to",
	"hope this helps",
	"let me know if you have any questions",
	"please feel free to",
	"feel free to reach out",
	"don't hesitate to",
	"do not hesitate to",
	"as per our conversation",
	"kindly note that",
}

var strongStatusZH = []string{
	"已修复", "已确认", "已上线", "排查中", "已完成", "已解决", // i18n-ignore: Chinese strong status assertions
}

// Lexicalized Chinese words containing negation characters that are NOT clause negations.
var zhNonNegLexical = []string{
	"不过", "不错", "差不多", "是不是", "非常", "除非", "不仅", "不只", "不光", // i18n-ignore: lexicalized Chinese non-negations
	"不管", "不论", "不然", "不如", "不时", "不妨", "不客气", "不好意思", "不愧", // i18n-ignore: lexicalized Chinese non-negations
	"不确定", "不太", "不大", "不怎么", "不断", "不停", "不少", "不小", // i18n-ignore: lexicalized Chinese non-negations
	"没事", "没关系", "没想到", "没错", // i18n-ignore: lexicalized Chinese non-negations
}

var pendingEquivMarkers = []string{
	"待", "暂无", "尚待", // i18n-ignore: Chinese pending-state equivalence markers
	"pending", "missing", "absent", "empty",
}

var enTermStopwords = map[string]bool{
	"the": true, "this": true, "that": true, "is": true, "are": true, "was": true,
	"were": true, "be": true, "to": true, "a": true, "an": true, "of": true,
	"in": true, "on": true, "for": true, "with": true, "not": true, "no": true,
	"it": true, "we": true, "you": true, "they": true, "and": true, "or": true,
	"but": true, "just": true, "only": true, "like": true, "any": true,
}

var zhTermStopwords = map[string]bool{
	"这类": true, "这个": true, "那个": true, "什么": true, "怎么": true, "因为": true, // i18n-ignore: Chinese content-term stopwords
	"所以": true, "如果": true, "虽然": true, "但是": true, "目前": true, "现在": true, // i18n-ignore: Chinese content-term stopwords
	"今天": true, "昨天": true, "明天": true, "这边": true, "那边": true, "已经": true, // i18n-ignore: Chinese content-term stopwords
	"应该": true, "可能": true, // i18n-ignore: Chinese content-term stopwords
}

var clauseEntityStopwords = map[string]bool{
	"the": true, "this": true, "that": true, "and": true, "for": true, "with": true,
	"from": true, "failed": true, "running": true, "total": true, "needs": true, "still": true,
	"app": true, "pr": true, "mr": true, "id": true, "v1": true, "v2": true, "v3": true,
	"p0": true, "p1": true, "p2": true, "p3": true, "pod": true, "api": true, "sdk": true,
	"bot": true, "job": true, "run": true, "log": true, "doc": true, "bug": true, "fix": true,
	"cli": true, "url": true, "rds": true, "qps": true, "cpu": true, "mem": true, "tag": true,
	"sha": true, "ref": true, "env": true, "key": true, "msg": true, "uid": true, "cid": true,
	"gid": true, "tid": true, "cn": true, "sg": true, "us": true, "eu": true, "prod": true,
	"dev": true, "test": true, "ops": true, "qa": true, "rd": true, "pm": true, "ep": true,
	"tpm": true, "ui": true, "ux": true, "ai": true, "llm": true, "mcp": true, "git": true,
	"ssh": true, "http": true, "https": true, "json": true, "yaml": true, "sql": true,
	"csv": true, "pdf": true, "png": true, "jpg": true, "md": true, "go": true, "ts": true,
	"js": true, "py": true, "pat": true, "l3": true, "ticket": true, "order": true,
	"case": true, "issue": true, "item": true, "task": true, "step": true, "line": true,
	"file": true, "repo": true, "branch": true, "build": true, "node": true, "host": true,
	"port": true, "user": true, "chat": true, "group": true, "room": true, "code": true,
	"rule": true, "flag": true, "mode": true, "type": true, "kind": true, "list": true,
	"page": true, "view": true, "card": true, "form": true, "link": true, "path": true,
	"dir": true, "disk": true, "ram": true, "gpu": true, "net": true, "dns": true, "tls": true,
	"ssl": true, "tcp": true, "udp": true, "rpc": true, "grpc": true, "rest": true, "jwt": true,
	"oauth": true, "sso": true, "rbac": true, "acl": true, "kms": true, "cdn": true, "vpc": true,
	"vm": true, "k8s": true, "ci": true, "cd": true, "sla": true, "slo": true, "sli": true,
	"kpi": true, "okr": true, "eta": true, "eod": true, "wip": true, "poc": true, "rfc": true,
	"adr": true, "faq": true, "ide": true, "os": true, "ios": true, "mac": true, "win": true,
	"web": true, "apk": true, "ipa": true, "hap": true,
}

func isCJK(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIIUpper(b byte) bool {
	return b >= 'A' && b <= 'Z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlnumRune(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

func isASCIIWordByte(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b) || b == '_'
}

func isMentionHandleByte(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b) || b == '_' || b == '.' || b == '-'
}

func isMentionDelimAt(s string, pos int) bool {
	if pos >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[pos:])
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '@', '，', ',', '：', ':', '。', '；', ';', '、', '）', ')', '？', '?', '！', '!': // i18n-ignore: mention boundary punctuation
		return true
	}
	return false
}

// findMentionSpans locates @mentions using linear-time boundary lookahead parity with Python's MENTION_RE.
func findMentionSpans(s string) [][2]int {
	const zhAll = "所有人" // i18n-ignore: matches Chinese @all mention
	var spans [][2]int
	for i := 0; i < len(s); {
		if s[i] != '@' {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
			continue
		}
		restStart := i + 1
		if restStart >= len(s) {
			break
		}
		// 1. @所有人
		if strings.HasPrefix(s[restStart:], zhAll) {
			end := restStart + len(zhAll)
			if isMentionDelimAt(s, end) {
				spans = append(spans, [2]int{i, end})
				i = end
				continue
			}
		}
		// 2. ASCII handle with optional capitalized second word: [A-Za-z][A-Za-z0-9_.-]*(?: [A-Z][A-Za-z0-9_.-]*)?
		if isASCIILetter(s[restStart]) {
			j := restStart + 1
			for j < len(s) && isMentionHandleByte(s[j]) {
				j++
			}
			// Try optional second word first (greedy match with backtracking to first word).
			if j+1 < len(s) && s[j] == ' ' && isASCIIUpper(s[j+1]) {
				k := j + 2
				for k < len(s) && isMentionHandleByte(s[k]) {
					k++
				}
				if isMentionDelimAt(s, k) {
					spans = append(spans, [2]int{i, k})
					i = k
					continue
				}
			}
			if isMentionDelimAt(s, j) {
				spans = append(spans, [2]int{i, j})
				i = j
				continue
			}
		}
		// 3. 1..5 CJK characters followed by a mention boundary (greedy longest valid length).
		r0, _ := utf8.DecodeRuneInString(s[restStart:])
		if isCJK(r0) {
			var ends [5]int
			n := 0
			pos := restStart
			for n < 5 && pos < len(s) {
				r, sz := utf8.DecodeRuneInString(s[pos:])
				if !isCJK(r) {
					break
				}
				pos += sz
				ends[n] = pos
				n++
			}
			matched := false
			for idx := n - 1; idx >= 0; idx-- {
				if isMentionDelimAt(s, ends[idx]) {
					spans = append(spans, [2]int{i, ends[idx]})
					i = ends[idx]
					matched = true
					break
				}
			}
			if matched {
				continue
			}
		}
		i++
	}
	return spans
}

func findMentions(s string) []string {
	spans := findMentionSpans(s)
	if len(spans) == 0 {
		return nil
	}
	out := make([]string, 0, len(spans))
	seen := make(map[string]bool, len(spans))
	for _, sp := range spans {
		m := s[sp[0]:sp[1]]
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func stripMentions(s string) string {
	spans := findMentionSpans(s)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range spans {
		b.WriteString(s[last:sp[0]])
		last = sp[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

func extractURLs(s string) []string {
	raw := urlRe.FindAllString(s, -1)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		trimmed := strings.TrimRight(u, urlTrailChars)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func stripProtected(s string) string {
	if s == "" {
		return ""
	}
	s = codeBlockRe.ReplaceAllString(s, "")
	s = inlineCodeRe.ReplaceAllString(s, "")
	s = atTagRe.ReplaceAllString(s, "")
	s = urlRe.ReplaceAllString(s, "")
	return s
}

// DetectLanguage returns "en" when prose outside protected spans and mentions is predominantly English, else "zh".
func DetectLanguage(s string) proto.VoiceLintLang {
	clean := stripProtected(stripMentions(s))
	cjk, lat := 0, 0
	for _, r := range clean {
		if isCJK(r) {
			cjk++
		} else if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			lat++
		}
	}
	if lat >= 15 && cjk <= 2 {
		return proto.VoiceLintLangEn
	}
	return proto.VoiceLintLangZh
}

// stripCJKLatinSpaces removes single ASCII spaces strictly between CJK and ASCII alphanumeric characters (linear-time).
func stripCJKLatinSpaces(line string) (string, int) {
	if !strings.ContainsRune(line, ' ') {
		return line, 0
	}
	rs := []rune(line)
	var b strings.Builder
	b.Grow(len(line))
	removed := 0
	for i, r := range rs {
		if r == ' ' && i > 0 && i+1 < len(rs) {
			prev, next := rs[i-1], rs[i+1]
			if (isCJK(prev) && isASCIIAlnumRune(next)) || (isASCIIAlnumRune(prev) && isCJK(next)) {
				removed++
				continue
			}
		}
		b.WriteRune(r)
	}
	if removed == 0 {
		return line, 0
	}
	return b.String(), removed
}

func countCJKLatinSpaces(s string) int {
	_, n := stripCJKLatinSpaces(s)
	return n
}

func uniqueSlotPrefix(text string) string {
	prefix := "\x00VLSLOT"
	for strings.Contains(text, prefix) {
		prefix += "_"
	}
	return prefix
}

// AutoFixMessage applies ONLY zero-semantic-risk mechanical formatting fixes outside protected spans
// (fenced code blocks, inline code, <at> tags, URLs, and @mentions):
// 1. ZH only: removes single spaces between CJK and Latin/digit characters.
// 2. ZH only: strips a single trailing Chinese period at the end of message bubbles.
func AutoFixMessage(text string) (string, []proto.VoiceAutoFixCode) {
	if text == "" {
		return "", nil
	}
	lang := DetectLanguage(text)
	if lang != proto.VoiceLintLangZh {
		return text, nil
	}

	prefix := uniqueSlotPrefix(text)
	var slots []string
	stash := func(val string) string {
		idx := len(slots)
		slots = append(slots, val)
		return fmt.Sprintf("%s%d\x00", prefix, idx)
	}

	prot := codeBlockRe.ReplaceAllStringFunc(text, stash)
	prot = inlineCodeRe.ReplaceAllStringFunc(prot, stash)
	prot = atTagRe.ReplaceAllStringFunc(prot, stash)
	prot = urlRe.ReplaceAllStringFunc(prot, stash)
	// Stash @mentions with exact linear-time boundary matching.
	if mSpans := findMentionSpans(prot); len(mSpans) > 0 {
		var mb strings.Builder
		mb.Grow(len(prot))
		last := 0
		for _, sp := range mSpans {
			mb.WriteString(prot[last:sp[0]])
			mb.WriteString(stash(prot[sp[0]:sp[1]]))
			last = sp[1]
		}
		mb.WriteString(prot[last:])
		prot = mb.String()
	}

	var fixes []proto.VoiceAutoFixCode
	// 1. Remove CJK-Latin/digit spaces per line.
	lines := strings.Split(prot, "\n")
	spaceCount := 0
	for i, ln := range lines {
		fixedLn, n := stripCJKLatinSpaces(ln)
		spaceCount += n
		lines[i] = fixedLn
	}
	out := strings.Join(lines, "\n")
	if spaceCount > 0 {
		fixes = append(fixes, proto.VoiceAutoFixCodeCjkLatinSpace)
	}

	// 2. Strip a single trailing Chinese period on each message bubble (separated by "\n---\n").
	const zhPeriod = "。"        // i18n-ignore: matches Chinese trailing period
	const zhDoublePeriod = "。。" // i18n-ignore: preserves doubled Chinese period
	bubbles := strings.Split(out, "\n---\n")
	stripped := 0
	for i, b := range bubbles {
		trimmed := strings.TrimRightFunc(b, unicode.IsSpace)
		if strings.HasSuffix(trimmed, zhPeriod) && !strings.HasSuffix(trimmed, zhDoublePeriod) {
			bubbles[i] = strings.TrimSuffix(trimmed, zhPeriod)
			stripped++
		}
	}
	if stripped > 0 {
		out = strings.Join(bubbles, "\n---\n")
		fixes = append(fixes, proto.VoiceAutoFixCodeTrailingPeriod)
	}

	if len(slots) == 0 {
		return out, fixes
	}
	var restored strings.Builder
	restored.Grow(len(text))
	restoreSlotsLinear(&restored, out, prefix, slots, 0)
	return restored.String(), fixes
}

// restoreSlotsLinear expands stashed slot markers in O(N) time and memory,
// handling any nested slot markers with bounded recursion depth.
func restoreSlotsLinear(dst *strings.Builder, s, prefix string, slots []string, depth int) {
	if depth > 8 || !strings.Contains(s, prefix) {
		dst.WriteString(s)
		return
	}
	pLen := len(prefix)
	for i := 0; i < len(s); {
		rel := strings.Index(s[i:], prefix)
		if rel < 0 {
			dst.WriteString(s[i:])
			return
		}
		dst.WriteString(s[i : i+rel])
		pos := i + rel + pLen
		j := pos
		idx := 0
		valid := false
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			valid = true
			if idx <= len(slots) {
				idx = idx*10 + int(s[j]-'0')
			}
			j++
		}
		if valid && j < len(s) && s[j] == '\x00' && idx >= 0 && idx < len(slots) {
			restoreSlotsLinear(dst, slots[idx], prefix, slots, depth+1)
			i = j + 1
			continue
		}
		dst.WriteString(prefix)
		i = pos
	}
}

// normalizeThousandsCommas strips commas between a digit and a 3-digit group ending at a word boundary
// (exact linear-time parity with Python's `(?<=\d),(?=\d{3}\b)`).
func normalizeThousandsCommas(s string) string {
	if !strings.ContainsRune(s, ',') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == ',' && i > 0 && isASCIIDigit(s[i-1]) &&
			i+3 < len(s) && isASCIIDigit(s[i+1]) && isASCIIDigit(s[i+2]) && isASCIIDigit(s[i+3]) &&
			(i+4 == len(s) || !isASCIIWordByte(s[i+4])) {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// findStandaloneNumbers locates standalone numbers not embedded in alphanumeric identifiers like P1 or DEV-X100
// (exact linear-time parity with Python's `(?<![A-Za-z0-9_\-])\d+(?:\.\d+)?(?![A-Za-z_])`).
func findStandaloneNumbers(s string) [][2]int {
	var spans [][2]int
	for i := 0; i < len(s); {
		if !isASCIIDigit(s[i]) {
			i++
			continue
		}
		start := i
		for i < len(s) && isASCIIDigit(s[i]) {
			i++
		}
		if i < len(s) && s[i] == '.' && i+1 < len(s) && isASCIIDigit(s[i+1]) {
			i++
			for i < len(s) && isASCIIDigit(s[i]) {
				i++
			}
		}
		end := i
		// Preceding byte must not be [A-Za-z0-9_\-].
		if start > 0 {
			prev := s[start-1]
			if isASCIIWordByte(prev) || prev == '-' {
				continue
			}
		}
		// Following byte must not be [A-Za-z_].
		if end < len(s) {
			next := s[end]
			if isASCIILetter(next) || next == '_' {
				continue
			}
		}
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

func splitClauses(text string) []string {
	clean := normalizeThousandsCommas(stripProtected(text))
	raw := clauseSplitRe.Split(clean, -1)
	var out []string
	for _, c := range raw {
		if t := strings.TrimSpace(c); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// maskLexicalNonNeg replaces each lexicalized Chinese non-negation word with ASCII spaces of the EXACT SAME
// byte length, preserving UTF-8 byte offsets for regex matches against the original clause.
func maskLexicalNonNeg(clause string) string {
	res := clause
	for _, w := range zhNonNegLexical {
		if strings.Contains(res, w) {
			res = strings.ReplaceAll(res, w, strings.Repeat(" ", len(w)))
		}
	}
	return res
}

func takeRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func extractContentTerms(fragment string) []string {
	var terms []string
	seen := map[string]bool{}
	add := func(t string) {
		if len(terms) >= 5 || seen[t] {
			return
		}
		seen[t] = true
		terms = append(terms, t)
	}

	for _, tok := range enTermRe.FindAllString(fragment, -1) {
		tok = strings.Trim(tok, ".-")
		if len(tok) >= 2 {
			low := strings.ToLower(tok)
			if !enTermStopwords[low] {
				add(low)
			}
		}
	}
	zhClean := zhParticleRe.ReplaceAllString(fragment, " ")
	for _, chunk := range zhTermRe.FindAllString(zhClean, -1) {
		if !zhTermStopwords[chunk] {
			add(chunk)
		}
	}
	return terms
}

type negAnchor struct {
	lang   proto.VoiceLintLang
	neg    string
	terms  []string
	clause string
}

func extractNegationAnchors(text string) []negAnchor {
	var anchors []negAnchor
	for _, clause := range splitClauses(text) {
		masked := maskLexicalNonNeg(clause)
		for _, loc := range zhNegRe.FindAllStringIndex(masked, -1) {
			after := takeRunes(clause[loc[1]:], 20)
			if terms := extractContentTerms(after); len(terms) > 0 {
				anchors = append(anchors, negAnchor{
					lang:   proto.VoiceLintLangZh,
					neg:    clause[loc[0]:loc[1]],
					terms:  terms,
					clause: takeRunes(clause, 80),
				})
			}
		}
		for _, loc := range enNegRe.FindAllStringIndex(clause, -1) {
			after := takeRunes(clause[loc[1]:], 45)
			if terms := extractContentTerms(after); len(terms) > 0 {
				anchors = append(anchors, negAnchor{
					lang:   proto.VoiceLintLangEn,
					neg:    clause[loc[0]:loc[1]],
					terms:  terms,
					clause: takeRunes(clause, 100),
				})
			}
		}
	}
	return anchors
}

func clauseHasNeg(clause string) bool {
	return zhNegRe.MatchString(maskLexicalNonNeg(clause)) || enNegRe.MatchString(clause)
}

func normNumbers(txt string) map[string]bool {
	t := atTagRe.ReplaceAllString(txt, "")
	t = urlRe.ReplaceAllString(t, "")
	t = normalizeThousandsCommas(t)
	t = slashDateRe.ReplaceAllString(t, "$1-$2")
	nums := numTokenRe.FindAllString(t, -1)
	out := make(map[string]bool, len(nums))
	for _, n := range nums {
		out[n] = true
	}
	return out
}

type entityNumPair struct {
	entity string
	num    string
	clause string
}

// isLongNumericID reports whether num (after comma normalization) is a pure integer ID of 6+ digits
// (such as ticket, request, or application IDs) that must not trigger ENTITY_NUM_SWAP.
func isLongNumericID(num string) bool {
	if len(num) < 6 {
		return false
	}
	for i := 0; i < len(num); i++ {
		if !isASCIIDigit(num[i]) {
			return false
		}
	}
	return true
}

func extractClauseEntityNums(txt string) []entityNumPair {
	norm := atTagRe.ReplaceAllString(txt, "")
	norm = urlRe.ReplaceAllString(norm, "")
	norm = normalizeThousandsCommas(norm)
	norm = slashDateRe.ReplaceAllString(norm, "$1-$2")
	var pairs []entityNumPair
	for _, cl := range splitClauses(norm) {
		numSpans := findStandaloneNumbers(cl)
		if len(numSpans) == 0 {
			continue
		}
		firstNum := cl[numSpans[0][0]:numSpans[0][1]]
		if isLongNumericID(firstNum) {
			continue
		}
		prefix := strings.TrimSpace(cl[:numSpans[0][0]])
		if prefix == "" {
			continue
		}
		rawEnts := clauseEntityRe.FindAllString(prefix, -1)
		var ents []string
		for _, e := range rawEnts {
			if !clauseEntityStopwords[strings.ToLower(e)] {
				ents = append(ents, e)
			}
		}
		if len(rawEnts) == 0 {
			zhPre := strings.TrimSpace(zhEntityTrimRe.ReplaceAllString(prefix, ""))
			rc := utf8.RuneCountInString(zhPre)
			if rc >= 2 && rc <= 8 && !clauseEntityStopwords[strings.ToLower(zhPre)] {
				ents = []string{zhPre}
			}
		}
		if len(ents) > 0 {
			pairs = append(pairs, entityNumPair{
				entity: strings.ToLower(ents[0]),
				num:    firstNum,
				clause: takeRunes(cl, 100),
			})
		}
	}
	return pairs
}

func hasListIndexLine(out, digit string) bool {
	if len(digit) != 1 || digit[0] < '1' || digit[0] > '9' {
		return false
	}
	prefix := digit + ". "
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
		if len(trimmed) >= 3 && trimmed[0] == digit[0] && trimmed[1] == '.' {
			r, _ := utf8.DecodeRuneInString(trimmed[2:])
			if unicode.IsSpace(r) {
				return true
			}
		}
	}
	return false
}

func checkPolarityAndFacts(source, out, draft string, sourceOnlyFacts bool) ([]proto.VoiceLintHardBlock, []proto.VoiceLintSoftHint) {
	var blocks []proto.VoiceLintHardBlock
	var softHints []proto.VoiceLintSoftHint
	base := draft
	if base == "" && !sourceOnlyFacts {
		base = source
	}
	fullSrc := strings.TrimSpace(base + "\n" + source)

	// 1. URL & @mention / <at> integrity (relative to base draft).
	if base != "" {
		seenURL := map[string]bool{}
		for _, u := range extractURLs(base) {
			if seenURL[u] {
				continue
			}
			seenURL[u] = true
			if !strings.Contains(out, u) {
				blocks = append(blocks, proto.VoiceLintHardBlock{
					Code: proto.VoiceLintHardBlockCodeMISSINGURL,
					Msg:  "Missing URL from draft: " + u,
				})
			}
		}
		for _, m := range findMentions(base) {
			if !strings.Contains(out, m) {
				blocks = append(blocks, proto.VoiceLintHardBlock{
					Code: proto.VoiceLintHardBlockCodeMISSINGMENTION,
					Msg:  "Missing mention from draft: " + m,
				})
			}
		}
		seenAt := map[string]bool{}
		for _, sub := range atTagRe.FindAllStringSubmatch(base, -1) {
			tag, display := sub[0], strings.TrimSpace(sub[1])
			if seenAt[tag] {
				continue
			}
			seenAt[tag] = true
			if !strings.Contains(out, tag) && (display == "" || !strings.Contains(out, "@"+display)) {
				label := tag
				if display != "" {
					label = "@" + display
				}
				blocks = append(blocks, proto.VoiceLintHardBlock{
					Code: proto.VoiceLintHardBlockCodeMISSINGMENTION,
					Msg:  "Missing mention from draft: " + label,
				})
			}
		}
	}

	// Source-anchored guards run only when a reference source or original draft is present.
	if fullSrc != "" {
		// 2. Source-anchored negation / polarity drop or swap guard.
		outClauses := splitClauses(out)
		outLower := make([]string, len(outClauses))
		outHasNeg := make([]bool, len(outClauses))
		for i, oc := range outClauses {
			outLower[i] = strings.ToLower(oc)
			outHasNeg[i] = clauseHasNeg(oc)
		}
		seenWarn := map[string]bool{}
		for _, anc := range extractNegationAnchors(fullSrc) {
			for _, term := range anc.terms {
				if utf8.RuneCountInString(term) < 2 {
					continue
				}
				key := anc.neg + "\x00" + term
				if seenWarn[key] {
					continue
				}
				firstMatch := -1
				anyNeg := false
				for i, oc := range outClauses {
					matched := false
					if anc.lang == proto.VoiceLintLangEn {
						matched = strings.Contains(outLower[i], term)
					} else {
						matched = strings.Contains(oc, term)
					}
					if matched {
						if firstMatch < 0 {
							firstMatch = i
						}
						if outHasNeg[i] {
							anyNeg = true
							break
						}
					}
				}
				if firstMatch < 0 || anyNeg {
					continue
				}
				firstOut := outClauses[firstMatch]
				firstOutLow := outLower[firstMatch]
				pendingEquiv := false
				for _, w := range pendingEquivMarkers {
					if strings.Contains(firstOut, w) || strings.Contains(firstOutLow, w) {
						pendingEquiv = true
						break
					}
				}
				if pendingEquiv {
					continue
				}
				seenWarn[key] = true
				blocks = append(blocks, proto.VoiceLintHardBlock{
					Code:         proto.VoiceLintHardBlockCodePOLARITYFLIP,
					Msg:          fmt.Sprintf("Possible dropped negation (%s) on %q.", anc.neg, term),
					SourceClause: anc.clause,
					OutClause:    takeRunes(firstOut, 100),
				})
				break
			}
		}

		// 3. Reverse check: newly fabricated negation in out on a positive source target.
		srcClauses := splitClauses(fullSrc)
		srcLower := make([]string, len(srcClauses))
		srcHasNeg := make([]bool, len(srcClauses))
		for i, sc := range srcClauses {
			srcLower[i] = strings.ToLower(sc)
			srcHasNeg[i] = clauseHasNeg(sc)
		}
		for _, anc := range extractNegationAnchors(out) {
			for _, term := range anc.terms {
				if utf8.RuneCountInString(term) < 2 {
					continue
				}
				key := "NEW_NEG\x00" + term
				if seenWarn[key] {
					continue
				}
				firstMatch := -1
				anyNeg := false
				for i, sc := range srcClauses {
					matched := false
					if anc.lang == proto.VoiceLintLangEn {
						matched = strings.Contains(srcLower[i], term)
					} else {
						matched = strings.Contains(sc, term)
					}
					if matched {
						if firstMatch < 0 {
							firstMatch = i
						}
						if srcHasNeg[i] {
							anyNeg = true
							break
						}
					}
				}
				if firstMatch >= 0 && !anyNeg {
					// Skip harmless Chinese conversational question endings such as "...不" / "...不？".
					if anc.neg == "不" && (strings.HasSuffix(anc.clause, "不") || strings.HasSuffix(anc.clause, "不？") || strings.HasSuffix(anc.clause, "不?")) { // i18n-ignore: matches Chinese question tag
						continue
					}
					seenWarn[key] = true
					blocks = append(blocks, proto.VoiceLintHardBlock{
						Code:         proto.VoiceLintHardBlockCodeFABRICATEDNEGATION,
						Msg:          fmt.Sprintf("Draft introduces negation (%s) on %q, which was positive in source.", anc.neg, term),
						SourceClause: takeRunes(srcClauses[firstMatch], 100),
						OutClause:    anc.clause,
					})
					break
				}
			}
		}

		// 4. Normalized number integrity + Entity-Number swap detection.
		srcNums := normNumbers(fullSrc)
		outNums := normNumbers(out)
		var addedNums []string
		for n := range outNums {
			if !srcNums[n] {
				addedNums = append(addedNums, n)
			}
		}
		slices.Sort(addedNums)
		hasCountUnit := zhCountUnitRe.MatchString(out)
		for _, n := range addedNums {
			if len(n) > 1 || hasCountUnit {
				if hasListIndexLine(out, n) {
					continue
				}
				parts := strings.Split(n, ".")
				allPartsKnown := true
				for _, p := range parts {
					if !srcNums[p] {
						allPartsKnown = false
						break
					}
				}
				if !allPartsKnown {
					blocks = append(blocks, proto.VoiceLintHardBlock{
						Code: proto.VoiceLintHardBlockCodeNEWNUMBER,
						Msg:  "Number not present in source: " + n,
					})
				}
			}
		}

		srcPairs := map[string]map[string]bool{}
		srcPairClause := map[string]string{}
		for _, p := range extractClauseEntityNums(fullSrc) {
			if srcPairs[p.entity] == nil {
				srcPairs[p.entity] = map[string]bool{}
			}
			srcPairs[p.entity][p.num] = true
			if srcPairClause[p.entity] == "" {
				srcPairClause[p.entity] = p.clause
			}
		}
		for _, p := range extractClauseEntityNums(out) {
			bound, ok := srcPairs[p.entity]
			if ok && !bound[p.num] && srcNums[p.num] {
				var expected []string
				for k := range bound {
					expected = append(expected, k)
				}
				slices.Sort(expected)
				softHints = append(softHints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeENTITYNUMSWAP,
					Msg:  fmt.Sprintf("Possible swapped number for %q: source has %s, draft has %s.", p.entity, strings.Join(expected, "/"), p.num),
				})
			}
		}

		// 5. Fabricated strong status claims (calibrated advisory soft hint).
		for _, st := range strongStatusZH {
			if strings.Contains(out, st) && !strings.Contains(fullSrc, st) {
				softHints = append(softHints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeNEWSTATUS,
					Msg:  fmt.Sprintf("Status claim %q not found in source.", st),
				})
			}
		}
	}

	// 6. Unprompted commitment guard (runs both with and without source).
	for _, pat := range unpromptedCommitmentPatterns {
		if loc := pat.FindStringIndex(out); loc != nil && !pat.MatchString(fullSrc) {
			matched := out[loc[0]:loc[1]]
			blocks = append(blocks, proto.VoiceLintHardBlock{
				Code:      proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT,
				Msg:       fmt.Sprintf("Possible unprompted commitment or offer to act on someone else's asset (%q).", matched),
				OutClause: takeRunes(strings.TrimSpace(out[loc[0]:]), 100),
			})
		}
	}

	// 7. Incident clock-time preservation.
	if base != "" && (strings.Contains(base, "影响时间") || strings.Contains(base, "异常")) { // i18n-ignore: matches Chinese incident notice markers
		seenTime := map[string]bool{}
		for _, t := range clockTimeRe.FindAllString(base, -1) {
			if seenTime[t] {
				continue
			}
			seenTime[t] = true
			if !strings.Contains(out, t) {
				blocks = append(blocks, proto.VoiceLintHardBlock{
					Code: proto.VoiceLintHardBlockCodeMISSINGTIME,
					Msg:  "Missing incident timestamp from draft: " + t,
				})
			}
		}
	}

	return blocks, softHints
}

// LintMessage runs deterministic outbound message checks and returns a VoiceLintReport.
func LintMessage(out string, opts ...Option) proto.VoiceLintReport {
	var cfg lintOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	lang := DetectLanguage(out)
	hardBlocks, factHints := checkPolarityAndFacts(cfg.source, out, cfg.draft, cfg.sourceOnlyFacts)
	report := proto.VoiceLintReport{
		Lang:       lang,
		HardBlocks: hardBlocks,
	}
	if cfg.hardBlocksOnly {
		return report
	}

	clean := strings.TrimSpace(stripProtected(out))
	hints := factHints

	// Emoji check (both zh & en).
	em := append(emojiRe.FindAllString(clean, -1), imShortcodeRe.FindAllString(clean, -1)...)
	if len(em) > 0 {
		sample := em
		if len(sample) > 4 {
			sample = sample[:4]
		}
		hints = append(hints, proto.VoiceLintSoftHint{
			Code: proto.VoiceLintSoftHintCodeEMOJI,
			Msg:  fmt.Sprintf("Contains emoji (%s); consider removing in work messages.", strings.Join(sample, "")),
		})
	}

	if lang == proto.VoiceLintLangZh {
		var hitCliches []string
		for _, c := range zhMsgCliches {
			if strings.Contains(clean, c) {
				hitCliches = append(hitCliches, c)
			}
		}
		if len(hitCliches) > 0 {
			if len(hitCliches) > 6 {
				hitCliches = hitCliches[:6]
			}
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeZHMSGCLICHE,
				Msg:  "Contains formulaic phrasing: " + strings.Join(hitCliches, ", "),
			})
		}

		hasTrailingPeriod := false
		for _, b := range strings.Split(clean, "\n---\n") {
			if tb := strings.TrimSpace(b); tb != "" && strings.HasSuffix(tb, "。") { // i18n-ignore: matches Chinese trailing period
				hasTrailingPeriod = true
				break
			}
		}
		if hasTrailingPeriod {
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeTRAILINGPERIOD,
				Msg:  "Message bubble ends with a trailing period.",
			})
		}

		rawLocs := zhForbiddenMsgSymRe.FindAllStringIndex(clean, -1)
		var rawSyms []string
		for _, loc := range rawLocs {
			sym := clean[loc[0]:loc[1]]
			if sym == enDash && isRangeEnDash(clean, loc[0]) {
				continue
			}
			rawSyms = append(rawSyms, sym)
		}
		if len(rawSyms) > 0 {
			slices.Sort(rawSyms)
			rawSyms = slices.Compact(rawSyms)
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeFORBIDDENSYM,
				Msg:  fmt.Sprintf("Contains discouraged message punctuation (%s).", strings.Join(rawSyms, "")),
			})
		}

		parenPairs := min(strings.Count(clean, "（"), strings.Count(clean, "）")) // i18n-ignore: counts full-width parentheses pairs
		if parenPairs >= 2 {
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeEXCESSPARENS,
				Msg:  fmt.Sprintf("Contains %d parenthetical asides; consider shorter direct sentences.", parenPairs),
			})
		}

		noMentions := stripMentions(clean)
		if spaces := countCJKLatinSpaces(noMentions); spaces >= 4 {
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeCJKLATINSPACE,
				Msg:  fmt.Sprintf("Contains %d CJK-Latin spaces.", spaces),
			})
		}

		if zhHiPrefixRe.MatchString(clean) {
			pureHi := 0
			for _, s := range cfg.pureSamples {
				if zhHiSampleRe.MatchString(strings.TrimSpace(s)) {
					pureHi++
				}
			}
			if cfg.tier == "A" || cfg.tier == "B" || (len(cfg.pureSamples) >= 4 && pureHi == 0) {
				hints = append(hints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeREDUNDANTHI,
					Msg:  "Greeting prefix is rarely used in this relationship tier.",
				})
			}
		}

		if cfg.msgType == "notify" && notifyAskTailRe.MatchString(clean) {
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeNOTIFYASKTAIL,
				Msg:  "Status notification ends with an unnecessary confirmation question.",
			})
		}

		zhLen := 0
		for _, r := range noMentions {
			if !unicode.IsSpace(r) {
				zhLen++
			}
		}
		if !cfg.allowLong && cfg.tier != "F" && cfg.msgType != "announce" {
			if zhLen > 260 {
				hints = append(hints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeZHMSGTOOLONG,
					Msg:  fmt.Sprintf("Message is %d characters (>260); consider sending a short summary with a link.", zhLen),
				})
			} else if zhLen > 120 {
				hints = append(hints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeZHMSGLONG,
					Msg:  fmt.Sprintf("Message is %d characters (>120); consider trimming background details.", zhLen),
				})
			}
		}
	} else {
		// English IM checks (Chinese rules never run on English messages).
		low := strings.ToLower(clean)
		var enHits []string
		for _, c := range enMsgFillers {
			if strings.Contains(low, c) {
				enHits = append(enHits, c)
			}
		}
		if len(enHits) > 0 {
			if len(enHits) > 4 {
				enHits = enHits[:4]
			}
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeENMSGFILLER,
				Msg:  "English filler phrases: " + strings.Join(enHits, ", "),
			})
		}

		enLocs := enForbiddenMsgSymRe.FindAllStringIndex(clean, -1)
		var enSyms []string
		for _, loc := range enLocs {
			sym := clean[loc[0]:loc[1]]
			if sym == enDash && isRangeEnDash(clean, loc[0]) {
				continue
			}
			enSyms = append(enSyms, sym)
		}
		if len(enSyms) > 0 {
			slices.Sort(enSyms)
			enSyms = slices.Compact(enSyms)
			hints = append(hints, proto.VoiceLintSoftHint{
				Code: proto.VoiceLintSoftHintCodeENDASH,
				Msg:  fmt.Sprintf("Contains typographic dash (%s); replace with comma, colon, or hyphen.", strings.Join(enSyms, "")),
			})
		}

		enWords := len(strings.Fields(stripMentions(clean)))
		if !cfg.allowLong && cfg.tier != "F" && cfg.msgType != "announce" {
			if enWords > 220 {
				hints = append(hints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeENMSGTOOLONG,
					Msg:  fmt.Sprintf("English message is %d words (>220); move details to a doc or thread.", enWords),
				})
			} else if enWords > 120 {
				hints = append(hints, proto.VoiceLintSoftHint{
					Code: proto.VoiceLintSoftHintCodeENMSGLONG,
					Msg:  fmt.Sprintf("English message is %d words (>120); verify every line is needed.", enWords),
				})
			}
		}
	}

	report.SoftHints = hints
	return report
}
