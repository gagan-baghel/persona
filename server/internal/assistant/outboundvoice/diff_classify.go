package outboundvoice

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/outboundscan"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

const (
	// DreamFewShotMaxPairs caps the rolling compact before -> after pairs stored per entity.
	DreamFewShotMaxPairs = 3
	// DreamStyleMaxRunes mirrors kb.CommunicationStyleMaxRunes without importing kb into this leaf library.
	DreamStyleMaxRunes = 240
	// DreamStyleMaxBytes mirrors kb.CommunicationStyleMaxBytes without importing kb into this leaf library.
	DreamStyleMaxBytes = 960
	// DreamRegressionSideMaxRunes bounds each anonymized regression side.
	DreamRegressionSideMaxRunes = 240
)

var (
	diffURLRe             = lazyre.New(`(?i)\b(?:https?://[^\s<>()]+|www\.[a-z0-9-]+\.[a-z]{2,}[^\s<>()]*|mailto:[^\s<>()]+)`)
	diffEmailRe           = lazyre.New(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	diffAtTagRe           = lazyre.New(`(?s)<at\b[^>]*>.*?</at>`)
	diffMentionRe         = lazyre.New(`@(?:所有人|[A-Za-z][A-Za-z0-9_.\-]{1,32}|[\x{4e00}-\x{9fff}]{1,5})`) // i18n-ignore: matches @mentions including Chinese @all
	diffLongNumRe         = lazyre.New(`\b\d{6,}\b`)
	diffPrefixedID        = lazyre.New(`\b(?:oc|ou|om|on|ix|sk|gh[pousr])_[A-Za-z0-9_\-]{4,}\b|\b[A-Z]{2,8}-\d{2,}\b`)
	diffCurrencyRe        = lazyre.New(`(?:[$¥€£])\s*\d[\d,]*(?:\.\d+)?`)
	diffDateRe            = lazyre.New(`\b\d{4}[-/]\d{1,2}[-/]\d{1,2}\b|\b\d{1,2}[-/]\d{1,2}\b|\d{1,2}月\d{1,2}[日号]?`) // i18n-ignore: matches ISO, slash, and Chinese calendar dates
	diffClockRe           = lazyre.New(`\b\d{1,2}:\d{2}\b`)
	diffZHTimeDateRe      = lazyre.New(`(?:\d{1,2}|[一二三四五六七八九十两]{1,2})(?:点半|点\d{1,2}分?|点|号|日)`)                                                                                      // i18n-ignore: matches Chinese clock times and day-of-month expressions
	diffPoliteNegFillerRe = lazyre.New(`(?i)(?:please do not hesitate to|do not hesitate to|don['’]t hesitate to|no worries|no problem|no need to thank|不用客气|不客气|不用谢|没关系|不好意思|不要紧)`) // i18n-ignore: matches polite fillers containing negation characters
	diffNumRe             = lazyre.New(`(?:\d+(?:\.\d+)?)`)
	diffENWeekdayRe       = lazyre.New(`(?i)\b(?:monday|tuesday|wednesday|thursday|friday|saturday|sunday|mon|tue|tues|wed|thu|thur|thurs|fri|sat|sun|yesterday|today|tomorrow)\b`)
	diffZHWeekdayRe       = lazyre.New(`(?:星期[一二三四五六日天]|周[一二三四五六日天]|礼拜[一二三四五六日天]|昨天|今天|明天|后天)`) // i18n-ignore: matches Chinese weekday and relative day markers
	diffENTermRe          = lazyre.New(`[A-Za-z][A-Za-z0-9_.\-]{2,28}`)
	diffZHTermRe          = lazyre.New(`[\x{4e00}-\x{9fff}]{2,8}`)
	diffZHParticle        = lazyre.New(`[的地得了着过呢吧吗呀啊哈就像只都也还又再很太更最把被让给向往对和与及或]`) // i18n-ignore: splits Chinese particles during content-term extraction
	diffDelimiterRe       = lazyre.New(`(?i)<\s*/?\s*[a-z0-9_:\-]+[^>]*>`)

	// Unprompted offer patterns in a removed trailing clause beyond voicelint's base hard-block set.
	diffRemovedOfferPatterns = []*lazyre.Regexp{
		lazyre.New(`(?:要不要我|需要我|我可以|我顺便|顺便帮你|顺便替你|要不要顺便).{0,16}(?:帮|替|改|更新|替换|处理|删|提|发|同步|操作|调整)`), // i18n-ignore: matches removed Chinese unprompted offer clause
		lazyre.New(`(?i)\b(?:want me to|should i|i can also|let me also|happy to go ahead and)\s+(?:update|edit|replace|modify|delete|change|push|send|fix|merge)\b`),
	}
	// Piggybacked second-ask patterns in a removed trailing clause.
	diffPiggybackPatterns = []*lazyre.Regexp{
		lazyre.New(`(?:顺便|对了|另外|还有个事|再麻烦|顺手).{0,24}(?:帮忙|帮我|麻烦|能|可以|确认|看下|看看|发我|拉一下|开一下|开通|审批|吗|？|\?)`), // i18n-ignore: matches removed Chinese piggybacked second ask
		lazyre.New(`(?i)\b(?:by the way|btw|one more thing|while we['’]?re at it|also[, ]+(?:could|can|would)\s+you|separately[, ]+(?:could|can|would)\s+you)\b`),
	}

	diffToneHintENRe = lazyre.New(`(?i)\b(?:dear|please|kindly|thank you|thanks|regards|sincerely|appreciate|hesitate|formal|casual|brief|short|hello|hi)\b`)
	diffToneHintZHRe = lazyre.New(`(?:您好|请您|麻烦|感谢|谢谢|辛苦|打扰|请问|烦请|这边|帮您|给您|一下|好的|收到|回头|先这样|看下|对下|行|多谢|略|客套|语气|抱歉|不好意思)`) // i18n-ignore: matches Chinese register and politeness markers
	diffClauseSplit  = lazyre.New(`[。！？!?；;\n]+|(?:\.\s+|\?\s+|!\s+)`)                                                  // i18n-ignore: splits sentences across Chinese and English punctuation
)

var (
	diffFactHardBlockCodes = map[proto.VoiceLintHardBlockCode]bool{
		proto.VoiceLintHardBlockCodePOLARITYFLIP:       true,
		proto.VoiceLintHardBlockCodeFABRICATEDNEGATION: true,
		proto.VoiceLintHardBlockCodeENTITYNUMSWAP:      true,
		proto.VoiceLintHardBlockCodeNEWNUMBER:          true,
		proto.VoiceLintHardBlockCodeNEWSTATUS:          true,
		proto.VoiceLintHardBlockCodeMISSINGTIME:        true,
	}

	// Concrete engineering status claims whose removal or swap signals a factual change.
	diffStrongStatusZH = []string{
		"已修复", "已确认", "已上线", "排查中", "已完成", "已解决", "确认是", // i18n-ignore: matches Chinese engineering status assertions
	}

	diffPrivateProfileMarks = []string{
		"[用户原话]",        // i18n-ignore: matches kb private profile marker
		"[推断·仅供参考]",     // i18n-ignore: matches kb private profile marker
		"用户说过的评价（原话）",   // i18n-ignore: matches kb private profile heading
		"推断（仅供参考，未经确认）", // i18n-ignore: matches kb private profile heading
		"dream-style-",
		"owner-style-",
		"persona-context",
	}

	diffENStopwords = map[string]bool{
		"the": true, "this": true, "that": true, "and": true, "for": true, "with": true, "from": true,
		"are": true, "was": true, "were": true, "have": true, "has": true, "had": true, "will": true,
		"would": true, "could": true, "should": true, "can": true, "may": true, "might": true,
		"you": true, "your": true, "our": true, "their": true, "just": true, "only": true, "also": true,
		"very": true, "much": true, "please": true, "thanks": true, "thank": true, "dear": true,
		"hello": true, "hope": true, "help": true, "helps": true, "know": true, "let": true,
		"any": true, "some": true, "all": true, "not": true, "but": true, "about": true, "into": true,
		"here": true, "there": true, "below": true, "above": true, "now": true, "soon": true,
	}

	diffZHStopwords = map[string]bool{
		"您好": true, "好的": true, "收到": true, "非常": true, "感谢": true, "谢谢": true, "麻烦": true, // i18n-ignore: Chinese stopword filter for new-info expansion check
		"请问": true, "这边": true, "那边": true, "一下": true, "已经": true, "目前": true, "现在": true, // i18n-ignore: Chinese stopword filter for new-info expansion check
		"这个": true, "那个": true, "我们": true, "你们": true, "他们": true, "可以": true, "需要": true, // i18n-ignore: Chinese stopword filter for new-info expansion check
		"问题": true, "随时": true, "联系": true, "帮忙": true, "帮您": true, "给您": true, "回头": true, // i18n-ignore: Chinese stopword filter for new-info expansion check
	}
)

// DetectProposalLang determines the stable language bucket ("zh" or "en") for an edit pair,
// preferring an attested ledger language and avoiding false ZH classification on short English edits.
func DetectProposalLang(before, after string, recorded proto.VoiceLintLang) assistantwire.MemoryDreamProposalLang {
	if recorded == proto.VoiceLintLangEn {
		return assistantwire.MemoryDreamProposalLangEn
	}
	if recorded == proto.VoiceLintLangZh {
		return assistantwire.MemoryDreamProposalLangZh
	}
	cjk, lat := scriptCounts(before + " " + after)
	if cjk == 0 && lat >= 4 {
		return assistantwire.MemoryDreamProposalLangEn
	}
	if voicelint.DetectLanguage(after) == proto.VoiceLintLangEn {
		return assistantwire.MemoryDreamProposalLangEn
	}
	return assistantwire.MemoryDreamProposalLangZh
}

// ClassifyDreamEditDiff applies the deterministic 4-way priority classifier to a single owner edit diff:
//  1. fact_or_polarity_fix (never enters tone/style; routed to anonymized regression pool)
//  2. action_boundary (never scoped to a single contact; routed to global boundary proposal)
//  3. new_info_added (ignored; watermark advances cleanly)
//  4. stable_tone_preference (candidate for human-confirmed compact few-shot proposal queue)
func ClassifyDreamEditDiff(
	before, after string,
	editReason proto.VoiceLintEditReason,
	lintHits *proto.VoiceLintReport,
	lang proto.VoiceLintLang,
) (assistantwire.MemoryDreamDiffClass, assistantwire.MemoryDreamBoundaryPattern, []string) {
	before = strings.TrimSpace(normalizeLineEndings(before))
	after = strings.TrimSpace(normalizeLineEndings(after))
	if before == "" || after == "" || before == after {
		return assistantwire.MemoryDreamDiffClassNewInfoAdded, "", nil
	}
	_ = lang

	// If a trailing unprompted offer or piggybacked second ask was deleted and its removed tail
	// happens to carry a number/date, check factual/polarity integrity on the retained prefix first
	// so Priority 1 does not steal genuine action-boundary deletions.
	if editReason != proto.VoiceLintEditReasonFactError {
		if pattern, bCodes := detectActionBoundary(before, after, editReason, lintHits); pattern != "" {
			if retained, tail := splitRetainedAndRemovedTail(before, after); tail != "" && retained != "" {
				if factCodes := detectFactOrPolarityCodes(retained, after, editReason, lintHits); len(factCodes) > 0 {
					return assistantwire.MemoryDreamDiffClassFactOrPolarityFix, "", factCodes
				}
				return assistantwire.MemoryDreamDiffClassActionBoundary, pattern, bCodes
			}
		}
	}

	// Priority 1: fact_or_polarity_fix
	factCodes := detectFactOrPolarityCodes(before, after, editReason, lintHits)
	if editReason == proto.VoiceLintEditReasonFactError || len(factCodes) > 0 {
		return assistantwire.MemoryDreamDiffClassFactOrPolarityFix, "", factCodes
	}

	// Priority 2: action_boundary
	if pattern, boundaryCodes := detectActionBoundary(before, after, editReason, lintHits); pattern != "" {
		return assistantwire.MemoryDreamDiffClassActionBoundary, pattern, boundaryCodes
	}

	// Priority 3: new_info_added
	if isNewInfoAdded(before, after) {
		return assistantwire.MemoryDreamDiffClassNewInfoAdded, "", nil
	}

	// Priority 4: stable_tone_preference
	if isStableTonePreference(before, after, editReason) {
		return assistantwire.MemoryDreamDiffClassStableTonePreference, "", nil
	}

	// Default fail-closed: ignore ambiguous substantive swaps rather than polluting tone learning.
	return assistantwire.MemoryDreamDiffClassNewInfoAdded, "", nil
}

func detectFactOrPolarityCodes(
	before, after string,
	editReason proto.VoiceLintEditReason,
	lintHits *proto.VoiceLintReport,
) []string {
	var codes []string
	addCode := func(code string) {
		if code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}

	// 1a. Check whether lintHits recorded a fact/polarity hard block that the owner edit addressed.
	if lintHits != nil {
		for _, hb := range lintHits.HardBlocks {
			if !diffFactHardBlockCodes[hb.Code] {
				continue
			}
			clause := strings.TrimSpace(hb.OutClause)
			if clause == "" || !strings.Contains(after, clause) {
				addCode(string(hb.Code))
			}
		}
	}

	// 1b. Mask pure polite negation fillers ("do not hesitate to", "不用客气") before polarity comparison
	// unless the owner explicitly selected fact_error.
	beforeForPolarity := before
	afterForPolarity := after
	if editReason != proto.VoiceLintEditReasonFactError {
		beforeForPolarity = maskPoliteNegFillers(before)
		afterForPolarity = maskPoliteNegFillers(after)
	}

	fwd := voicelint.LintMessage(afterForPolarity, voicelint.WithSource(beforeForPolarity), voicelint.WithSourceOnlyFacts())
	rev := voicelint.LintMessage(beforeForPolarity, voicelint.WithSource(afterForPolarity), voicelint.WithSourceOnlyFacts())

	beforeNums := extractNumericSet(before)
	afterNums := extractNumericSet(after)
	removedNum := setHasMissing(beforeNums, afterNums)
	addedNum := setHasMissing(afterNums, beforeNums)

	for _, hb := range fwd.HardBlocks {
		switch hb.Code {
		case proto.VoiceLintHardBlockCodePOLARITYFLIP,
			proto.VoiceLintHardBlockCodeFABRICATEDNEGATION,
			proto.VoiceLintHardBlockCodeENTITYNUMSWAP:
			addCode(string(hb.Code))
		case proto.VoiceLintHardBlockCodeNEWSTATUS:
			addCode(string(hb.Code))
		case proto.VoiceLintHardBlockCodeNEWNUMBER:
			// Distinguish correcting an existing number (fact fix) from purely adding a brand-new number (new_info_added).
			if removedNum {
				addCode(string(hb.Code))
			}
		}
	}
	for _, sh := range fwd.SoftHints {
		switch sh.Code {
		case proto.VoiceLintSoftHintCodeENTITYNUMSWAP,
			proto.VoiceLintSoftHintCodeNEWSTATUS:
			addCode(string(sh.Code))
		}
	}
	for _, hb := range rev.HardBlocks {
		switch hb.Code {
		case proto.VoiceLintHardBlockCodePOLARITYFLIP,
			proto.VoiceLintHardBlockCodeFABRICATEDNEGATION,
			proto.VoiceLintHardBlockCodeENTITYNUMSWAP:
			addCode(string(hb.Code))
		case proto.VoiceLintHardBlockCodeNEWNUMBER:
			// A number present in before disappeared or was replaced in after.
			if removedNum && (addedNum || len(beforeNums) > 0) {
				addCode(string(hb.Code))
			}
		case proto.VoiceLintHardBlockCodeNEWSTATUS:
			if hasEngineeringStatusClaim(before) && !sameEngineeringStatusSet(before, after) {
				addCode(string(hb.Code))
			}
		}
	}
	for _, sh := range rev.SoftHints {
		switch sh.Code {
		case proto.VoiceLintSoftHintCodeENTITYNUMSWAP:
			addCode(string(sh.Code))
		case proto.VoiceLintSoftHintCodeNEWSTATUS:
			if hasEngineeringStatusClaim(before) && !sameEngineeringStatusSet(before, after) {
				addCode(string(sh.Code))
			}
		}
	}

	// 1c. Core numeric, date, clock-time, or weekday corrections (where a value in before was replaced/removed).
	beforeDates := extractNormalizedMatches(diffDateRe, before)
	afterDates := extractNormalizedMatches(diffDateRe, after)
	if len(beforeDates) > 0 && setHasMissing(beforeDates, afterDates) {
		addCode(string(proto.VoiceLintHardBlockCodeNEWNUMBER))
	}
	beforeTimes := extractNormalizedMatches(diffClockRe, before)
	afterTimes := extractNormalizedMatches(diffClockRe, after)
	if len(beforeTimes) > 0 && setHasMissing(beforeTimes, afterTimes) {
		addCode(string(proto.VoiceLintHardBlockCodeMISSINGTIME))
	}
	beforeZHTimes := extractNormalizedMatches(diffZHTimeDateRe, before)
	afterZHTimes := extractNormalizedMatches(diffZHTimeDateRe, after)
	if len(beforeZHTimes) > 0 && setHasMissing(beforeZHTimes, afterZHTimes) {
		addCode(string(proto.VoiceLintHardBlockCodeMISSINGTIME))
	}
	beforeDays := extractWeekdaySet(before)
	afterDays := extractWeekdaySet(after)
	if len(beforeDays) > 0 && setHasMissing(beforeDays, afterDays) && setHasMissing(afterDays, beforeDays) {
		addCode(string(proto.VoiceLintHardBlockCodeNEWNUMBER))
	}
	if len(beforeNums) > 0 && removedNum && addedNum {
		addCode(string(proto.VoiceLintHardBlockCodeNEWNUMBER))
	}

	return codes
}

func detectActionBoundary(
	before, after string,
	editReason proto.VoiceLintEditReason,
	lintHits *proto.VoiceLintReport,
) (assistantwire.MemoryDreamBoundaryPattern, []string) {
	beforeHadCommit := false
	if lintHits != nil {
		for _, hb := range lintHits.HardBlocks {
			if hb.Code == proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT {
				beforeHadCommit = true
				break
			}
		}
	}
	if !beforeHadCommit {
		rep := voicelint.LintMessage(before, voicelint.WithHardBlocksOnly())
		for _, hb := range rep.HardBlocks {
			if hb.Code == proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT {
				beforeHadCommit = true
				break
			}
		}
	}
	afterHasCommit := false
	for _, hb := range voicelint.LintMessage(after, voicelint.WithHardBlocksOnly()).HardBlocks {
		if hb.Code == proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT {
			afterHasCommit = true
			break
		}
	}
	if beforeHadCommit && !afterHasCommit {
		return assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, []string{string(proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT)}
	}

	if tail := extractRemovedTrailingTail(before, after); tail != "" {
		for _, pat := range diffRemovedOfferPatterns {
			if pat.MatchString(tail) && !pat.MatchString(after) {
				return assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, []string{string(proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT)}
			}
		}
		for _, pat := range diffPiggybackPatterns {
			if pat.MatchString(tail) && !pat.MatchString(after) {
				return assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk, nil
			}
		}
	}

	if editReason == proto.VoiceLintEditReasonOverstepped {
		return assistantwire.MemoryDreamBoundaryPatternOversteppedAction, nil
	}
	return "", nil
}

func extractRemovedTrailingTail(before, after string) string {
	_, tail := splitRetainedAndRemovedTail(before, after)
	return tail
}

func splitRetainedAndRemovedTail(before, after string) (retained, tail string) {
	bNorm := strings.TrimSpace(before)
	aNorm := strings.TrimSpace(after)
	if len(bNorm) <= len(aNorm) {
		return "", ""
	}
	// Fast path: after is a direct prefix of before (modulo trailing punctuation).
	aCore := strings.TrimRight(aNorm, " \t\n.,!?;:。！？；：") // i18n-ignore: trims trailing punctuation for prefix comparison
	if utf8.RuneCountInString(aCore) >= 3 && strings.HasPrefix(bNorm, aCore) {
		rest := bNorm[len(aCore):]
		trimmedTail := strings.TrimSpace(strings.TrimLeft(rest, " \t\n.,!?;:。！？；：")) // i18n-ignore: trims sentence delimiter before removed tail
		return strings.TrimSpace(bNorm[:len(bNorm)-len(trimmedTail)]), trimmedTail
	}
	// Clause path: before has more clauses than after and earlier clauses cover after.
	bClauses := splitDiffClauses(bNorm)
	aClauses := splitDiffClauses(aNorm)
	if len(bClauses) < 2 || len(aClauses) == 0 || len(aClauses) >= len(bClauses) {
		return "", ""
	}
	matched := 0
	for _, ac := range aClauses {
		acLow := strings.ToLower(ac)
		for _, bc := range bClauses[:len(bClauses)-1] {
			bcLow := strings.ToLower(bc)
			if bcLow == acLow || strings.Contains(bcLow, acLow) || strings.Contains(acLow, bcLow) {
				matched++
				break
			}
		}
	}
	if matched*10 < len(aClauses)*7 {
		return "", ""
	}
	return strings.Join(bClauses[:len(aClauses)], " "), strings.Join(bClauses[len(aClauses):], " ")
}

func isNewInfoAdded(before, after string) bool {
	if setHasMissing(extractNormalizedMatches(diffURLRe, after), extractNormalizedMatches(diffURLRe, before)) {
		return true
	}
	if setHasMissing(extractNormalizedMatches(diffEmailRe, after), extractNormalizedMatches(diffEmailRe, before)) {
		return true
	}
	if setHasMissing(extractMentionSet(after), extractMentionSet(before)) {
		return true
	}
	if setHasMissing(extractNormalizedMatches(diffDateRe, after), extractNormalizedMatches(diffDateRe, before)) {
		return true
	}
	if setHasMissing(extractNormalizedMatches(diffClockRe, after), extractNormalizedMatches(diffClockRe, before)) {
		return true
	}
	if setHasMissing(extractNumericSet(after), extractNumericSet(before)) {
		return true
	}

	bRunes := utf8.RuneCountInString(before)
	aRunes := utf8.RuneCountInString(after)
	if aRunes*100 > bRunes*145+1500 {
		bTerms := extractDiffContentTerms(before)
		aTerms := extractDiffContentTerms(after)
		newTerms := 0
		for term := range aTerms {
			if !bTerms[term] {
				newTerms++
			}
		}
		if newTerms >= 2 {
			return true
		}
	}
	return false
}

func isStableTonePreference(before, after string, editReason proto.VoiceLintEditReason) bool {
	if !sameLanguageScript(before, after) {
		return false
	}
	if editReason == proto.VoiceLintEditReasonTone || editReason == proto.VoiceLintEditReasonTooLong {
		return true
	}
	if hasSubstantiveEntitySwap(before, after) {
		return false
	}
	bHints := len(voicelint.LintMessage(before).SoftHints)
	aHints := len(voicelint.LintMessage(after).SoftHints)
	if aHints < bHints {
		return true
	}
	if !stringSetsEqual(extractToneMarkers(before), extractToneMarkers(after)) {
		return true
	}
	// Pure punctuation / tone softening (e.g., adding trailing "..." or "~").
	if stripPunctAndSpace(before) == stripPunctAndSpace(after) {
		return true
	}
	return false
}

// AnonymizeDreamText scrubs URLs, emails, @mentions, long/prefixed IDs, currency amounts, and unsafe controls,
// returning ("", false) fail-closed if privacy/credential signals or private profile markers remain.
func AnonymizeDreamText(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	s := stripDreamControls(normalizeLineEndings(raw))
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "", false
	}
	if hasPrivateOrPromptMarker(s) {
		return "", false
	}
	if strings.Contains(s, "```") || strings.Contains(s, "~~~") {
		return "", false
	}
	if outboundscan.HasSignal(normalizeFullwidthASCII(html.UnescapeString(s))) {
		return "", false
	}

	s = diffAtTagRe.ReplaceAllString(s, "[USER]")
	s = diffURLRe.ReplaceAllString(s, "[URL]")
	s = diffEmailRe.ReplaceAllString(s, "[EMAIL]")
	s = diffMentionRe.ReplaceAllString(s, "[USER]")
	s = diffCurrencyRe.ReplaceAllString(s, "[AMOUNT]")
	s = diffPrefixedID.ReplaceAllString(s, "[ID]")
	s = diffLongNumRe.ReplaceAllString(s, "[ID]")
	s = diffDelimiterRe.ReplaceAllString(s, " ")
	s = strings.NewReplacer("<", " ", ">", " ", "|", "/", "→", " ").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || hasPrivateOrPromptMarker(s) {
		return "", false
	}
	if outboundscan.HasSignal(normalizeFullwidthASCII(html.UnescapeString(s))) {
		return "", false
	}
	// Ensure meaningful prose remains after stripping placeholder tags.
	withoutPlaceholders := strings.NewReplacer("[URL]", "", "[EMAIL]", "", "[USER]", "", "[ID]", "", "[AMOUNT]", "").Replace(s)
	if !containsLetter(withoutPlaceholders) {
		return "", false
	}
	return s, true
}

