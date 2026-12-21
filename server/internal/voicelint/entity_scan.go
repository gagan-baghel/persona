package voicelint

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

// EntityOption configures ScanEntityIDs without exposing an exported option record.
type EntityOption func(*entityScanConfig)

type entityScanConfig struct {
	// audience is a forward-compatible surface context reserved for future audience-scoped rules.
	audience       string
	autolinks      map[string]bool
	handlePrefixes []string
	humanRefs      map[string]bool
}

// WithEntityAudience records the target surface audience (for example "im", "doc", "code_review", or "email")
// as a forward-compatible context option reserved for future audience-scoped rules.
func WithEntityAudience(audience string) EntityOption {
	return func(cfg *entityScanConfig) {
		cfg.audience = strings.ToLower(strings.TrimSpace(audience))
	}
}

// WithAutolinks registers connector-supported autolink prefixes (for example "!" or "#") so references
// that the destination platform renders as clickable links are exempted.
func WithAutolinks(prefixes []string) EntityOption {
	return func(cfg *entityScanConfig) {
		if len(prefixes) == 0 {
			return
		}
		if cfg.autolinks == nil {
			cfg.autolinks = map[string]bool{}
		}
		for _, p := range prefixes {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				cfg.autolinks[trimmed] = true
			}
		}
	}
}

// WithHandlePrefixes registers connector-specific opaque handle prefixes (for example "ch_" or "usr_").
// Core rules intentionally carry no hardcoded IM-vendor handle prefixes.
func WithHandlePrefixes(prefixes []string) EntityOption {
	return func(cfg *entityScanConfig) {
		for _, p := range prefixes {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				cfg.handlePrefixes = append(cfg.handlePrefixes, trimmed)
			}
		}
	}
}

// WithHumanRefs supplies identifiers or handles originating from the current human prompt or recent
// human thread messages so echoing them back is exempted.
func WithHumanRefs(refs []string) EntityOption {
	return func(cfg *entityScanConfig) {
		if len(refs) == 0 {
			return
		}
		if cfg.humanRefs == nil {
			cfg.humanRefs = map[string]bool{}
		}
		for _, r := range refs {
			trimmed := strings.TrimSpace(r)
			if trimmed == "" {
				continue
			}
			cfg.humanRefs[trimmed] = true
			cfg.humanRefs[strings.ToLower(trimmed)] = true
		}
	}
}

type textSpan struct {
	start int
	end   int
}

type candidateToken struct {
	start int
	end   int
	raw   string
}

var urlEntityQueryKeys = map[string]bool{
	"id":           true,
	"issue":        true,
	"issue_id":     true,
	"ticket":       true,
	"ticket_id":    true,
	"task":         true,
	"task_id":      true,
	"item":         true,
	"item_id":      true,
	"work_item":    true,
	"work_item_id": true,
	"doc":          true,
	"doc_id":       true,
	"node":         true,
	"cluster":      true,
	"cluster_id":   true,
	"mr":           true,
	"pr":           true,
	"job":          true,
	"job_id":       true,
	"run":          true,
	"run_id":       true,
	"deploy":       true,
	"deploy_id":    true,
	"order":        true,
	"order_id":     true,
	"record":       true,
	"change":       true,
	"review":       true,
	"alert":        true,
	"incident":     true,
	"project":      true,
	"pipeline":     true,
	"build":        true,
	"release":      true,
}

var diagnosticIDLabels = []string{
	"correlation_id",
	"correlation-id",
	"correlation id",
	"correlationid",
	"x-correlation-id",
	"x-request-id",
	"x-trace-id",
	"x-log-id",
	"request_id",
	"request-id",
	"request id",
	"requestid",
	"trace_id",
	"trace-id",
	"trace id",
	"traceid",
	"span_id",
	"span-id",
	"span id",
	"spanid",
	"req_id",
	"req-id",
	"req id",
	"reqid",
	"log_id",
	"log-id",
	"log id",
	"logid",
}

var englishEntityLabels = map[string]bool{
	"issue":        true,
	"issue_id":     true,
	"ticket":       true,
	"ticket_id":    true,
	"task":         true,
	"task_id":      true,
	"cluster":      true,
	"cluster_id":   true,
	"service":      true,
	"service_id":   true,
	"project":      true,
	"project_id":   true,
	"doc":          true,
	"doc_id":       true,
	"app":          true,
	"app_id":       true,
	"job":          true,
	"job_id":       true,
	"topic":        true,
	"topic_id":     true,
	"cid":          true,
	"sid":          true,
	"deploy":       true,
	"deploy_id":    true,
	"pipeline":     true,
	"pipeline_id":  true,
	"alert":        true,
	"alert_id":     true,
	"incident":     true,
	"incident_id":  true,
	"workflow":     true,
	"workflow_id":  true,
	"pr":           true,
	"mr":           true,
	"work_item":    true,
	"work_item_id": true,
	"item":         true,
	"item_id":      true,
	"order":        true,
	"order_id":     true,
	"change":       true,
	"change_id":    true,
	"release":      true,
	"release_id":   true,
	"review":       true,
	"review_id":    true,
	"record":       true,
	"record_id":    true,
	"run":          true,
	"run_id":       true,
	"build":        true,
	"build_id":     true,
	"case":         true,
	"case_id":      true,
	"bug":          true,
	"bug_id":       true,
	"node":         true,
	"node_id":      true,
	"id":           true,
}

var cjkEntityLabels = []string{
	"发布单", "审批单", "变更单", "告警单", "事件单", "构建单", "评审单", // i18n-ignore: CJK entity label patterns
	"工单号", "任务号", "需求号", "缺陷号", "发布号", "集群号", "服务号", // i18n-ignore: CJK entity label patterns
	"项目号", "应用号", "流水线", // i18n-ignore: CJK entity label patterns
	"需求", "缺陷", "集群", "服务", "项目", "任务", "应用", "工单", // i18n-ignore: CJK entity label patterns
	"单号", "文档", "议题", "用例", "频道", "会话", "群组", "群号", "记录", "订单", // i18n-ignore: CJK entity label patterns
}

var buildVersionENKeywords = map[string]bool{
	"v":       true,
	"ver":     true,
	"version": true,
	"build":   true,
	"release": true,
	"pkg":     true,
	"app":     true,
	"sdk":     true,
}

var buildVersionCJKKeywords = []string{
	"版本号", "版本", "构建", // i18n-ignore: CJK version/build context keywords
}

var timestampENKeywords = map[string]bool{
	"ts":        true,
	"timestamp": true,
	"epoch":     true,
	"unix":      true,
	"time":      true,
}

var cjkQuantityUnits = []string{
	"毫秒", "微秒", "纳秒", "字节", "分钟", "小时", // i18n-ignore: CJK quantity unit suffixes
	"条", "次", "行", "个", "人", "台", "核", "元", "块", "万", "亿", // i18n-ignore: CJK quantity unit suffixes
}

var cjkStrictQuantityUnits = []string{
	"毫秒", "微秒", "纳秒", "字节", "分钟", "小时", // i18n-ignore: strict CJK measurement/count units
	"条", "次", // i18n-ignore: strict CJK count units
}

