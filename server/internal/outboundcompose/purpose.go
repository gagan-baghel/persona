package outboundcompose

import (
	"strings"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// Effective-purpose resolution and group-review gating retained for the hook
// enforce length budget and wire purpose. The deterministic Group Review
// text evaluation was removed with the Core IM engine; the style extension
// owns those product signals and returns them as annotations.

// GroupReviewMinRecipients is the minimum group size that triggers the Group Review Contract.
// Unknown recipient counts (0) and small groups (< 5) stay quiet with zero live RPCs.
const GroupReviewMinRecipients = 5

// ResolveEffectivePurpose resolves the effective communication purpose for Group Review Contract
// gating. An explicit valid env.Intent() is always respected verbatim and NEVER upgraded (e.g.,
// PurposeReview is never upgraded to PurposeSignoff). When Intent is absent, review or signoff
// asks are detected deterministically from env.Draft() + env.Ask(), excluding pure past-tense
// status reports that carry no active request or question.
func ResolveEffectivePurpose(env visiblewrite.Envelope) visiblewrite.IntentPurpose {
	if intent, ok := env.Intent(); ok && intent.Purpose().Valid() {
		return intent.Purpose()
	}
	ask := stripHTTPURLsForReview(normalizeLF(env.Ask()))
	draft := stripHTTPURLsForReview(normalizeLF(env.Draft()))
	combined := strings.TrimSpace(ask + "\n" + draft)
	if combined == "" {
		return visiblewrite.IntentPurpose{}
	}
	if isPastTenseReviewStatusOnly(combined) {
		return visiblewrite.IntentPurpose{}
	}
	if hasActiveSignoffSignal(combined) {
		return visiblewrite.PurposeSignoff
	}
	if hasActiveReviewSignal(combined) {
		return visiblewrite.PurposeReview
	}
	return visiblewrite.IntentPurpose{}
}

// GroupReviewRequired reports whether the Group Review Contract applies: ONLY when pack is a group
// with >= 5 known recipients and the effective purpose is review or signoff. Fails quiet when
// recipient count is 0 (unknown) or < 5 with zero live RPCs.
func GroupReviewRequired(env visiblewrite.Envelope, pack ContextPack) bool {
	if !pack.IsGroup() || pack.RecipientCount() < GroupReviewMinRecipients {
		return false
	}
	p := ResolveEffectivePurpose(env)
	return p == visiblewrite.PurposeReview || p == visiblewrite.PurposeSignoff
}

func isPastTenseReviewStatusOnly(text string) bool {
	if hasActiveRequestCue(text) {
		return false
	}
	low := strings.ToLower(text)
	for _, marker := range []string{
		"已评审", "已审批", "已通过", "已签字", "已拍板", "已定稿",
		"已完成评审", "已完成审批", "通过了审批", "通过了评审",
		"评审通过", "评审已通过", "评审完成", "评审完", "评审完毕", "评审过了", "评审已结束", "评审结束",
		"审批通过", "审批已通过", "审批完成", "审批完", "审批完毕", "签字完成", "拍板完成",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	for _, phrase := range []string{
		"already reviewed", "was reviewed", "has been reviewed", "been reviewed",
		"finished the review", "completed the review", "after the review",
		"review finished", "review completed", "review is done", "review was completed", "review has finished",
		"already approved", "was approved", "has been approved", "been approved",
		"signed off", "signed-off", "got approval", "received approval", "had approval",
	} {
		if strings.Contains(low, phrase) {
			return true
		}
	}
	if hasASCIIWord(low, "reviewed") || hasASCIIWord(low, "approved") {
		return true
	}
	return false
}

func stripNonAskStatusPhrases(text string) string {
	out := text
	for _, p := range []string{
		"请知悉", "请悉知", "请查收", "请放心",
		"不需要再", "不需要", "无需再", "无需", "不必再", "不必", "不用再",
	} {
		out = strings.ReplaceAll(out, p, " ")
	}
	return out
}

func stripNonAskEnglishPhrases(low string) string {
	out := low
	for _, p := range []string{
		"please note", "for your information", "fyi",
		"don't need to review", "do not need to review", "no need to review",
		"don't need to approve", "do not need to approve", "no need to approve",
		"don't need approval", "do not need approval", "no need for approval",
		"don't need to sign off", "do not need to sign off", "no need to sign off",
		"don't need", "do not need", "no need",
	} {
		out = strings.ReplaceAll(out, p, " ")
	}
	return out
}

func hasActiveRequestCue(text string) bool {
	if strings.ContainsAny(text, "?？") {
		return true
	}
	cleaned := stripNonAskStatusPhrases(text)
	for _, cue := range []string{
		"请", "麻烦", "帮忙", "需要", "希望", "建议",
		"看下", "看一下", "确认下", "确认一下", "能否", "是否", "要不要", "待确认", "待决策", "待评审", "待审批",
	} {
		if strings.Contains(cleaned, cue) {
			return true
		}
	}
	low := stripNonAskEnglishPhrases(strings.ToLower(cleaned))
	for _, phrase := range []string{
		"could you", "can you", "would you", "for review", "for sign-off", "for signoff",
		"for sign off", "for approval", "to review", "to approve", "need your", "needs your",
	} {
		if strings.Contains(low, phrase) {
			return true
		}
	}
	for _, w := range []string{"please", "pls", "kindly", "need"} {
		if hasASCIIWord(low, w) {
			return true
		}
	}
	return false
}

func hasActiveSignoffSignal(text string) bool {
	for _, cue := range []string{"审批", "签字", "拍板", "定稿"} {
		if containsNonPastCJKSignal(text, cue) {
			return true
		}
	}
	low := stripNonAskEnglishPhrases(strings.ToLower(text))
	for _, past := range []string{
		"already signed off", "was signed off", "has been signed off",
		"already approved", "was approved", "has been approved",
		"got approval", "received approval", "had approval", "passed approval",
	} {
		low = strings.ReplaceAll(low, past, " ")
	}
	if hasASCIIPhraseWordBounded(low, "sign-off") ||
		hasASCIIPhraseWordBounded(low, "sign off") ||
		hasASCIIWord(low, "signoff") ||
		hasASCIIWord(low, "approve") ||
		hasASCIIWord(low, "approval") {
		return true
	}
	return false
}

func hasActiveReviewSignal(text string) bool {
	for _, cue := range []string{
		"评审", "走查", "看下方案", "看一下方案", "确认方案", "看下文档", "看一下文档",
		"帮忙看下方案", "帮忙看下文档", "看下这个方案", "看一下这个方案", "看下这份方案",
	} {
		if containsNonPastCJKSignal(text, cue) {
			return true
		}
	}
	low := stripNonAskEnglishPhrases(strings.ToLower(text))
	for _, past := range []string{
		"finished the review", "completed the review", "after the review",
		"finished review", "completed review",
		"review finished", "review completed", "review is done", "review was completed", "review has finished",
	} {
		low = strings.ReplaceAll(low, past, " ")
	}
	compact := strings.ReplaceAll(low, " ", "")
	for _, cue := range []string{
		"帮忙review", "请review", "协助review", "看下pr", "看一下pr", "看下mr", "看一下mr",
	} {
		if strings.Contains(compact, cue) {
			return true
		}
	}
	return hasASCIIWord(low, "review")
}

// containsNonPastCJKSignal reports whether text contains cue at least once without an immediate
// past-tense or negation framing ("已", "已经", "已完成", "通过了", "不需要", "无需", "不必",
// "不用再" prefix or "通过", "完成", "完", "完毕", "过了", "结束" suffix). A distant generic word
// never overrides an immediately adjacent past-tense or negated compound.
func containsNonPastCJKSignal(text, cue string) bool {
	for offset := 0; offset < len(text); {
		idx := strings.Index(text[offset:], cue)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(cue)
		prefix := text[:start]
		suffix := text[end:]
		pastPrefix := strings.HasSuffix(prefix, "已") || strings.HasSuffix(prefix, "已经") ||
			strings.HasSuffix(prefix, "已完成") || strings.HasSuffix(prefix, "通过了") ||
			strings.HasSuffix(prefix, "已通过")
		negPrefix := strings.HasSuffix(prefix, "不需要") || strings.HasSuffix(prefix, "不需要再") ||
			strings.HasSuffix(prefix, "无需") || strings.HasSuffix(prefix, "无需再") ||
			strings.HasSuffix(prefix, "不必") || strings.HasSuffix(prefix, "不必再") ||
			strings.HasSuffix(prefix, "不用") || strings.HasSuffix(prefix, "不用再")
		pastSuffix := strings.HasPrefix(suffix, "通过") || strings.HasPrefix(suffix, "已通过") ||
			strings.HasPrefix(suffix, "完成") || strings.HasPrefix(suffix, "完毕") ||
			strings.HasPrefix(suffix, "完") || strings.HasPrefix(suffix, "过了") ||
			strings.HasPrefix(suffix, "结束") || strings.HasPrefix(suffix, "已结束")
		if !pastPrefix && !negPrefix && !pastSuffix {
			return true
		}
		offset = end
	}
	return false
}

func stripHTTPURLsForReview(s string) string {
	urls := extractDraftHTTPURLs(s)
	if len(urls) == 0 {
		return s
	}
	out := s
	for _, u := range urls {
		out = strings.ReplaceAll(out, u, " ")
	}
	return out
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