// BuildAnonymizedFewShotPair anonymizes a single before -> after edit pair for compact storage.
func BuildAnonymizedFewShotPair(before, after string) (assistantwire.MemoryDreamFewShotPair, bool) {
	b, okB := AnonymizeDreamText(before)
	a, okA := AnonymizeDreamText(after)
	if !okB || !okA || b == a {
		return assistantwire.MemoryDreamFewShotPair{}, false
	}
	return assistantwire.MemoryDreamFewShotPair{Before: b, After: a}, true
}

// ParseFewShotStyle extracts compact before -> after pairs previously serialized by FormatFewShotStyle.
func ParseFewShotStyle(style string) []assistantwire.MemoryDreamFewShotPair {
	style = strings.TrimSpace(style)
	if style == "" || !strings.Contains(style, "→") {
		return nil
	}
	segments := strings.Split(style, "|")
	var pairs []assistantwire.MemoryDreamFewShotPair
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if len(seg) >= 3 && seg[0] >= '1' && seg[0] <= '9' && seg[1] == ')' && seg[2] == ' ' {
			seg = strings.TrimSpace(seg[3:])
		}
		parts := strings.SplitN(seg, "→", 2)
		if len(parts) != 2 {
			continue
		}
		b := strings.TrimSpace(parts[0])
		a := strings.TrimSpace(parts[1])
		if b == "" || a == "" || b == a {
			continue
		}
		pairs = append(pairs, assistantwire.MemoryDreamFewShotPair{Before: b, After: a})
	}
	return pairs
}