var cjkQuantityFalsePrefixes = []string{
	"条件", "条款", "核心", "核对", "核查", "核实", // i18n-ignore: CJK non-unit compounds starting with unit chars
	"个人", "个体", "个别", "人员", "人工", "人力", "人手", "人群", "人均", // i18n-ignore: CJK non-unit compounds starting with unit chars
	"行为", "行业", "行程", "行不行", // i18n-ignore: CJK non-unit compounds starting with unit chars
	"台账", "次日", "次要", "元数据", "元素", "块存储", "万一", // i18n-ignore: CJK non-unit compounds starting with unit chars
}

var asciiStrictMeasurementUnits = map[string]bool{
	"ms": true, "us": true, "ns": true,
	"sec": true, "secs": true, "second": true, "seconds": true,
	"min": true, "mins": true, "minute": true, "minutes": true,
	"hr": true, "hrs": true, "hour": true, "hours": true,
	"kb": true, "mb": true, "gb": true, "tb": true, "pb": true,
	"kib": true, "mib": true, "gib": true, "tib": true,
	"bytes": true,
	"qps":   true, "rps": true, "tps": true, "ops": true,
	"usd": true, "cny": true, "rmb": true, "eur": true, "gbp": true, "jpy": true,
}

var asciiQuantityUnits = map[string]bool{
	"ms": true, "us": true, "ns": true,
	"sec": true, "secs": true, "second": true, "seconds": true, "s": true,
	"min": true, "mins": true, "minute": true, "minutes": true,
	"hr": true, "hrs": true, "hour": true, "hours": true,
	"b": true, "kb": true, "mb": true, "gb": true, "tb": true, "pb": true,
	"kib": true, "mib": true, "gib": true, "tib": true,
	"bytes":    true,
	"rows":     true,
	"items":    true,
	"records":  true,
	"lines":    true,
	"users":    true,
	"requests": true, "reqs": true,
	"qps": true, "rps": true, "tps": true, "ops": true,
	"calls":   true,
	"tasks":   true,
	"jobs":    true,
	"files":   true,
	"commits": true,
	"tokens":  true,
	"msgs":    true, "messages": true,
	"events":  true,
	"queries": true,
	"errors":  true,
	"hits":    true, "misses": true,
	"keys":  true,
	"nodes": true,
	"pods":  true,
	"cores": true,
	"usd":   true, "cny": true, "rmb": true, "eur": true, "gbp": true, "jpy": true,
}

var leadingCurrencyCodes = map[string]bool{
	"usd": true, "cny": true, "rmb": true, "eur": true, "gbp": true, "jpy": true,
}

var transitionArrowConnectors = []string{
	"-->", "->", "=>", "→", "⇒", // i18n-ignore: ticket transition arrows
	"replaced by", "was replaced by", "is replaced by",
	"superseded by", "was superseded by", "is superseded by",
	"migrated to", "was migrated to", "moved to",
	"替换为", "变更为", "迁移到", "迁到", "改为", // i18n-ignore: CJK ticket transition connectors
}

var transitionOldCJK = []string{
	"旧工单", "原工单", "老工单", "旧需求", "原需求", "旧任务", "原任务", "旧集群", "原集群", "旧号", "原号", "旧单", "原单", "老单", // i18n-ignore: CJK old-ticket cues
}

var transitionNewCJK = []string{
	"新工单", "新需求", "新任务", "新集群", "新号", "新单", // i18n-ignore: CJK new-ticket cues
}

var transitionOldEN = map[string]bool{
	"old":      true,
	"previous": true,
	"former":   true,
	"legacy":   true,
}

var transitionNewEN = map[string]bool{
	"new":         true,
	"replacement": true,
}

var scanInputNormalizer = strings.NewReplacer(
	"\r\n", "\n",
	"\r", "\n",
	"\u00a0", " ",
	"\u200b", "",
	"\u200c", "",
	"\u200d", "",
	"\ufeff", "",
)

