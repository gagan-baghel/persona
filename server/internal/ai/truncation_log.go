package ai

import (
	"cmp"
	"math"
)

// outputBreakdown tracks how an upstream reply spent its output budget between
// thinking/reasoning and answer text. It stores only token and rune counts—never
// any prompt, thinking, or answer text—so truncation logs remain content-free.
type outputBreakdown struct {
	reportedThinking int  // exact thinking/reasoning tokens from provider usage metadata
	reportedAnswer   int  // exact answer tokens when reported separately (e.g. Gemini)
	hasAnswerTokens  bool // true when reportedAnswer is authoritative rather than derived by subtraction
	thinkingRunes    int  // rune count across thinking/reasoning blocks or deltas
	answerRunes      int  // rune count across answer text blocks or deltas
}

// truncationBreakdown resolves thinking vs. answer tokens and how they were obtained:
//   - "usage": provider usage metadata reported reasoning/thinking tokens directly
//   - "blocks": output_tokens split proportionally from observed thinking/text rune counts
//   - "unknown": neither usage breakdown nor block lengths were available
func truncationBreakdown(outputTokens int, b outputBreakdown) (thinking, answer int, source string) {
	if b.reportedThinking > 0 {
		if b.hasAnswerTokens {
			return b.reportedThinking, max(0, b.reportedAnswer), "usage"
		}
		if outputTokens > 0 {
			return b.reportedThinking, max(0, outputTokens-b.reportedThinking), "usage"
		}
		return b.reportedThinking, 0, "usage"
	}
	totalRunes := b.thinkingRunes + b.answerRunes
	if outputTokens > 0 && totalRunes > 0 {
		if b.thinkingRunes == 0 {
			return 0, outputTokens, "blocks"
		}
		if b.answerRunes == 0 {
			return outputTokens, 0, "blocks"
		}
		t := int(math.Round(float64(outputTokens) * float64(b.thinkingRunes) / float64(totalRunes)))
		if t == 0 {
			t = 1
		} else if t >= outputTokens && outputTokens > 1 {
			t = outputTokens - 1
		}
		return t, max(0, outputTokens-t), "blocks"
	}
	if b.hasAnswerTokens && b.reportedAnswer > 0 {
		return 0, b.reportedAnswer, "usage"
	}
	return 0, 0, "unknown"
}

func logTruncatedReply(api, model string, maxTokens int, disableThinking bool, reply Reply, b outputBreakdown) {
	thinking, answer, source := truncationBreakdown(reply.Usage.OutputTokens, b)
	logf("ai: reply truncated api=%s model=%s max_tokens=%d output_tokens=%d thinking_tokens=%d answer_tokens=%d breakdown=%s disable_thinking=%t",
		cmp.Or(api, "messages"), cmp.Or(model, "unknown"), maxTokens, reply.Usage.OutputTokens, thinking, answer, source, disableThinking)
}