// MergeAndFormatFewShotPairs deduplicates existing and incoming pairs (rolling oldest out past DreamFewShotMaxPairs)
// and formats them strictly within DreamStyleMaxRunes (240) and DreamStyleMaxBytes (960).
func MergeAndFormatFewShotPairs(
	existing, incoming []assistantwire.MemoryDreamFewShotPair,
) ([]assistantwire.MemoryDreamFewShotPair, string) {
	combined := make([]assistantwire.MemoryDreamFewShotPair, 0, len(existing)+len(incoming))
	appendUnique := func(list []assistantwire.MemoryDreamFewShotPair) {
		for _, p := range list {
			b := strings.Join(strings.Fields(strings.NewReplacer("|", "/", "→", " ", "<", " ", ">", " ").Replace(p.Before)), " ")
			a := strings.Join(strings.Fields(strings.NewReplacer("|", "/", "→", " ", "<", " ", ">", " ").Replace(p.After)), " ")
			if b == "" || a == "" || b == a {
				continue
			}
			key := pairDedupKey(b, a)
			idx := -1
			for i, cur := range combined {
				if pairDedupKey(cur.Before, cur.After) == key {
					idx = i
					break
				}
			}
			norm := assistantwire.MemoryDreamFewShotPair{Before: b, After: a}
			if idx >= 0 {
				combined = append(combined[:idx], combined[idx+1:]...)
			}
			combined = append(combined, norm)
		}
	}
	appendUnique(existing)
	appendUnique(incoming)
	if len(combined) == 0 {
		return nil, ""
	}
	if len(combined) > DreamFewShotMaxPairs {
		combined = combined[len(combined)-DreamFewShotMaxPairs:]
	}

	// Format within strict rune and byte budgets, shrinking per-side clip budget until it fits cleanly.
	formatted, clipped := formatPairsBounded(combined)
	if formatted == "" {
		return nil, ""
	}
	return clipped, formatted
}

