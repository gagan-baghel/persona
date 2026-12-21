package memrecall

import (
	"cmp"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

// Opt-in environment switches for deterministic weighted lexical recall ranking.
const (
	EnvMemoryLab     = memorycontrols.EnvMemoryLab
	EnvRecallScoreV2 = memorycontrols.EnvWeightedLexicalRanking
)

// Weighted lexical match classes are ordered from no match to the strongest field match.
const (
	lexicalMatchNone = iota
	lexicalMatchBody
	lexicalMatchCategory
	lexicalMatchPartialSubject
	lexicalMatchExactSubject
)

// Each unique query term contributes only its highest-priority field match.
const (
	lexicalWeightBody           = 100
	lexicalWeightCategory       = 200
	lexicalWeightPartialSubject = 500
	lexicalWeightExactSubject   = 1000
)

// RecallScoreV2Enabled resolves the saved owner control, or both legacy switches when no control document is saved.
// Either legacy switch being absent or false preserves the original recall path.
func RecallScoreV2Enabled(getenv func(string) string) bool {
	legacy := memorycontrols.ParseLegacyEnv(getenv).WeightedLexicalRanking()
	return memorycontrols.WeightedLexicalRankingEnabled(legacy)
}

func recallScoreV2FromEnvironment() bool {
	return RecallScoreV2Enabled(os.Getenv)
}

// weightedLexicalScore scores each distinct query term once, using only its
// strongest matching field. The returned class enforces exact tag/facet >
// partial tag/facet > category > body before the accumulated score is compared.
func weightedLexicalScore(text, facet string, tags, categories, terms []string) (matchClass, score int) {
	textLower := strings.ToLower(text)
	facetLower := strings.ToLower(facet)
	tagsLower := make([]string, len(tags))
	for i, tag := range tags {
		tagsLower[i] = strings.ToLower(tag)
	}
	categoriesLower := make([]string, len(categories))
	for i, category := range categories {
		categoriesLower[i] = strings.ToLower(category)
	}

	seen := make(map[string]struct{}, len(terms))
	for _, rawTerm := range terms {
		term := strings.ToLower(strings.TrimSpace(rawTerm))
		if term == "" {
			continue
		}
		if _, duplicate := seen[term]; duplicate {
			continue
		}
		seen[term] = struct{}{}

		exactSubject := facetLower != "" && facetLower == term
		partialSubject := facetLower != "" && strings.Contains(facetLower, term)
		for _, tag := range tagsLower {
			if tag == term {
				exactSubject = true
			}
			if strings.Contains(tag, term) {
				partialSubject = true
			}
		}
		inCategory := false
		for _, category := range categoriesLower {
			if strings.Contains(category, term) {
				inCategory = true
				break
			}
		}
		inBody := strings.Contains(textLower, term)

		termClass, termWeight := lexicalMatchNone, 0
		switch {
		case exactSubject:
			termClass, termWeight = lexicalMatchExactSubject, lexicalWeightExactSubject
		case partialSubject:
			termClass, termWeight = lexicalMatchPartialSubject, lexicalWeightPartialSubject
		case inCategory:
			termClass, termWeight = lexicalMatchCategory, lexicalWeightCategory
		case inBody:
			termClass, termWeight = lexicalMatchBody, lexicalWeightBody
		}
		if termClass > matchClass {
			matchClass = termClass
		}
		score += termWeight
	}
	return matchClass, score
}

func compareWeightedLexical(x, y scoredCandidate) int {
	if c := cmp.Compare(y.lexicalMatch, x.lexicalMatch); c != 0 {
		return c
	}
	return cmp.Compare(y.lexicalScore, x.lexicalScore)
}