// ScanEntityIDs scans outbound prose for raw or redundant entity identifiers using a deterministic
// token scanner and exempt-span masker. It returns anonymous, code-sorted VoiceLintObservation counts
// (or nil when clean) without storing any raw matched identifiers.
func ScanEntityIDs(text string, opts ...EntityOption) []proto.VoiceLintObservation {
	s := scanInputNormalizer.Replace(text)
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var cfg entityScanConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cfg.handlePrefixes = normalizeHandlePrefixes(cfg.handlePrefixes)

	masked := make([]bool, len(s))

	// 1. Mask fenced code blocks (``` and ~~~, including unclosed fences to EOF).
	maskFencedCodeBlocks(s, masked)

	// 2. Mask inline code spans (`...`), EXCEPT backtick-laundered bare entity identifiers.
	maskInlineCodeSpans(s, masked, cfg.handlePrefixes)

	// 3. Mask <at ...>...</at> tags.
	maskAtTags(s, masked)

	// 4. Mask URLs (proper rune boundary scanner) and extract entity-bearing URL IDs.
	urlEntityTokens, urlMRTokens := maskURLsAndExtractIDs(s, masked, cfg.handlePrefixes)

	// 5. Mask email addresses.
	maskEmails(s, masked)

	// 6. Local-only exemption for LogID / trace_id / request_id / span_id / correlation_id / req_id.
	maskDiagnosticAdjacentTokens(s, masked)

	// 7. Exempt explicit old->new ticket transition pairs.
	maskTransitionPairs(s, masked, cfg.handlePrefixes)

	// 8. Single-pass linear scan over unmasked spans with mutually exclusive classification.
	counts := map[proto.VoiceLintObservationCode]int{}
	n := len(s)
	for i := 0; i < n; {
		if masked[i] {
			i++
			continue
		}

		// 8a. RFC-4122 UUID (8-4-4-4-12).
		if isUUIDAt(s, i, masked) {
			tok := s[i : i+36]
			i += 36
			if cfg.isHumanRef(tok) {
				continue
			}
			if urlEntityTokens[strings.ToLower(tok)] {
				counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
			} else {
				counts[proto.VoiceLintObservationCodeRAWINTERNALHANDLE]++
			}
			continue
		}

		// 8b. Connector-registered opaque handle prefixes.
		if end, ok := matchHandlePrefixAt(s, i, masked, cfg.handlePrefixes); ok {
			tok := s[i:end]
			i = end
			if cfg.isHumanRef(tok) {
				continue
			}
			if urlEntityTokens[strings.ToLower(tok)] {
				counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
			} else {
				counts[proto.VoiceLintObservationCodeRAWINTERNALHANDLE]++
			}
			continue
		}

		// 8c. 4-part dotted decimal: IPv4 exemption vs BUILD_VERSION_4PART.
		if end, isIPv4, ok := scanDotted4PartAt(s, i, masked); ok {
			tok := s[i:end]
			start := i
			i = end
			if cfg.isHumanRef(tok) || (start > 0 && (s[start-1] == 'v' || s[start-1] == 'V') && cfg.isHumanRef(s[start-1:end])) {
				continue
			}
			if hasBuildVersionContextBefore(s, start) || !isIPv4 {
				counts[proto.VoiceLintObservationCodeBUILDVERSION4PART]++
			}
			continue
		}

		// 8d. Bare MR/PR refs: "!123" and word-prefixed "MR 123", "PR 123", "MR#123", "PR#123",
		// "MR #123", "PR #123" (case-insensitive, 1–8 positive non-date digits).
		// Respects human_refs, connector autolinks, and REDUNDANT_URL_ID precedence (no double count).
		if s[i] == '!' {
			if end, ok := scanBareMRRefAt(s, i, masked); ok {
				tok := s[i:end]
				digits := s[i+1 : end]
				i = end
				if cfg.autolinks["!"] || cfg.isHumanRef(tok) || cfg.isHumanRef(digits) {
					continue
				}
				if urlEntityTokens[digits] || urlMRTokens[digits] {
					counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
				} else {
					counts[proto.VoiceLintObservationCodeBAREMRREF]++
				}
				continue
			}
			i++
			continue
		}
		if end, prefix, digits, hasHash, ok := scanWordBareMRRefAt(s, i, masked); ok {
			tok := s[i:end]
			i = end
			if cfg.isWordMRHumanRef(tok, prefix, digits, hasHash) || cfg.isWordMRAutolinked(prefix, hasHash) {
				continue
			}
			if urlEntityTokens[digits] || urlMRTokens[digits] {
				counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
			} else {
				counts[proto.VoiceLintObservationCodeBAREMRREF]++
			}
			continue
		}

		// 8e. Mixed hex word (>=12 hex chars containing both [a-fA-F] and [0-9]):
		// Never false-flag commit SHAs / image digests, but catch REDUNDANT_URL_ID if copied from a URL,
		// and consume the full token so trailing decimal runs aren't re-scanned.
		if isHexByte(s[i]) && (i == 0 || !isASCIIWordByte(s[i-1])) {
			if end, mixed := scanMixedHexAt(s, i, masked); mixed {
				tok := s[i:end]
				i = end
				if !cfg.isHumanRef(tok) && urlEntityTokens[strings.ToLower(tok)] {
					counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
				}
				continue
			}
		}

		// 8f. Pure decimal integer tokens.
		if isASCIIDigit(s[i]) {
			start := i
			end := start
			for end < n && !masked[end] && isASCIIDigit(s[end]) {
				end++
			}
			i = end

			tok := s[start:end]
			if len(tok) < 6 {
				continue
			}
			if !validNumericBoundaries(s, start, end) {
				continue
			}
			if cfg.isHumanRef(tok) || (start > 0 && s[start-1] == '#' && cfg.isHumanRef(s[start-1:end])) {
				continue
			}
			if cfg.autolinks["#"] && isHashAutolinkAt(s, start) {
				continue
			}
			if isCurrencyPrefixed(s, start) {
				continue
			}
			if isCalendarDate(tok) {
				continue
			}
			if isUnixTimestamp(s, start, end) {
				continue
			}

			// Mutually exclusive classification: REDUNDANT_URL_ID > BARE_LABELED_ENTITY_ID > BARE_NUMERIC_ID.
			// URL entity IDs take priority over trailing noun/unit heuristics.
			if urlEntityTokens[tok] {
				counts[proto.VoiceLintObservationCodeREDUNDANTURLID]++
				continue
			}
			if hasEntityLabelBefore(s, start) {
				if hasStrictMeasurementUnitAfter(s, end) {
					continue
				}
				counts[proto.VoiceLintObservationCodeBARELABELEDENTITYID]++
				continue
			}
			if hasQuantityUnitAfter(s, end) {
				continue
			}
			if len(tok) >= 7 {
				counts[proto.VoiceLintObservationCodeBARENUMERICID]++
			}
			continue
		}

		_, sz := utf8.DecodeRuneInString(s[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
	}

	if len(counts) == 0 {
		return nil
	}
	out := make([]proto.VoiceLintObservation, 0, len(counts))
	for code, count := range counts {
		out = append(out, proto.VoiceLintObservation{Code: code, Count: count})
	}
	slices.SortFunc(out, func(a, b proto.VoiceLintObservation) int {
		return strings.Compare(string(a.Code), string(b.Code))
	})
	return out
}

func (cfg *entityScanConfig) isHumanRef(tok string) bool {
	if len(cfg.humanRefs) == 0 {
		return false
	}
	return cfg.humanRefs[tok] || cfg.humanRefs[strings.ToLower(tok)]
}

func (cfg *entityScanConfig) isWordMRHumanRef(tok, prefix, digits string, hasHash bool) bool {
	if len(cfg.humanRefs) == 0 {
		return false
	}
	if cfg.isHumanRef(tok) || cfg.isHumanRef(digits) ||
		cfg.isHumanRef(prefix+" "+digits) || cfg.isHumanRef(prefix+"#"+digits) || cfg.isHumanRef(prefix+" #"+digits) {
		return true
	}
	return hasHash && cfg.isHumanRef("#"+digits)
}

// isWordMRAutolinked reports whether a word-prefixed MR/PR reference is autolinked by the destination platform:
//   - "#" autolink (for example GitHub) exempts forms carrying "#" ("PR#123", "PR #123", "MR#123", "MR #123"),
//     because the "#123" token renders as a clickable link, while plain "PR 123" / "MR 123" without "#" is NOT
//     autolinked by "#" alone.
//   - Explicit word autolinks ("MR" or "PR", matched case-insensitively) exempt all forms with that prefix.
func (cfg *entityScanConfig) isWordMRAutolinked(prefix string, hasHash bool) bool {
	if len(cfg.autolinks) == 0 {
		return false
	}
	if hasHash && cfg.autolinks["#"] {
		return true
	}
	for k := range cfg.autolinks {
		if strings.EqualFold(k, prefix) {
			return true
		}
	}
	return false
}

func normalizeHandlePrefixes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a) // longest first
		}
		return strings.Compare(a, b)
	})
	return out
}

func markRange(masked []bool, start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(masked) {
		end = len(masked)
	}
	for i := start; i < end; i++ {
		masked[i] = true
	}
}

func anyMasked(masked []bool, start, end int) bool {
	if start < 0 || end > len(masked) {
		return true
	}
	for i := start; i < end; i++ {
		if masked[i] {
			return true
		}
	}
	return false
}

// maskFencedCodeBlocks masks ```...``` and ~~~...~~~ fenced blocks, including unclosed fences to EOF.
func maskFencedCodeBlocks(s string, masked []bool) {
	n := len(s)
	inFence := false
	var fenceChar byte
	fenceLen := 0
	fenceStart := 0

	pos := 0
	for pos < n {
		lineStart := pos
		nl := strings.IndexByte(s[pos:], '\n')
		var lineEnd, nextPos int
		if nl < 0 {
			lineEnd = n
			nextPos = n
		} else {
			lineEnd = pos + nl
			nextPos = lineEnd + 1
		}
		line := s[lineStart:lineEnd]
		trimmed := strings.TrimLeft(line, " \t")

		if !inFence {
			if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
				ch := trimmed[0]
				run := 0
				for run < len(trimmed) && trimmed[run] == ch {
					run++
				}
				rest := trimmed[run:]
				if ch == '`' && strings.ContainsRune(rest, '`') {
					// Per CommonMark, a backtick info string containing another backtick does not open a fenced
					// code block; leave the line for maskInlineCodeSpans (preserving prose and anti-laundering).
				} else {
					inFence = true
					fenceChar = ch
					fenceLen = run
					fenceStart = lineStart
				}
			}
		} else {
			if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
				run := 0
				for run < len(trimmed) && trimmed[run] == fenceChar {
					run++
				}
				if run >= fenceLen && strings.TrimSpace(trimmed[run:]) == "" {
					markRange(masked, fenceStart, nextPos)
					inFence = false
				}
			}
		}
		pos = nextPos
	}
	if inFence {
		markRange(masked, fenceStart, n)
	}
}