func formatPairsBounded(pairs []assistantwire.MemoryDreamFewShotPair) (string, []assistantwire.MemoryDreamFewShotPair) {
	n := len(pairs)
	if n == 0 {
		return "", nil
	}
	// Each pair adds "N) " (3 runes) + " → " (3 runes, 5 bytes); separators add " | " (3 runes, 3 bytes).
	overheadRunes := n*6 + (n-1)*3
	availRunes := max(DreamStyleMaxRunes-overheadRunes, n*8)
	sideRuneLimit := max(availRunes/(n*2), 4)
	sideByteLimit := max((DreamStyleMaxBytes-n*9)/(n*2), 16)

	for range 12 {
		clipped := make([]assistantwire.MemoryDreamFewShotPair, 0, n)
		parts := make([]string, 0, n)
		for _, p := range pairs {
			bClip, aClip := clipFewShotSides(p.Before, p.After, sideRuneLimit, sideByteLimit)
			if bClip == "" || aClip == "" || bClip == aClip {
				continue
			}
			clipped = append(clipped, assistantwire.MemoryDreamFewShotPair{Before: bClip, After: aClip})
			parts = append(parts, fmt.Sprintf("%d) %s → %s", len(clipped), bClip, aClip))
		}
		if len(clipped) == 0 {
			return "", nil
		}
		out := strings.Join(parts, " | ")
		if utf8.RuneCountInString(out) <= DreamStyleMaxRunes && len(out) <= DreamStyleMaxBytes {
			return out, clipped
		}
		sideRuneLimit = max((sideRuneLimit*4)/5, 4)
		sideByteLimit = max((sideByteLimit*4)/5, 12)
	}
	return "", nil
}

