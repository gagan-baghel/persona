package settings

import (
	"errors"
	"strings"
)

// OwnerApprovalPhrases validates an explicit list of exact affirmative replies.
func OwnerApprovalPhrases(phrases []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(phrases))
	if len(phrases) > 8 {
		return nil, errors.New("owner_reply_approval_phrases accepts at most 8 phrases")
	}
	for _, phrase := range phrases {
		if phrase == "" || strings.TrimSpace(phrase) != phrase || len([]rune(phrase)) > 32 || seen[phrase] {
			return nil, errors.New("owner_reply_approval_phrases must contain unique, trimmed phrases of 1–32 characters")
		}
		seen[phrase] = true
		out = append(out, phrase)
	}
	return out, nil
}

// OwnerApprovalPhrase matches an exact reply, folding ASCII Latin capitals only.
func OwnerApprovalPhrase(phrases []string, text string) bool {
	text = ownerApprovalFoldLatin(strings.TrimSpace(text))
	for _, phrase := range phrases {
		if text == ownerApprovalFoldLatin(phrase) {
			return true
		}
	}
	return false
}

// ownerApprovalFoldLatin folds ASCII Latin capitals only. Unicode simple
// folding would make distinct non-Latin code points (for example long s and s)
// authorize one another, which is broader than an exact reply.
func ownerApprovalFoldLatin(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, text)
}

// OwnerApprovalPhrasesWithDefaults preserves an explicitly empty list while applying omitted defaults.
func OwnerApprovalPhrasesWithDefaults(phrases, defaults []string) ([]string, error) {
	if phrases == nil {
		phrases = defaults
	}
	return OwnerApprovalPhrases(phrases)
}

// OwnerApprovalPhrasesForView exposes the saved value when validation fails.
func OwnerApprovalPhrasesForView(saved, defaults []string) []string {
	phrases, err := OwnerApprovalPhrasesWithDefaults(saved, defaults)
	if err != nil {
		return saved
	}
	return phrases
}