// maskInlineCodeSpans masks `...` inline code spans except when the trimmed interior is solely a
// laundered bare identifier (integer >=6 digits, mixed hex >=12 chars, UUID, or registered handle).
func maskInlineCodeSpans(s string, masked []bool, handlePrefixes []string) {
	n := len(s)
	for i := 0; i < n; {
		if masked[i] || s[i] != '`' {
			i++
			continue
		}
		openStart := i
		ticks := 0
		for i < n && !masked[i] && s[i] == '`' {
			ticks++
			i++
		}
		innerStart := i
		// Search for matching closing run of exact length ticks without crossing blank lines.
		found := -1
		for j := innerStart; j < n && !masked[j]; {
			if s[j] == '\n' && j+1 < n && s[j+1] == '\n' {
				break
			}
			if s[j] == '`' {
				closeStart := j
				ct := 0
				for j < n && !masked[j] && s[j] == '`' {
					ct++
					j++
				}
				if ct == ticks {
					found = closeStart
					break
				}
				continue
			}
			j++
		}
		if found < 0 {
			continue
		}
		closeEnd := found + ticks
		inner := strings.TrimSpace(s[innerStart:found])
		if isLaunderedBareToken(inner, handlePrefixes) {
			// Mask only the backtick delimiters so the laundered bare identifier remains scannable.
			markRange(masked, openStart, innerStart)
			markRange(masked, found, closeEnd)
		} else {
			markRange(masked, openStart, closeEnd)
		}
		i = closeEnd
	}
}

func isLaunderedBareToken(inner string, handlePrefixes []string) bool {
	if inner == "" {
		return false
	}
	if len(inner) >= 6 && isAllDigits(inner) {
		return true
	}
	if isUUIDString(inner) {
		return true
	}
	if len(inner) >= 12 && isMixedHexString(inner) {
		return true
	}
	if isBareMRRefString(inner) {
		return true
	}
	if isBareDotted4PartString(inner) {
		return true
	}
	for _, p := range handlePrefixes {
		if strings.HasPrefix(inner, p) {
			rest := inner[len(p):]
			if len(rest) >= 6 && isHandleBodyString(rest) {
				return true
			}
		}
	}
	return false
}

func isBareMRRefString(s string) bool {
	if len(s) >= 2 && len(s) <= 9 && s[0] == '!' && isAllDigits(s[1:]) {
		return true
	}
	end, _, _, _, ok := scanWordBareMRRefAt(s, 0, nil)
	return ok && end == len(s)
}

func isBareDotted4PartString(s string) bool {
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for idx, p := range parts {
		maxLen := 6
		if idx == 3 {
			maxLen = 10
		}
		if len(p) == 0 || len(p) > maxLen || !isAllDigits(p) {
			return false
		}
	}
	return true
}

// maskAtTags masks <at ...>...</at> and self-closing <at .../> tags in O(N) time with exact UTF-8 byte offsets.
func maskAtTags(s string, masked []bool) {
	n := len(s)
	noMoreClose := false
	for i := 0; i < n; i++ {
		if masked[i] || s[i] != '<' {
			continue
		}
		if i+3 >= n {
			continue
		}
		if asciiToLower(s[i+1]) != 'a' || asciiToLower(s[i+2]) != 't' {
			continue
		}
		if s[i+3] != '>' && !isASCIISpace(s[i+3]) && s[i+3] != '/' {
			continue
		}
		openEnd := strings.IndexByte(s[i:], '>')
		if openEnd < 0 {
			break // No closing '>' remains anywhere in s.
		}
		tagEnd := i + openEnd + 1
		if anyMasked(masked, i, tagEnd) {
			continue
		}
		if s[tagEnd-2] == '/' {
			markRange(masked, i, tagEnd)
			i = tagEnd - 1
			continue
		}
		if noMoreClose {
			continue
		}
		closeIdx := findASCIICaseInsensitiveUnmasked(s, tagEnd, "</at>", masked)
		if closeIdx < 0 {
			noMoreClose = true
			continue
		}
		end := closeIdx + len("</at>")
		markRange(masked, i, end)
		i = end - 1
	}
}

// maskURLsAndExtractIDs scans http(s):// URLs with clean CJK and delimiter boundaries, masks every URL,
// and returns entity-bearing IDs found in URL paths or allowlisted entity query parameters (plus short
// change-request numbers following pull/pr/mr/merge_requests/change/review path segments or mr/pr queries).
func maskURLsAndExtractIDs(s string, masked []bool, handlePrefixes []string) (map[string]bool, map[string]bool) {
	out := map[string]bool{}
	outMR := map[string]bool{}
	n := len(s)
	for i := 0; i < n; {
		if masked[i] {
			i++
			continue
		}
		schemeLen := 0
		if hasFoldPrefix(s[i:], "https://") {
			schemeLen = 8
		} else if hasFoldPrefix(s[i:], "http://") {
			schemeLen = 7
		}
		if schemeLen == 0 || (i > 0 && isASCIIWordByte(s[i-1])) {
			i++
			continue
		}

		start := i
		j := i + schemeLen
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
			i = start + schemeLen
			continue
		}
		rawURL := s[start:end]
		markRange(masked, start, end)
		extractURLEntityIDs(rawURL, handlePrefixes, out, outMR)
		i = end
	}
	return out, outMR
}

var urlChangeRequestPathSegments = map[string]bool{
	"pull":           true,
	"pulls":          true,
	"pr":             true,
	"prs":            true,
	"mr":             true,
	"mrs":            true,
	"merge_requests": true,
	"merge-requests": true,
	"change":         true,
	"changes":        true,
	"review":         true,
	"reviews":        true,
	"cr":             true,
	"crs":            true,
}

func extractURLEntityIDs(rawURL string, handlePrefixes []string, dst, dstMR map[string]bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return
	}
	prevSeg := ""
	for _, seg := range strings.Split(u.Path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		recordURLEntityToken(seg, handlePrefixes, dst)
		if urlChangeRequestPathSegments[prevSeg] && isPositiveShortMRDigits(seg) {
			dstMR[seg] = true
		}
		prevSeg = strings.ToLower(seg)
	}
	for k, vals := range u.Query() {
		lowKey := strings.ToLower(strings.TrimSpace(k))
		if !urlEntityQueryKeys[lowKey] {
			continue
		}
		for _, v := range vals {
			trimmed := strings.TrimSpace(v)
			recordURLEntityToken(trimmed, handlePrefixes, dst)
			if (lowKey == "mr" || lowKey == "pr") && isPositiveShortMRDigits(trimmed) {
				dstMR[trimmed] = true
			}
		}
	}
}