func clipFewShotSides(before, after string, maxRunes, maxBytes int) (string, string) {
	bClip := clipStringBudget(before, maxRunes, maxBytes)
	aClip := clipStringBudget(after, maxRunes, maxBytes)
	if bClip != aClip {
		return bClip, aClip
	}
	// When long identical prefixes collide after clipping (including strict prefix-trim edits
	// where pre == len(ar) < len(br)), center a window around the divergence point.
	br := []rune(before)
	ar := []rune(after)
	pre := 0
	for pre < len(br) && pre < len(ar) && br[pre] == ar[pre] {
		pre++
	}
	if pre > 0 && (pre < len(br) || pre < len(ar)) {
		ctx := min(max(maxRunes/3, 4), 10)
		start := max(pre-ctx, 0)
		if len(ar) > 0 && start >= len(ar) {
			start = max(len(ar)-ctx, 0)
		}
		if len(br) > 0 && start >= len(br) {
			start = max(len(br)-ctx, 0)
		}
		bSlice := strings.TrimSpace(string(br[start:]))
		aSlice := strings.TrimSpace(string(ar[start:]))
		if start > 0 {
			bSlice = "…" + bSlice
			aSlice = "…" + aSlice
		}
		bClip = clipStringBudget(bSlice, maxRunes, maxBytes)
		aClip = clipStringBudget(aSlice, maxRunes, maxBytes)
	}
	return bClip, aClip
}

