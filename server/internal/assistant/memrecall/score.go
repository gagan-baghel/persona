package memrecall

import (
	"slices"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

// MatchTier discrete levels rank recall relevance ahead of static entry Rank.
// Untyped constants keep this library package free of named primitive types.
const (
	MatchTierNone   = 0
	MatchTierBody   = 1 // Weak body-only substring match
	MatchTierMedium = 2 // Subject/facet substring hit or multi-term full match
	MatchTierStrong = 3 // Exact subject/facet hit or active project-scope match
)

// EnvRecallSNR controls the opt-in tiered SNR recall selector (Summary Gate,
// MatchTier 3/2/1, Tier 1 marginal cutoff / per-turn stop-loss, and dual-layer
// quotas). Unset or false values preserve legacy linear-score recall.
const EnvRecallSNR = "PERSONA_MEMRECALL_SNR"

// RecallSNREnabled reports whether getenv(EnvRecallSNR) opts into the tiered SNR
// recall selector ("1", "true", "on", "yes", case-insensitive). Passing nil or an
// unset/unrecognized value returns false so legacy recall remains the default.
func RecallSNREnabled(getenv func(string) string) bool {
	return getenv != nil && memorycontrols.RecallSwitchOn(getenv(EnvRecallSNR))
}

// shortFunctionWords excludes high-frequency function words from being treated as
// standalone entities or technical identifiers in Tier 1 SNR gating.
var shortFunctionWords = map[string]bool{
	"am": true, "an": true, "as": true, "at": true, "be": true, "by": true,
	"do": true, "go": true, "he": true, "if": true, "in": true, "is": true,
	"it": true, "me": true, "my": true, "no": true, "of": true, "on": true,
	"or": true, "so": true, "to": true, "up": true, "us": true, "we": true,
	"all": true, "and": true, "any": true, "are": true, "but": true, "can": true,
	"did": true, "for": true, "get": true, "had": true, "has": true, "her": true,
	"him": true, "his": true, "how": true, "its": true, "let": true, "may": true,
	"new": true, "not": true, "now": true, "off": true, "old": true, "one": true,
	"our": true, "out": true, "own": true, "per": true, "put": true, "saw": true,
	"say": true, "see": true, "set": true, "she": true, "the": true, "too": true,
	"try": true, "two": true, "use": true, "via": true, "was": true, "way": true,
	"who": true, "why": true, "yes": true, "yet": true, "you": true,
	// High-frequency 4+ letter English function words
	"this": true, "that": true, "with": true, "from": true, "have": true, "will": true,
	"what": true, "when": true, "where": true, "which": true, "while": true, "about": true,
	"after": true, "before": true, "could": true, "would": true, "should": true, "their": true,
	"there": true, "these": true, "those": true, "other": true, "some": true, "such": true,
	"than": true, "then": true, "them": true, "they": true, "into": true, "onto": true,
	"over": true, "under": true, "only": true, "just": true, "also": true, "very": true,
	"more": true, "most": true, "much": true, "many": true, "each": true, "both": true,
	"been": true, "being": true, "were": true, "does": true, "done": true, "make": true,
	"made": true, "like": true, "here": true, "your": true,
	// Common 2-char Chinese function words (query-term stopword matching, not display copy)
	"可以": true, "这个": true, "那个": true, "什么": true, "怎么": true, "如果": true, // i18n-ignore: query-term stopword filter, not display copy
	"因为": true, "所以": true, "但是": true, "还是": true, "或者": true, "已经": true, // i18n-ignore: query-term stopword filter, not display copy
	"需要": true, "应该": true, "没有": true, "不是": true, "这样": true, "那样": true, // i18n-ignore: query-term stopword filter, not display copy
}

// UniqueQueryTerms splits tag on whitespace, lowercases each term, and removes duplicates
// while preserving first-seen order.
func UniqueQueryTerms(tag string) []string {
	var out []string
	for _, t := range strings.Fields(strings.ToLower(tag)) {
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// ScoreEntry counts query term hits across an entry's text, facet, tags, and categories
// without changing the existing recall scoring model.
func ScoreEntry(text, facet string, tags, categories, terms []string) (matched, subjectHits, exactSubjectHits int) {
	matched, subjectHits, exactSubjectHits, _ = ScoreEntryDetail(text, facet, tags, categories, terms)
	return matched, subjectHits, exactSubjectHits
}

// ScoreEntryDetail extends ScoreEntry by also reporting whether at least one matched
// query term is a >= 2-char standalone entity or technical identifier (for Tier 1
// zero-strong minimum SNR gating).
func ScoreEntryDetail(text, facet string, tags, categories, terms []string) (matched, subjectHits, exactSubjectHits int, discriminativeHit bool) {
	return scoreWithOrigin(text, facet, tags, categories, terms, "")
}

func (e RecallEntry) score(terms []string) (int, int, int, bool) {
	hits, subjects, exact, strong := scoreWithOrigin(e.MatchText(), e.facet, e.tags, e.categories, terms, e.origin)
	if e.sceneMatched && hits == 0 && len(terms) > 0 {
		// A semantic hit contributes relevance, never a fabricated subject.
		return 1, 0, 0, true
	}
	return hits, subjects, exact, strong
}

func scoreWithOrigin(text, facet string, tags, categories, terms []string, origin string) (matched, subjectHits, exactSubjectHits int, discriminativeHit bool) {
	textLower := strings.ToLower(text)
	facetLower := strings.ToLower(facet)
	tagsLower := make([]string, len(tags))
	for i, v := range tags {
		tagsLower[i] = folded(v)
	}
	catsLower := make([]string, len(categories))
	for i, v := range categories {
		catsLower[i] = strings.ToLower(v)
	}
	for _, term := range terms {
		term = folded(term)
		if strings.HasPrefix(term, "space:") {
			if matchesSpace(term, origin, tags) {
				matched++
				subjectHits++
				exactSubjectHits++
				discriminativeHit = true
			}
			continue
		}
		inTag := false
		exactTag := false
		for _, v := range tagsLower {
			if strings.Contains(v, term) {
				inTag = true
				if v == term {
					exactTag = true
				}
			}
		}
		inFacet := facetLower != "" && strings.Contains(facetLower, term)
		inText := strings.Contains(textLower, term)
		inCat := false
		for _, v := range catsLower {
			if strings.Contains(v, term) {
				inCat = true
				break
			}
		}
		if inTag || inFacet || inText || inCat {
			matched++
			if inTag || inFacet {
				subjectHits++
			}
			if exactTag || facetLower == term {
				exactSubjectHits++
			}
			if !discriminativeHit && matchedDiscriminativeTerm(term, inText, inTag || inFacet || inCat, textLower) {
				discriminativeHit = true
			}
		}
	}
	return matched, subjectHits, exactSubjectHits, discriminativeHit
}

// ComputeMatchTier maps hit counts and project-scope match onto the 3-level discrete
// relevance ladder (MatchTierStrong > MatchTierMedium > MatchTierBody > MatchTierNone).
// When termCount > 0 and matched == 0, it always returns MatchTierNone even if
// matchesProject is true.
func ComputeMatchTier(matched, subjectHits, exactSubjectHits, termCount int, matchesProject bool) int {
	if termCount > 0 && matched == 0 {
		return MatchTierNone
	}
	if exactSubjectHits > 0 || matchesProject {
		return MatchTierStrong
	}
	if subjectHits > 0 || (termCount >= 2 && matched == termCount) {
		return MatchTierMedium
	}
	if matched > 0 {
		return MatchTierBody
	}
	return MatchTierNone
}

// IsDiscriminativeTerm reports whether a lowercased query term qualifies as a >= 2-char
// standalone entity or technical identifier (filtering stopwords, function words, and
// single-letter tokens padded only with punctuation).
func IsDiscriminativeTerm(term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" || queryStopwords[term] || shortFunctionWords[term] {
		return false
	}
	if isASCIIString(term) {
		if len(term) < 2 || !HasASCIILetter(term) {
			return false
		}
		alnum, digits := 0, 0
		for i := 0; i < len(term); i++ {
			b := term[i]
			if isASCIIAlnum(b) {
				alnum++
			}
			if b >= '0' && b <= '9' {
				digits++
			}
		}
		if len(term) == 2 {
			// 2-byte ASCII terms qualify only as letter+digit technical identifiers (e.g. "v2", "s3").
			return alnum == 2 && digits > 0
		}
		return alnum >= 2
	}
	alnumRunes := 0
	hasLetter := false
	for _, r := range term {
		if unicode.IsLetter(r) {
			hasLetter = true
			alnumRunes++
		} else if unicode.IsDigit(r) {
			alnumRunes++
		}
	}
	return hasLetter && alnumRunes >= 2
}

// Category labels can identify a subject but a passing mention alone is
// insufficient for low-ranked body-only hits in any language.
var weakBodyTerms = map[string]bool{
	"profile": true, "persona": true, "portrait": true, "personal": true, "life": true, "people": true,
	"个人": true, "生活": true, "用户侧写": true, "用户画像": true, "画像": true, "人物": true, // i18n-ignore
	"個人": true, "プロフィール": true, "ユーザー像": true, "暮らし": true, // i18n-ignore
}

func matchedDiscriminativeTerm(term string, inText, inStructured bool, textLower string) bool {
	// A generic scene name in body text alone is still weak evidence on
	// the project scorer. Explicit channel selection handles those requests.
	if !IsDiscriminativeTerm(term) || (!inStructured && weakBodyTerms[term]) {
		return false
	}
	if isASCIIString(term) {
		if inText && MatchASCIIWholeWord(textLower, term) {
			return true
		}
		return inStructured
	}
	return inText || inStructured
}