func isPositiveShortMRDigits(tok string) bool {
	return len(tok) >= 1 && len(tok) <= 8 && tok[0] != '0' && isAllDigits(tok) && !isCalendarDate(tok)
}

func recordURLEntityToken(tok string, handlePrefixes []string, dst map[string]bool) {
	if tok == "" {
		return
	}
	if len(tok) >= 6 && isAllDigits(tok) {
		if !isCalendarDate(tok) {
			dst[tok] = true
		}
		return
	}
	if isUUIDString(tok) {
		dst[strings.ToLower(tok)] = true
		return
	}
	for _, p := range handlePrefixes {
		if strings.HasPrefix(tok, p) && len(tok)-len(p) >= 6 && isHandleBodyString(tok[len(p):]) {
			dst[strings.ToLower(tok)] = true
			return
		}
	}
	if len(tok) >= 12 && isMixedHexString(tok) {
		dst[strings.ToLower(tok)] = true
	}
}

// maskEmails masks standard email addresses so numeric local parts or handles in emails are never flagged.
func maskEmails(s string, masked []bool) {
	n := len(s)
	for i := 0; i < n; i++ {
		if masked[i] || s[i] != '@' {
			continue
		}
		l := i
		for l > 0 && !masked[l-1] && isEmailLocalByte(s[l-1]) {
			l--
		}
		if l == i {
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
		relLastDot := strings.LastIndexByte(domain, '.')
		if relLastDot < 1 || len(domain)-relLastDot-1 < 2 || strings.Contains(domain, "..") {
			continue
		}
		tld := domain[relLastDot+1:]
		allAlpha := true
		for k := 0; k < len(tld); k++ {
			if !isASCIILetter(tld[k]) {
				allAlpha = false
				break
			}
		}
		if !allAlpha {
			continue
		}
		markRange(masked, l, r)
		i = r - 1
	}
}

// maskDiagnosticAdjacentTokens locally exempts ONLY the single token immediately adjacent to
// LogID / trace_id / request_id / span_id / correlation_id / req_id.
func maskDiagnosticAdjacentTokens(s string, masked []bool) {
	n := len(s)
	for i := 0; i < n; i++ {
		if masked[i] {
			continue
		}
		if i > 0 && (isASCIIWordByte(s[i-1]) || s[i-1] == '-') {
			continue
		}
		matchedLen := 0
		for _, label := range diagnosticIDLabels {
			if hasFoldPrefix(s[i:], label) {
				end := i + len(label)
				if end < n && (isASCIIWordByte(s[end]) || s[end] == '-') {
					continue
				}
				if anyMasked(masked, i, end) {
					continue
				}
				matchedLen = len(label)
				break
			}
		}
		if matchedLen == 0 {
			continue
		}
		j := i + matchedLen
		// Skip optional horizontal whitespace, separator (: / ： / =), horizontal whitespace, opening quote/backtick.
		for j < n && isHorizontalSpace(s[j]) {
			j++
		}
		if j < n {
			if s[j] == ':' || s[j] == '=' {
				j++
			} else if strings.HasPrefix(s[j:], "：") { // i18n-ignore: CJK colon separator
				j += len("：") // i18n-ignore: CJK colon separator
			}
		}
		for j < n && isHorizontalSpace(s[j]) {
			j++
		}
		if j < n && (s[j] == '"' || s[j] == '\'') {
			j++
		} else {
			for j < n && s[j] == '`' {
				j++
			}
		}
		for j < n && isHorizontalSpace(s[j]) {
			j++
		}
		tokStart := j
		for j < n && !masked[j] && isDiagnosticTokenByte(s[j]) {
			j++
		}
		if j-tokStart >= 4 {
			markRange(masked, tokStart, j)
		}
		i = max(i, j-1)
	}
}

// maskTransitionPairs exempts explicit old->new ticket/entity transition pairs (arrows or old/new clauses).
func maskTransitionPairs(s string, masked []bool, handlePrefixes []string) {
	// Split on sentence boundaries so pairs never link unrelated IDs across sentences.
	for _, seg := range splitSentences(s) {
		tokens := collectCandidateTokens(s, seg.start, seg.end, masked, handlePrefixes)
		if len(tokens) < 2 {
			continue
		}
		// Pattern A: direct connector between adjacent tokens (119644535 -> 120529065, replaced by, superseded by, etc.).
		for k := 0; k+1 < len(tokens); k++ {
			between := strings.ToLower(strings.TrimSpace(s[tokens[k].end:tokens[k+1].start]))
			if isTransitionConnectorBetween(between) {
				markRange(masked, tokens[k].start, tokens[k].end)
				markRange(masked, tokens[k+1].start, tokens[k+1].end)
			}
		}
		// Pattern B: explicit old-labeled ID paired 1:1 with its adjacent new-labeled ID in the same sentence.
		isOld := make([]bool, len(tokens))
		isNew := make([]bool, len(tokens))
		for k, tok := range tokens {
			floor := seg.start
			if k > 0 {
				floor = tokens[k-1].end
			}
			isOld[k] = hasTransitionOldCueBefore(s, floor, tok.start)
			isNew[k] = hasTransitionNewCueBefore(s, seg.start, floor, tok.start)
		}
		for k := 0; k+1 < len(tokens); k++ {
			if (isOld[k] && isNew[k+1]) || (isNew[k] && isOld[k+1]) {
				markRange(masked, tokens[k].start, tokens[k].end)
				markRange(masked, tokens[k+1].start, tokens[k+1].end)
				k++
			}
		}
	}
}

func splitSentences(s string) []textSpan {
	var spans []textSpan
	start := 0
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		isSep := r == '\n' || r == '。' || r == '！' || r == '？' // i18n-ignore: sentence separators
		if !isSep && r == '.' {
			if i+1 == len(s) {
				isSep = true
			} else {
				nextR, _ := utf8.DecodeRuneInString(s[i+1:])
				if unicode.IsSpace(nextR) {
					isSep = true
				}
			}
		}
		if isSep {
			if i > start {
				spans = append(spans, textSpan{start: start, end: i})
			}
			i += sz
			start = i
			continue
		}
		i += sz
	}
	if start < len(s) {
		spans = append(spans, textSpan{start: start, end: len(s)})
	}
	return spans
}