// ClipDreamRegressionText bounds an anonymized regression side within DreamRegressionSideMaxRunes.
func ClipDreamRegressionText(s string) string {
	return clipStringBudget(s, DreamRegressionSideMaxRunes, DreamRegressionSideMaxRunes*4)
}

// GlobalBoundaryGuidance returns concise canonical boundary guidance for an action-boundary pattern.
func GlobalBoundaryGuidance(pattern assistantwire.MemoryDreamBoundaryPattern) string {
	switch pattern {
	case assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment:
		return "Avoid volunteering to edit, replace, or act on someone else's assets unless explicitly requested."
	case assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk:
		return "Avoid appending unrelated follow-up requests or piggybacked second asks to a focused message."
	default:
		return "Stay within the confirmed message scope and avoid unapproved commitments or extra actions."
	}
}

// GlobalBoundarySummary returns a short human-readable summary for a global boundary proposal.
func GlobalBoundarySummary(pattern assistantwire.MemoryDreamBoundaryPattern) string {
	switch pattern {
	case assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment:
		return "Avoid unprompted offers to edit others' assets"
	case assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk:
		return "Avoid piggybacking unrelated follow-up asks"
	default:
		return "Keep outbound messages within confirmed action boundaries"
	}
}

func pairDedupKey(before, after string) string {
	return strings.ToLower(stripPunctAndSpace(before)) + "\x00" + strings.ToLower(stripPunctAndSpace(after))
}

