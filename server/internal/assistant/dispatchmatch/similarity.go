package dispatchmatch

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/textfmt"
)

const SimilarityMax = 12

type SimilarityCandidate struct {
	id         string
	subject    string
	background string
	rank       float64
}

type similarityChoice struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

// NewSimilarityCandidate constructs an immutable similarity candidate for RankSimilarityCandidates,
// MarshalSimilarityInput, and VerifySimilarityMatch.
func NewSimilarityCandidate(id, subject, background string) SimilarityCandidate {
	return SimilarityCandidate{id: id, subject: subject, background: background}
}

// RankSimilarityCandidates filters and ranks candidates by inverse-frequency bigram overlap against
// proposed, returning at most SimilarityMax candidates in deterministic order.
func RankSimilarityCandidates(proposed string, items []SimilarityCandidate) []SimilarityCandidate {
	grams := make(map[string]struct{})
	for _, gram := range textfmt.Bigrams(proposed) {
		grams[gram] = struct{}{}
	}
	var candidates []SimilarityCandidate
	var sharedGrams [][]string
	var textSizes []int
	frequency := make(map[string]int)
	for _, item := range items {
		// Count distinct overlap so long repeated notes cannot dominate shorter task descriptions.
		seen := make(map[string]struct{})
		var shared []string
		for _, gram := range textfmt.Bigrams(item.subject + "\n" + item.background) {
			if _, counted := seen[gram]; counted {
				continue
			}
			seen[gram] = struct{}{}
			if _, present := grams[gram]; present {
				frequency[gram]++
				shared = append(shared, gram)
			}
		}
		if len(shared) >= 2 {
			candidates = append(candidates, item)
			sharedGrams = append(sharedGrams, shared)
			textSizes = append(textSizes, len(seen))
		}
	}
	// Terms found in many tasks are weak clues. The caller's model still decides whether the work actually overlaps.
	for i := range candidates {
		for _, gram := range sharedGrams[i] {
			candidates[i].rank += 1 / float64(frequency[gram]+1)
		}
		candidates[i].rank /= math.Sqrt(float64(textSizes[i]))
	}
	slices.SortFunc(candidates, func(a, b SimilarityCandidate) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(a.id, b.id))
	})
	return candidates[:min(SimilarityMax, len(candidates))]
}

// MarshalSimilarityInput builds the deterministic JSON payload describing proposed and its numbered candidates.
func MarshalSimilarityInput(proposed string, candidates []SimilarityCandidate) []byte {
	input := struct {
		Proposed   string             `json:"proposed"`
		Candidates []similarityChoice `json:"candidates"`
	}{Proposed: proposed}
	for i, candidate := range candidates {
		text := candidate.subject
		if candidate.background != "" {
			text += "\n" + candidate.background
		} else {
			text += "\n"
		}
		input.Candidates = append(input.Candidates, similarityChoice{Number: i + 1, Text: text})
	}
	raw, _ := json.Marshal(input)
	return raw
}

// VerifySimilarityMatch validates a 1-based candidate selection and requires exact grounded quotes (at least 4 runes)
// from both proposed and the candidate's subject (falling back to background only when subject is empty).
func VerifySimilarityMatch(proposed string, candidates []SimilarityCandidate, choice int, proposedEvidence, existingEvidence string) (string, bool) {
	if choice < 1 || choice > len(candidates) {
		return "", false
	}
	candidate := candidates[choice-1]
	// Notes can explain a task, but a checklist reference does not establish its scope.
	subject := candidate.subject
	if subject == "" {
		subject = candidate.background
	}
	for _, pair := range [][2]string{{proposed, proposedEvidence}, {subject, existingEvidence}} {
		quote := strings.TrimSpace(pair[1])
		if utf8.RuneCountInString(quote) < 4 || !strings.Contains(pair[0], quote) {
			return "", false
		}
	}
	return candidate.id, true
}