func collectCandidateTokens(s string, start, end int, masked []bool, handlePrefixes []string) []candidateToken {
	var out []candidateToken
	for i := start; i < end; {
		if masked[i] {
			i++
			continue
		}
		if i+36 <= end && isUUIDAt(s, i, masked) {
			out = append(out, candidateToken{start: i, end: i + 36, raw: s[i : i+36]})
			i += 36
			continue
		}
		if tokEnd, ok := matchHandlePrefixAt(s, i, masked, handlePrefixes); ok && tokEnd <= end {
			out = append(out, candidateToken{start: i, end: tokEnd, raw: s[i:tokEnd]})
			i = tokEnd
			continue
		}
		if isASCIIDigit(s[i]) {
			dStart := i
			for i < end && !masked[i] && isASCIIDigit(s[i]) {
				i++
			}
			raw := s[dStart:i]
			if len(raw) >= 6 && validNumericBoundaries(s, dStart, i) &&
				!isCalendarDate(raw) && !isUnixTimestamp(s, dStart, i) &&
				!isCurrencyPrefixed(s, dStart) && !hasQuantityUnitAfter(s, i) {
				out = append(out, candidateToken{start: dStart, end: i, raw: raw})
			}
			continue
		}
		_, sz := utf8.DecodeRuneInString(s[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
	}
	return out
}

func hasClauseSeparator(s string) bool {
	return strings.ContainsAny(s, ",，;；、\n") // i18n-ignore: clause-separating punctuation
}

func localClauseTail(s string) string {
	idx := strings.LastIndexAny(s, ",，;；、\n") // i18n-ignore: clause-separating punctuation
	if idx < 0 {
		return s
	}
	_, sz := utf8.DecodeRuneInString(s[idx:])
	if sz <= 0 {
		sz = 1
	}
	return s[idx+sz:]
}

func isTransitionConnectorBetween(between string) bool {
	if between == "" || hasClauseSeparator(between) {
		return false
	}
	clean := strings.Trim(between, "`\"' ")
	if len([]rune(clean)) > 20 {
		return false
	}
	for _, conn := range transitionArrowConnectors {
		if strings.Contains(clean, conn) {
			return true
		}
	}
	return false
}

func hasTransitionOldCueBefore(s string, floor, pos int) bool {
	win := localClauseTail(trailingWindow(s, floor, pos, 28))
	low := strings.ToLower(win)
	if strings.Contains(low, "migrated from") || strings.Contains(low, "moved from") || strings.Contains(low, "replaced") {
		return true
	}
	for _, cue := range transitionOldCJK {
		if strings.Contains(win, cue) {
			return true
		}
	}
	return hasAnyEnglishWord(low, transitionOldEN)
}

func hasTransitionNewCueBefore(s string, sentenceStart, floor, pos int) bool {
	rawBetween := trailingWindow(s, floor, pos, 28)
	win := localClauseTail(rawBetween)
	low := strings.ToLower(win)
	if strings.Contains(low, "migrated to") || strings.Contains(low, "moved to") ||
		strings.Contains(low, "replaced by") || strings.Contains(low, "superseded by") {
		return true
	}
	// Handle "migrated from <A> to <B>" or "replaced <A> with <B>" only without an intervening clause break.
	if !hasClauseSeparator(s[floor:pos]) {
		sentBefore := strings.ToLower(s[sentenceStart:floor])
		if (strings.Contains(sentBefore, "migrated from") || strings.Contains(sentBefore, "moved from")) &&
			hasAnyEnglishWord(low, map[string]bool{"to": true}) {
			return true
		}
		if strings.Contains(sentBefore, "replaced") && hasAnyEnglishWord(low, map[string]bool{"with": true, "by": true}) {
			return true
		}
	}
	for _, cue := range transitionNewCJK {
		if strings.Contains(win, cue) {
			return true
		}
	}
	return hasAnyEnglishWord(low, transitionNewEN)
}

func trailingWindow(s string, floor, pos, maxRunes int) string {
	if floor < 0 {
		floor = 0
	}
	if pos > len(s) {
		pos = len(s)
	}
	if pos <= floor {
		return ""
	}
	i := pos
	count := 0
	for i > floor && count < maxRunes {
		_, sz := utf8.DecodeLastRuneInString(s[floor:i])
		if sz <= 0 {
			break
		}
		i -= sz
		count++
	}
	return s[i:pos]
}

func hasAnyEnglishWord(low string, words map[string]bool) bool {
	for i := 0; i < len(low); {
		if !isASCIILetter(low[i]) {
			i++
			continue
		}
		start := i
		for i < len(low) && (isASCIILetter(low[i]) || isASCIIDigit(low[i]) || low[i] == '_') {
			i++
		}
		if words[low[start:i]] {
			return true
		}
	}
	return false
}

func isUUIDAt(s string, pos int, masked []bool) bool {
	if pos+36 > len(s) {
		return false
	}
	if pos > 0 && isASCIIWordByte(s[pos-1]) {
		return false
	}
	if pos+36 < len(s) && isASCIIWordByte(s[pos+36]) {
		return false
	}
	if anyMasked(masked, pos, pos+36) {
		return false
	}
	return isUUIDString(s[pos : pos+36])
}

func isUUIDString(tok string) bool {
	if len(tok) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		switch i {
		case 8, 13, 18, 23:
			if tok[i] != '-' {
				return false
			}
		default:
			if !isHexByte(tok[i]) {
				return false
			}
		}
	}
	return true
}

func matchHandlePrefixAt(s string, pos int, masked []bool, prefixes []string) (int, bool) {
	if len(prefixes) == 0 {
		return 0, false
	}
	if pos > 0 && isASCIIWordByte(s[pos-1]) {
		return 0, false
	}
	n := len(s)
	for _, p := range prefixes {
		if !strings.HasPrefix(s[pos:], p) {
			continue
		}
		j := pos + len(p)
		for j < n && !masked[j] && isHandleBodyByte(s[j]) {
			j++
		}
		for j > pos+len(p) && s[j-1] == '-' {
			j--
		}
		if j-(pos+len(p)) < 6 {
			continue
		}
		if anyMasked(masked, pos, j) {
			continue
		}
		if j < n && isASCIIWordByte(s[j]) {
			continue
		}
		return j, true
	}
	return 0, false
}

// scanDotted4PartAt matches a 4-part dotted decimal (a.b.c.d) starting at pos.
// Returns (end, isValidIPv4, matched). Does not match 5+ part OIDs.
func scanDotted4PartAt(s string, pos int, masked []bool) (int, bool, bool) {
	n := len(s)
	if pos >= n || !isASCIIDigit(s[pos]) {
		return 0, false, false
	}
	if pos > 0 {
		prev := s[pos-1]
		if isASCIIDigit(prev) || prev == '.' || prev == '_' {
			return 0, false, false
		}
		if isASCIILetter(prev) {
			// Allow attached version prefix "v" or "V" only when it starts a word (e.g. v1.2.3.456).
			if (prev != 'v' && prev != 'V') || (pos >= 2 && isASCIIWordByte(s[pos-2])) {
				return 0, false, false
			}
		}
	}
	j := pos
	isIPv4 := true
	for part := 0; part < 4; part++ {
		if part > 0 {
			if j >= n || masked[j] || s[j] != '.' {
				return 0, false, false
			}
			j++
		}
		pStart := j
		for j < n && !masked[j] && isASCIIDigit(s[j]) {
			j++
		}
		pLen := j - pStart
		maxPartLen := 6
		if part == 3 {
			maxPartLen = 10
		}
		if pLen == 0 || pLen > maxPartLen {
			return 0, false, false
		}
		val, err := strconv.Atoi(s[pStart:j])
		if err != nil || val > 255 || (pLen > 1 && s[pStart] == '0') {
			isIPv4 = false
		}
	}
	// Reject 5+ dotted parts (OIDs) or alphanumeric suffix glued onto the last part.
	if j < n && (isASCIIWordByte(s[j]) || (s[j] == '.' && j+1 < n && isASCIIDigit(s[j+1]))) {
		return 0, false, false
	}
	return j, isIPv4, true
}

func hasBuildVersionContextBefore(s string, numStart int) bool {
	if numStart <= 0 {
		return false
	}
	// Attached "v" / "V" immediately before digits (e.g., v1.2.3.456).
	if (s[numStart-1] == 'v' || s[numStart-1] == 'V') && (numStart < 2 || !isASCIIWordByte(s[numStart-2])) {
		return true
	}
	pos := skipSeparatorsBackward(s, numStart)
	if pos <= 0 {
		return false
	}
	for _, kw := range buildVersionCJKKeywords {
		if strings.HasSuffix(s[:pos], kw) {
			return true
		}
	}
	word := prevASCIIWord(s, pos)
	if word != "" && buildVersionENKeywords[strings.ToLower(word)] {
		return true
	}
	return false
}

func scanBareMRRefAt(s string, pos int, masked []bool) (int, bool) {
	n := len(s)
	if pos >= n || s[pos] != '!' || masked[pos] {
		return 0, false
	}
	if pos > 0 {
		prev := s[pos-1]
		if isASCIIWordByte(prev) || prev == '/' || prev == '.' || prev == ':' || prev == '-' {
			return 0, false
		}
	}
	j := pos + 1
	for j < n && !masked[j] && isASCIIDigit(s[j]) {
		j++
	}
	dLen := j - (pos + 1)
	if dLen < 1 || dLen > 8 {
		return 0, false
	}
	if j < n && isASCIIWordByte(s[j]) {
		return 0, false
	}
	return j, true
}

// scanWordBareMRRefAt matches word-prefixed bare change-request references:
// "MR 123", "PR 123", "MR#123", "PR#123", "MR #123", "PR #123" (case-insensitive, 1–8 positive non-date digits).
// masked may be nil when validating an isolated inline code span.
func scanWordBareMRRefAt(s string, pos int, masked []bool) (end int, prefix, digits string, hasHash, ok bool) {
	n := len(s)
	if pos+2 >= n {
		return 0, "", "", false, false
	}
	isMasked := func(idx int) bool {
		return masked != nil && masked[idx]
	}
	if isMasked(pos) || isMasked(pos+1) {
		return 0, "", "", false, false
	}
	b0 := asciiToLower(s[pos])
	if (b0 != 'm' && b0 != 'p') || asciiToLower(s[pos+1]) != 'r' {
		return 0, "", "", false, false
	}
	if pos > 0 && isASCIIWordByte(s[pos-1]) {
		return 0, "", "", false, false
	}
	if b0 == 'm' {
		prefix = "MR"
	} else {
		prefix = "PR"
	}

	j := pos + 2
	if !isMasked(j) && s[j] == '#' {
		hasHash = true
		j++
	} else if !isMasked(j) && isHorizontalSpace(s[j]) {
		for j < n && !isMasked(j) && isHorizontalSpace(s[j]) {
			j++
		}
		if j < n && !isMasked(j) && s[j] == '#' {
			hasHash = true
			j++
		}
	} else {
		return 0, "", "", false, false
	}

	dStart := j
	for j < n && !isMasked(j) && isASCIIDigit(s[j]) {
		j++
	}
	digits = s[dStart:j]
	if !isPositiveShortMRDigits(digits) {
		return 0, "", "", false, false
	}
	if j < n {
		next := s[j]
		if isASCIIWordByte(next) || next == '%' || (next == '.' && j+1 < n && isASCIIDigit(s[j+1])) {
			return 0, "", "", false, false
		}
		// Reject ISO date ("PR 2026-12-14", "MR 2026/12/14"), clock time ("PR 12:30"),
		// and thousands-grouped numbers ("PR 1,200").
		if len(digits) == 4 && (next == '-' || next == '/') && hasMonthDayAfter(s, j, next) {
			return 0, "", "", false, false
		}
		if next == ':' && j+2 < n && isASCIIDigit(s[j+1]) && isASCIIDigit(s[j+2]) {
			return 0, "", "", false, false
		}
		if next == ',' && len(digits) <= 3 && j+3 < n &&
			isASCIIDigit(s[j+1]) && isASCIIDigit(s[j+2]) && isASCIIDigit(s[j+3]) &&
			(j+4 == n || !isASCIIDigit(s[j+4])) {
			return 0, "", "", false, false
		}
		if hasStrictMeasurementUnitAfter(s, j) {
			return 0, "", "", false, false
		}
	}
	return j, prefix, digits, hasHash, true
}

func hasMonthDayAfter(s string, sepPos int, sep byte) bool {
	n := len(s)
	i := sepPos + 1
	mStart := i
	for i < n && isASCIIDigit(s[i]) && i-mStart < 2 {
		i++
	}
	if i == mStart {
		return false
	}
	month, err := strconv.Atoi(s[mStart:i])
	if err != nil || month < 1 || month > 12 {
		return false
	}
	if i == n || !isASCIIDigit(s[i]) {
		if i < n && s[i] == sep {
			i++
			dStart := i
			for i < n && isASCIIDigit(s[i]) && i-dStart < 2 {
				i++
			}
			if i == dStart || (i < n && isASCIIDigit(s[i])) {
				return false
			}
			day, err := strconv.Atoi(s[dStart:i])
			return err == nil && day >= 1 && day <= 31
		}
		return true
	}
	return false
}

func scanMixedHexAt(s string, pos int, masked []bool) (int, bool) {
	n := len(s)
	j := pos
	hasLetter := false
	hasDigit := false
	for j < n && !masked[j] && isHexByte(s[j]) {
		if isASCIIDigit(s[j]) {
			hasDigit = true
		} else {
			hasLetter = true
		}
		j++
	}
	if j-pos < 12 || !hasLetter || !hasDigit {
		return 0, false
	}
	if j < n && isASCIIWordByte(s[j]) {
		return 0, false
	}
	return j, true
}

func validNumericBoundaries(s string, start, end int) bool {
	// Reject decimal fractions (3.14159265 or 1234567.89).
	if start >= 2 && s[start-1] == '.' && isASCIIDigit(s[start-2]) {
		return false
	}
	if end+1 < len(s) && s[end] == '.' && isASCIIDigit(s[end+1]) {
		return false
	}
	// Reject trailing ASCII underscore or non-unit identifier letter glued directly to digits
	// (quantity units like 2000000ms are checked later, so allow pure ASCII letters only if they form a quantity unit).
	if end < len(s) && s[end] == '_' {
		return false
	}
	if end < len(s) && isASCIILetter(s[end]) && !hasQuantityUnitAfter(s, end) {
		return false
	}
	// Left boundary: if preceded by '_' or ASCII letter, allow ONLY when the entire preceding ASCII word is an entity label.
	if start > 0 && (s[start-1] == '_' || isASCIILetter(s[start-1])) {
		w := prevASCIIWord(s, start)
		return w != "" && englishEntityLabels[strings.ToLower(w)]
	}
	return true
}

func isHashAutolinkAt(s string, numStart int) bool {
	if numStart <= 0 || s[numStart-1] != '#' {
		return false
	}
	hashPos := numStart - 1
	if hashPos == 0 || !isASCIIWordByte(s[hashPos-1]) {
		return true
	}
	// Support GitHub cross-repo autolink syntax: "owner/repo#1234567".
	j := hashPos
	hasSlash := false
	for j > 0 {
		ch := s[j-1]
		if isASCIIWordByte(ch) || ch == '-' || ch == '.' {
			j--
			continue
		}
		if ch == '/' && !hasSlash && j < hashPos {
			hasSlash = true
			j--
			continue
		}
		break
	}
	if !hasSlash {
		return false
	}
	owner, repo, ok := strings.Cut(s[j:hashPos], "/")
	return ok && len(owner) > 0 && len(repo) > 0 && (j == 0 || !isASCIIWordByte(s[j-1]))
}

func isCurrencyPrefixed(s string, numStart int) bool {
	pos := numStart
	for pos > 0 && isHorizontalSpace(s[pos-1]) {
		pos--
	}
	if pos <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:pos])
	if r == '$' || r == '¥' || r == '€' || r == '£' || r == '￥' { // i18n-ignore: currency prefixes
		return true
	}
	if pos < numStart {
		if w := prevASCIIWord(s, pos); w != "" && leadingCurrencyCodes[strings.ToLower(w)] {
			return true
		}
	}
	return false
}