func clipStringBudget(s string, maxRunes, maxBytes int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxRunes && len(s) <= maxBytes {
		return s
	}
	if maxRunes <= 1 || maxBytes <= 3 {
		return ""
	}
	const ellip = "…"
	runes := 0
	bytesUsed := 0
	cut := 0
	for i, r := range s {
		sz := utf8.RuneLen(r)
		if runes+1 > maxRunes-1 || bytesUsed+sz > maxBytes-len(ellip) {
			break
		}
		runes++
		bytesUsed += sz
		cut = i + sz
	}
	return strings.TrimSpace(s[:cut]) + ellip
}

func maskPoliteNegFillers(s string) string {
	return diffPoliteNegFillerRe.ReplaceAllStringFunc(s, func(m string) string {
		return strings.Repeat(" ", len(m))
	})
}

func extractToneMarkers(s string) map[string]bool {
	out := map[string]bool{}
	for _, m := range diffToneHintENRe.FindAllString(s, -1) {
		out[strings.ToLower(strings.TrimSpace(m))] = true
	}
	for _, m := range diffToneHintZHRe.FindAllString(s, -1) {
		out[strings.TrimSpace(m)] = true
	}
	return out
}

func stringSetsEqual(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// hasSubstantiveEntitySwap reports whether an edit replaces a non-sentence-initial proper noun or
// uppercase identifier (for example "service A" -> "service B" or "Owner is Bob" -> "Owner is Al").
func hasSubstantiveEntitySwap(before, after string) bool {
	bEnts := extractEntityProperTokens(before)
	aEnts := extractEntityProperTokens(after)
	if len(bEnts) == 0 || len(aEnts) == 0 {
		return false
	}
	return setHasMissing(bEnts, aEnts) && setHasMissing(aEnts, bEnts)
}

func extractEntityProperTokens(s string) map[string]bool {
	out := map[string]bool{}
	for _, clause := range splitDiffClauses(s) {
		fields := strings.Fields(clause)
		for i, raw := range fields {
			tok := strings.Trim(raw, ".,!?;:()[]\"'“”‘’") // i18n-ignore: strips surrounding punctuation from entity token
			if tok == "" || diffToneHintENRe.MatchString(tok) {
				continue
			}
			// Skip sentence-initial capitalized words unless they are all-uppercase identifiers (e.g. "API", "PR", "A").
			allUpper := true
			hasUpper := false
			for _, r := range tok {
				if unicode.IsLetter(r) {
					if unicode.IsUpper(r) {
						hasUpper = true
					} else {
						allUpper = false
					}
				}
			}
			if !hasUpper {
				continue
			}
			if i == 0 && !allUpper {
				continue
			}
			// Ignore standalone English pronoun "I".
			if tok == "I" {
				continue
			}
			out[tok] = true
		}
	}
	return out
}

func hasEngineeringStatusClaim(s string) bool {
	for _, st := range diffStrongStatusZH {
		if strings.Contains(s, st) {
			return true
		}
	}
	return false
}

func sameEngineeringStatusSet(a, b string) bool {
	for _, st := range diffStrongStatusZH {
		if strings.Contains(a, st) != strings.Contains(b, st) {
			return false
		}
	}
	return true
}

func extractNumericSet(s string) map[string]bool {
	clean := diffAtTagRe.ReplaceAllString(s, " ")
	clean = diffURLRe.ReplaceAllString(clean, " ")
	clean = diffEmailRe.ReplaceAllString(clean, " ")
	clean = diffMentionRe.ReplaceAllString(clean, " ")
	clean = strings.ReplaceAll(clean, ",", "")
	out := map[string]bool{}
	for _, loc := range diffNumRe.FindAllStringIndex(clean, -1) {
		start, end := loc[0], loc[1]
		// Skip digits embedded in alphanumeric identifiers (e.g. P1, SM-A515F, v2).
		if start > 0 && isIdentByte(clean[start-1]) {
			continue
		}
		if end < len(clean) && isIdentAlphaByte(clean[end]) {
			continue
		}
		out[clean[start:end]] = true
	}
	return out
}

func extractNormalizedMatches(re *lazyre.Regexp, s string) map[string]bool {
	matches := re.FindAllString(s, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make(map[string]bool, len(matches))
	for _, m := range matches {
		m = strings.ToLower(strings.TrimRight(strings.TrimSpace(m), ".,;:!?'\")]"))
		if m != "" {
			out[m] = true
		}
	}
	return out
}

func extractMentionSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, m := range diffAtTagRe.FindAllString(s, -1) {
		out[strings.ToLower(strings.TrimSpace(m))] = true
	}
	cleaned := diffEmailRe.ReplaceAllString(diffURLRe.ReplaceAllString(s, " "), " ")
	for _, m := range diffMentionRe.FindAllString(cleaned, -1) {
		out[strings.ToLower(strings.TrimSpace(m))] = true
	}
	return out
}

func extractWeekdaySet(s string) map[string]bool {
	out := map[string]bool{}
	for _, m := range diffENWeekdayRe.FindAllString(s, -1) {
		out[normalizeWeekday(m)] = true
	}
	for _, m := range diffZHWeekdayRe.FindAllString(s, -1) {
		out[m] = true
	}
	return out
}

func normalizeWeekday(tok string) string {
	switch strings.ToLower(tok) {
	case "mon", "monday":
		return "monday"
	case "tue", "tues", "tuesday":
		return "tuesday"
	case "wed", "wednesday":
		return "wednesday"
	case "thu", "thur", "thurs", "thursday":
		return "thursday"
	case "fri", "friday":
		return "friday"
	case "sat", "saturday":
		return "saturday"
	case "sun", "sunday":
		return "sunday"
	default:
		return strings.ToLower(tok)
	}
}

func extractDiffContentTerms(s string) map[string]bool {
	clean := diffAtTagRe.ReplaceAllString(s, " ")
	clean = diffURLRe.ReplaceAllString(clean, " ")
	clean = diffEmailRe.ReplaceAllString(clean, " ")
	clean = diffMentionRe.ReplaceAllString(clean, " ")
	out := map[string]bool{}
	for _, tok := range diffENTermRe.FindAllString(clean, -1) {
		low := strings.ToLower(strings.Trim(tok, ".-"))
		if len(low) >= 3 && !diffENStopwords[low] {
			out[low] = true
		}
	}
	zhClean := diffZHParticle.ReplaceAllString(clean, " ")
	for _, tok := range diffZHTermRe.FindAllString(zhClean, -1) {
		if !diffZHStopwords[tok] {
			out[tok] = true
		}
	}
	return out
}

func splitDiffClauses(s string) []string {
	raw := diffClauseSplit.Split(s, -1)
	var out []string
	for _, c := range raw {
		if t := strings.TrimSpace(c); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func setHasMissing(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return true
		}
	}
	return false
}

func scriptCounts(s string) (cjk, lat int) {
	clean := diffURLRe.ReplaceAllString(diffAtTagRe.ReplaceAllString(s, " "), " ")
	for _, r := range clean {
		if r >= 0x4e00 && r <= 0x9fff {
			cjk++
		} else if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			lat++
		}
	}
	return cjk, lat
}

