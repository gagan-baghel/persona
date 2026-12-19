package outboundvoice

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// MaxBriefSourceFacts bounds how many factual anchor strings may be attached to a structured outbound brief.
	MaxBriefSourceFacts = 20
	// MaxBriefSourceFactsBytes bounds the total UTF-8 bytes across all source_facts items.
	MaxBriefSourceFactsBytes = 8000
	// MaxBriefSingleAskBytes bounds the UTF-8 byte length of single_ask.
	MaxBriefSingleAskBytes = 500
	// MaxBriefPriorThreadBytes bounds the UTF-8 byte length of prior_thread_ref.
	MaxBriefPriorThreadBytes = 200
)

// ValidBriefMsgType reports whether msgType is empty or one of the closed outbound brief message types.
func ValidBriefMsgType(msgType string) bool {
	switch msgType {
	case "", "notify", "ask", "reply", "handoff", "announce":
		return true
	default:
		return false
	}
}

// ValidateAndNormalizeBrief validates the optional structured brief fields on message_send
// and returns trimmed/normalized values ready for linting and durable storage.
func ValidateAndNormalizeBrief(msgType, singleAsk string, sourceFacts []string, priorThreadRef string) (string, string, []string, string, error) {
	if !utf8.ValidString(msgType) {
		return "", "", nil, "", errors.New("msg_type must be valid UTF-8")
	}
	normType := strings.TrimSpace(msgType)
	if !ValidBriefMsgType(normType) {
		return "", "", nil, "", fmt.Errorf("invalid msg_type %q: must be one of notify, ask, reply, handoff, announce", normType)
	}

	if !utf8.ValidString(singleAsk) || len(singleAsk) > MaxBriefSingleAskBytes || strings.ContainsRune(singleAsk, 0) {
		return "", "", nil, "", fmt.Errorf("single_ask must be valid UTF-8 without NUL bytes and at most %d bytes", MaxBriefSingleAskBytes)
	}
	normAsk := strings.TrimSpace(singleAsk)

	if !utf8.ValidString(priorThreadRef) || len(priorThreadRef) > MaxBriefPriorThreadBytes || strings.ContainsRune(priorThreadRef, 0) {
		return "", "", nil, "", fmt.Errorf("prior_thread_ref must be valid UTF-8 without NUL bytes and at most %d bytes", MaxBriefPriorThreadBytes)
	}
	normPrior := strings.TrimSpace(priorThreadRef)

	if len(sourceFacts) > MaxBriefSourceFacts {
		return "", "", nil, "", fmt.Errorf("source_facts allows at most %d items", MaxBriefSourceFacts)
	}
	totalBytes := 0
	var normFacts []string
	for _, raw := range sourceFacts {
		if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
			return "", "", nil, "", errors.New("source_facts items must be valid UTF-8 without NUL bytes")
		}
		totalBytes += len(raw)
		if totalBytes > MaxBriefSourceFactsBytes {
			return "", "", nil, "", fmt.Errorf("source_facts total length must be at most %d bytes", MaxBriefSourceFactsBytes)
		}
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			normFacts = append(normFacts, trimmed)
		}
	}
	return normType, normAsk, normFacts, normPrior, nil
}

// BuildLintSource joins normalized source_facts into a newline-separated reference block
// passed to voicelint.WithSource + voicelint.WithSourceOnlyFacts.
// single_ask is intentionally excluded so brief instructions never act as ground-truth facts
// (preventing false NEW_NUMBER/NEW_STATUS blocks when source_facts is empty and blocking
// commitment or entity-swap bypasses via single_ask).
func BuildLintSource(sourceFacts []string) string {
	lines := make([]string, 0, len(sourceFacts))
	for _, f := range sourceFacts {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}