func isCalendarDate(tok string) bool {
	if len(tok) != 8 && len(tok) != 14 {
		return false
	}
	y, _ := strconv.Atoi(tok[0:4])
	m, _ := strconv.Atoi(tok[4:6])
	d, _ := strconv.Atoi(tok[6:8])
	if y < 1900 || y > 2099 || m < 1 || m > 12 || d < 1 || d > daysInMonth(y, m) {
		return false
	}
	if len(tok) == 14 {
		hh, _ := strconv.Atoi(tok[8:10])
		mm, _ := strconv.Atoi(tok[10:12])
		ss, _ := strconv.Atoi(tok[12:14])
		if hh > 23 || mm > 59 || ss > 59 {
			return false
		}
	}
	return true
}

func daysInMonth(year, month int) int {
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	case 4, 6, 9, 11:
		return 30
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			return 29
		}
		return 28
	default:
		return 0
	}
}

func isUnixTimestamp(s string, start, end int) bool {
	tok := s[start:end]
	if len(tok) != 10 && len(tok) != 13 {
		return false
	}
	if strings.HasPrefix(tok, "17") {
		return true
	}
	if strings.HasPrefix(tok, "16") || strings.HasPrefix(tok, "18") {
		pos := skipSeparatorsBackward(s, start)
		if pos > 0 {
			if strings.HasSuffix(s[:pos], "时间戳") { // i18n-ignore: CJK timestamp context keyword
				return true
			}
			if w := prevASCIIWord(s, pos); w != "" && timestampENKeywords[strings.ToLower(w)] {
				return true
			}
		}
	}
	return false
}