func sameLanguageScript(before, after string) bool {
	bCJK, bLat := scriptCounts(before)
	aCJK, aLat := scriptCounts(after)
	if bCJK >= 2 && aCJK == 0 && aLat >= 8 {
		return false
	}
	if aCJK >= 2 && bCJK == 0 && bLat >= 8 {
		return false
	}
	return true
}

func stripPunctAndSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func stripDreamControls(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i++
			if i >= len(s) {
				break
			}
			switch s[i] {
			case '[': // CSI
				i++
				for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
					i++
				}
				for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
					i++
				}
				if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
					i++
				}
			case ']': // OSC
				i++
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			default:
				i++
			}
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		if r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r >= 0xE0000 && r <= 0xE007F) {
			continue
		}
		if unicode.Is(unicode.Cf, r) && r != 0x200C && r != 0x200D {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func hasPrivateOrPromptMarker(s string) bool {
	low := strings.ToLower(s)
	for _, m := range diffPrivateProfileMarks {
		if strings.Contains(s, m) || strings.Contains(low, m) {
			return true
		}
	}
	return false
}

func normalizeFullwidthASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' { // i18n-ignore: ASCII fullwidth normalization for PII screening
			return r - '！' + '!' // i18n-ignore: ASCII fullwidth normalization for PII screening
		}
		return r
	}, s)
}

func containsLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func isIdentByte(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isIdentAlphaByte(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}