func hasStrictMeasurementUnitAfter(s string, end int) bool {
	return matchQuantityUnitAfter(s, end, cjkStrictQuantityUnits, asciiStrictMeasurementUnits)
}

func hasQuantityUnitAfter(s string, end int) bool {
	return matchQuantityUnitAfter(s, end, cjkQuantityUnits, asciiQuantityUnits)
}

func matchQuantityUnitAfter(s string, end int, cjkUnits []string, asciiUnits map[string]bool) bool {
	j := end
	for j < len(s) && isHorizontalSpace(s[j]) {
		j++
	}
	if j >= len(s) {
		return false
	}
	if s[j] == '%' || strings.HasPrefix(s[j:], "‰") {
		return true
	}
	for _, fp := range cjkQuantityFalsePrefixes {
		if strings.HasPrefix(s[j:], fp) {
			return false
		}
	}
	for _, unit := range cjkUnits {
		if strings.HasPrefix(s[j:], unit) {
			return true
		}
	}
	if isASCIILetter(s[j]) {
		uStart := j
		for j < len(s) && isASCIILetter(s[j]) {
			j++
		}
		if j < len(s) && (isASCIIDigit(s[j]) || s[j] == '_') {
			return false
		}
		return asciiUnits[strings.ToLower(s[uStart:j])]
	}
	return false
}

func hasEntityLabelBefore(s string, numStart int) bool {
	pos := skipSeparatorsBackward(s, numStart)
	if pos <= 0 {
		return false
	}
	if matchesEntityLabelAt(s, pos) {
		return true
	}
	// Handle CJK compound forms like "任务编号 305132802".
	const cjkNumSuffix = "编号" // i18n-ignore: CJK identifier suffix
	if strings.HasSuffix(s[:pos], cjkNumSuffix) {
		innerPos := skipSeparatorsBackward(s, pos-len(cjkNumSuffix))
		if innerPos > 0 && matchesEntityLabelAt(s, innerPos) {
			return true
		}
	}
	return false
}

func matchesEntityLabelAt(s string, pos int) bool {
	for _, label := range cjkEntityLabels {
		if strings.HasSuffix(s[:pos], label) {
			return true
		}
	}
	word := prevASCIIWord(s, pos)
	if word != "" && englishEntityLabels[strings.ToLower(word)] {
		return true
	}
	return false
}

func skipSeparatorsBackward(s string, pos int) int {
	steps := 0
	for pos > 0 && steps < 6 {
		r, sz := utf8.DecodeLastRuneInString(s[:pos])
		if sz <= 0 {
			break
		}
		switch r {
		case ' ', '\t', '#', ':', '：', '=', '`', '"', '\'', '(', '（', '[', '【', '「': // i18n-ignore: label-to-ID separators
			pos -= sz
			steps++
		default:
			return pos
		}
	}
	return pos
}

func prevASCIIWord(s string, pos int) string {
	end := pos
	start := end
	for start > 0 && isASCIIWordByte(s[start-1]) {
		start--
	}
	if start == end {
		return ""
	}
	return s[start:end]
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	return true
}

func isHexByte(b byte) bool {
	return isASCIIDigit(b) || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isMixedHexString(s string) bool {
	hasDigit := false
	hasLetter := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if isASCIIDigit(b) {
			hasDigit = true
		} else if (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') {
			hasLetter = true
		} else {
			return false
		}
	}
	return hasDigit && hasLetter
}

func isHandleBodyByte(b byte) bool {
	return isASCIIWordByte(b) || b == '-'
}

func isHandleBodyString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isHandleBodyByte(s[i]) {
			return false
		}
	}
	return true
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isHorizontalSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

func isEmailLocalByte(b byte) bool {
	return isASCIIWordByte(b) || b == '.' || b == '%' || b == '+' || b == '-'
}

func isEmailDomainByte(b byte) bool {
	return isASCIILetter(b) || isASCIIDigit(b) || b == '.' || b == '-'
}

func isDiagnosticTokenByte(b byte) bool {
	return isASCIIWordByte(b) || b == '-'
}

func asciiToLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func hasFoldPrefix(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if asciiToLower(s[i]) != asciiToLower(prefix[i]) {
			return false
		}
	}
	return true
}

func findASCIICaseInsensitiveUnmasked(s string, from int, needle string, masked []bool) int {
	nLen := len(needle)
	if nLen == 0 || from < 0 || from+nLen > len(s) {
		return -1
	}
	limit := len(s) - nLen
	for i := from; i <= limit; i++ {
		if masked[i] {
			continue
		}
		matched := true
		for j := 0; j < nLen; j++ {
			if masked[i+j] || asciiToLower(s[i+j]) != asciiToLower(needle[j]) {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
