package memrecall

import (
	"cmp"
	"slices"
	"strings"
)

// Recall layers partition memory-extension entries for Summary Gate and dual-layer
// anti-starvation quotas. Untyped constants avoid named primitive types in this library.
const (
	LayerSummary = "summary"
	LayerRule    = "rule"
	LayerFact    = "fact"
)

// Recall selection budget and quota parameters.
const (
	LegacyProjectRecallBoost = 200

	SummaryMaxCount      = 1
	SummaryBudgetPercent = 25

	DualLayerMinCount         = 2
	DualLayerMinBudgetPercent = 30

	Tier1StrongEnoughCount   = 4
	Tier1StrongEnoughBytes   = 900
	Tier1AfterStrongMaxCount = 2
	Tier1AfterStrongMaxBytes = 400

	Tier1ZeroStrongMaxCount = 6
	Tier1ZeroStrongMaxBytes = 1200
	Tier1MinRank            = 450

	TurnTier1MaxBytes = 1500
)

const memoryExtensionIDPrefix = "memory-extension:"

// RecallEntry is one visible (already sensitivity/scene-filtered) memory-extension
// candidate supplied to SelectRecall or SelectRecallLegacy. All fields are unexported
// to satisfy library domain rules; callers construct it via NewRecallEntry.
type RecallEntry struct {
	id           string
	rawID        string
	origin       string
	text         string
	matchText    string
	sceneMatched bool
	facet        string
	tags         []string
	categories   []string
	extension    string
	rank         int
	order        int
}

// NewRecallEntry constructs a recall candidate. id is the per-turn dedup identity
// (including any caller prefix), while rawID is the extension entry's own ID used for
// prefix-based layer classification (portrait:, profile:, ledger:, ov:, lr-, lg-, lp-, person:).
func NewRecallEntry(id, rawID, text, facet string, tags, categories []string, extension string, rank, order int) RecallEntry {
	return RecallEntry{
		id:         id,
		rawID:      rawID,
		text:       text,
		facet:      facet,
		tags:       tags,
		categories: categories,
		extension:  extension,
		rank:       rank,
		order:      order,
	}
}

// WithMatchText sets the raw pre-rendering text used for query term scoring while
// keeping Text() for byte budgeting, deduplication normalization, and display output.
// When matchText is empty, MatchText() falls back to Text().
func (e RecallEntry) WithMatchText(matchText string) RecallEntry {
	e.matchText = matchText
	return e
}

// WithSceneMatch keeps a provider's semantic query hit through local ranking.
// It grants no access to a channel, project or space.
func (e RecallEntry) WithSceneMatch(matched bool) RecallEntry {
	e.sceneMatched = matched
	return e
}

// ID returns the per-turn dedup identity.
func (e RecallEntry) ID() string { return e.id }

// RawID returns the extension entry's own ID.
func (e RecallEntry) RawID() string { return e.rawID }

// Text returns the entry text.
func (e RecallEntry) Text() string { return e.text }

// MatchText returns the text used for query term scoring (falling back to Text when unset).
func (e RecallEntry) MatchText() string {
	if e.matchText != "" {
		return e.matchText
	}
	return e.text
}

// Facet returns the entry facet.
func (e RecallEntry) Facet() string { return e.facet }

// Tags returns the entry subject tags.
func (e RecallEntry) Tags() []string { return e.tags }

// Categories returns the entry categories.
func (e RecallEntry) Categories() []string { return e.categories }

// Extension returns the provenance extension ID.
func (e RecallEntry) Extension() string { return e.extension }

// Rank returns the static extension importance rank.
func (e RecallEntry) Rank() int { return e.rank }

// Order returns the candidate's stable batch index.
func (e RecallEntry) Order() int { return e.order }

// SelectedEntry is one candidate selected by SelectRecall or SelectRecallLegacy,
// carrying its resolved recall layer and MatchTier.
type SelectedEntry struct {
	entry     RecallEntry
	layer     string
	matchTier int
}

// Entry returns the underlying RecallEntry.
func (s SelectedEntry) Entry() RecallEntry { return s.entry }

// ID returns the selected entry's dedup ID.
func (s SelectedEntry) ID() string { return s.entry.id }

// Text returns the selected entry's text.
func (s SelectedEntry) Text() string { return s.entry.text }

// Extension returns the selected entry's provenance extension ID.
func (s SelectedEntry) Extension() string { return s.entry.extension }

// Layer returns the selected entry's recall layer (LayerSummary, LayerRule, or LayerFact).
func (s SelectedEntry) Layer() string { return s.layer }

// MatchTier returns the selected entry's discrete MatchTier (1, 2, or 3).
func (s SelectedEntry) MatchTier() int { return s.matchTier }

// ClassifyLayer maps an entry's raw ID and facet into LayerSummary, LayerRule, or
// LayerFact. A leading "memory-extension:" prefix is stripped defensively.
func ClassifyLayer(rawID, facet string) string {
	id := strings.ToLower(strings.TrimSpace(rawID))
	id = strings.TrimPrefix(id, memoryExtensionIDPrefix)
	if strings.HasPrefix(id, "portrait:") || strings.HasPrefix(id, "profile:") {
		return LayerSummary
	}
	if strings.HasPrefix(id, "ledger:") || strings.HasPrefix(id, "ov:") ||
		strings.HasPrefix(id, "lr-") || strings.HasPrefix(id, "lg-") || strings.HasPrefix(id, "lp-") {
		return LayerRule
	}
	if strings.HasPrefix(id, "person:") {
		return LayerFact
	}
	switch strings.ToLower(strings.TrimSpace(facet)) {
	case "interaction", "workflow", "judgement", "tools":
		return LayerRule
	case "world", "people":
		return LayerFact
	default:
		return LayerFact
	}
}

func isToolsFacet(facet string) bool {
	return strings.ToLower(strings.TrimSpace(facet)) == "tools"
}

func defaultNormText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

type scoredCandidate struct {
	entry             RecallEntry
	norm              string
	layer             string
	isTools           bool
	fullMatch         bool
	matchedTerms      int
	matchTier         int
	sameProject       bool
	discriminativeHit bool
	lexicalMatch      int
	lexicalScore      int
	legacyScore       int
	index             int
}

func compareSNR(x, y scoredCandidate) int {
	if c := compareWeightedLexical(x, y); c != 0 {
		return c
	}
	if x.fullMatch != y.fullMatch {
		if x.fullMatch {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(y.matchedTerms, x.matchedTerms); c != 0 {
		return c
	}
	if c := cmp.Compare(y.matchTier, x.matchTier); c != 0 {
		return c
	}
	if x.sameProject != y.sameProject {
		if x.sameProject {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(y.entry.rank, x.entry.rank); c != 0 {
		return c
	}
	return cmp.Compare(y.entry.order, x.entry.order)
}

func compareLegacy(x, y scoredCandidate) int {
	if c := compareWeightedLexical(x, y); c != 0 {
		return c
	}
	if x.fullMatch != y.fullMatch {
		if x.fullMatch {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(y.matchedTerms, x.matchedTerms); c != 0 {
		return c
	}
	if c := cmp.Compare(y.legacyScore, x.legacyScore); c != 0 {
		return c
	}
	if c := cmp.Compare(y.entry.rank, x.entry.rank); c != 0 {
		return c
	}
	return cmp.Compare(y.entry.order, x.entry.order)
}

// SelectRecallWithMode dispatches to SelectRecall when snrEnabled is true, or
// SelectRecallLegacy when snrEnabled is false. When both score v2 switches are
// enabled, either mode applies deterministic weighted lexical ordering first.
func SelectRecallWithMode(
	snrEnabled bool,
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
) []SelectedEntry {
	if recallScoreV2FromEnvironment() {
		if snrEnabled {
			return selectRecall(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText, true)
		}
		return selectRecallLegacy(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText, true)
	}
	if snrEnabled {
		return SelectRecall(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText)
	}
	return SelectRecallLegacy(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText)
}

// SelectRecallOrRecent runs SelectRecallWithMode when query or active project is present,
// or falls back to taking the most important undelivered suffix within maxBytes (matching
// the unfiltered recall fallback) while committing chosen entries to ledger.
func SelectRecallOrRecent(
	snrEnabled bool,
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
) []SelectedEntry {
	if len(entries) == 0 || maxBytes <= 0 {
		return nil
	}
	if normText == nil {
		normText = defaultNormText
	}
	if len(UniqueQueryTerms(query)) > 0 || NormalizeProject(projectSlug) != "" || strings.TrimSpace(projectName) != "" {
		return SelectRecallWithMode(snrEnabled, entries, query, projectSlug, projectName, ledger, session, maxBytes, normText)
	}
	var out []SelectedEntry
	ledger.selectAndCommitWithSubjects(session, func(delivered func(string, string, []string) bool, commit func(string, string)) {
		elig := make([]RecallEntry, 0, len(entries))
		norms := make([]string, 0, len(entries))
		for _, e := range entries {
			n := normText(e.text)
			if !delivered(e.id, n, recallEntrySubjects(e)) {
				elig = append(elig, e)
				norms = append(norms, n)
			}
		}
		start, left := len(elig), maxBytes
		for i := len(elig) - 1; i >= 0; i-- {
			if left -= len(elig[i].text); left < 0 {
				break
			}
			start = i
		}
		for i := start; i < len(elig); i++ {
			commit(elig[i].id, norms[i])
			out = append(out, SelectedEntry{entry: elig[i]})
		}
	})
	return out
}

// SelectRecallLegacy executes the legacy linear-score recall ranking and greedy byte
// packing while honoring project-scope exclusion and per-turn deduplication.
func SelectRecallLegacy(
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
) []SelectedEntry {
	return selectRecallLegacy(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText, false)
}

func selectRecallLegacy(
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
	scoreV2 bool,
) []SelectedEntry {
	if len(entries) == 0 || maxBytes <= 0 {
		return nil
	}
	if normText == nil {
		normText = defaultNormText
	}
	terms := UniqueQueryTerms(query)
	normSlug := NormalizeProject(projectSlug)
	hasActiveProject := normSlug != "" || strings.TrimSpace(projectName) != ""
	if len(terms) == 0 && !hasActiveProject {
		return nil
	}
	var candidates []scoredCandidate
	for _, e := range entries {
		matchesProject := false
		if hasActiveProject {
			hasProjectScope, matchedProj := EntryProjectMatch(e.tags, normSlug, projectName)
			if hasProjectScope && !matchedProj {
				continue
			}
			matchesProject = matchedProj
		}
		projectBoost := 0
		if matchesProject {
			projectBoost = LegacyProjectRecallBoost
		}
		rawID := e.rawID
		if rawID == "" {
			rawID = e.id
		}
		layer := ClassifyLayer(rawID, e.facet)
		if len(terms) == 0 {
			tier := MatchTierBody
			if matchesProject {
				tier = MatchTierStrong
			}
			candidates = append(candidates, scoredCandidate{
				entry:       e,
				norm:        normText(e.text),
				layer:       layer,
				fullMatch:   true,
				matchTier:   tier,
				sameProject: matchesProject,
				legacyScore: e.rank + projectBoost,
			})
			continue
		}
		matched, subjectHits, exactSubjectHits, _ := e.score(terms)
		if matched == 0 {
			continue
		}
		lexicalMatch, lexicalScore := lexicalMatchNone, 0
		if scoreV2 {
			lexicalMatch, lexicalScore = weightedLexicalScore(e.MatchText(), e.facet, e.tags, e.categories, terms)
		}
		candidates = append(candidates, scoredCandidate{
			entry:        e,
			norm:         normText(e.text),
			layer:        layer,
			fullMatch:    matched == len(terms),
			matchedTerms: matched,
			matchTier:    ComputeMatchTier(matched, subjectHits, exactSubjectHits, len(terms), matchesProject),
			sameProject:  matchesProject,
			lexicalMatch: lexicalMatch,
			lexicalScore: lexicalScore,
			legacyScore:  exactSubjectHits*40 + subjectHits*15 + matched*10 + e.rank + projectBoost,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	slices.SortStableFunc(candidates, compareLegacy)
	var out []SelectedEntry
	left := maxBytes
	ledger.selectAndCommitWithSubjects(session, func(delivered func(string, string, []string) bool, commit func(string, string)) {
		for _, c := range candidates {
			if delivered(c.entry.id, c.norm, recallEntrySubjects(c.entry)) || len(c.entry.text) > left {
				continue
			}
			left -= len(c.entry.text)
			commit(c.entry.id, c.norm)
			out = append(out, SelectedEntry{entry: c.entry, layer: c.layer, matchTier: c.matchTier})
			if left == 0 {
				break
			}
		}
	})
	return out
}

// SelectRecall selects memory-extension entries using the tiered SNR algorithm:
//   - Summary Gate: portrait:/profile: entries enter only on explicit subjectHits > 0,
//     capped at 1 block and 25% of maxBytes (or full maxBytes when no other layer matches).
//   - Discrete MatchTier (3 > 2 > 1) ahead of static Rank with lexicographic tie-breaks:
//     (fullMatch DESC, matchedTerms DESC, MatchTier DESC, sameProject DESC, Rank DESC, Order DESC).
//   - Dual-layer anti-starvation quotas between LayerRule and LayerFact when both have
//     MatchTier >= 2 candidates (each guaranteed >= 2 entries or >= 30% budget, remaining
//     competed freely by sort key, unused quota 100% backfilled), plus a 50% soft cap on
//     tools within LayerRule when non-tools behavioral facets also match at MatchTier >= 2
//     (100% backfilled when behavioral candidates run out).
//   - Tier 1 marginal-gain cutoff and per-turn 1,500 B stop-loss via TurnRecallLedger
//     (Tier 2/3 are never limited by the turn Tier 1 cap).
func SelectRecall(
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
) []SelectedEntry {
	return selectRecall(entries, query, projectSlug, projectName, ledger, session, maxBytes, normText, false)
}

func selectRecall(
	entries []RecallEntry,
	query string,
	projectSlug, projectName string,
	ledger *TurnRecallLedger,
	session string,
	maxBytes int,
	normText func(string) string,
	scoreV2 bool,
) []SelectedEntry {
	if len(entries) == 0 || maxBytes <= 0 {
		return nil
	}
	if normText == nil {
		normText = defaultNormText
	}
	terms := UniqueQueryTerms(query)
	normSlug := NormalizeProject(projectSlug)
	hasActiveProject := normSlug != "" || strings.TrimSpace(projectName) != ""
	if len(terms) == 0 && !hasActiveProject {
		return nil
	}

	var candidates []scoredCandidate
	for _, e := range entries {
		if len(e.text) > maxBytes {
			continue
		}
		matchesProject := false
		if hasActiveProject {
			hasProjectScope, matchedProj := EntryProjectMatch(e.tags, normSlug, projectName)
			if hasProjectScope && !matchedProj {
				continue
			}
			matchesProject = matchedProj
		}
		rawID := e.rawID
		if rawID == "" {
			rawID = e.id
		}
		layer := ClassifyLayer(rawID, e.facet)
		if len(terms) == 0 {
			// Summary blocks require explicit subject hits, never project-only fallback.
			if layer == LayerSummary {
				continue
			}
			tier := MatchTierBody
			if matchesProject {
				tier = MatchTierStrong
			}
			candidates = append(candidates, scoredCandidate{
				entry:       e,
				norm:        normText(e.text),
				layer:       layer,
				isTools:     layer == LayerRule && isToolsFacet(e.facet),
				fullMatch:   true,
				matchTier:   tier,
				sameProject: matchesProject,
			})
			continue
		}
		matched, subjectHits, exactSubjectHits, discriminativeHit := e.score(terms)
		if matched == 0 {
			continue
		}
		lexicalMatch, lexicalScore := lexicalMatchNone, 0
		if scoreV2 {
			lexicalMatch, lexicalScore = weightedLexicalScore(e.MatchText(), e.facet, e.tags, e.categories, terms)
		}
		// Summary Gate: derived summary blocks enter only when explicitly matched by subject.
		if layer == LayerSummary && subjectHits == 0 {
			continue
		}
		tier := ComputeMatchTier(matched, subjectHits, exactSubjectHits, len(terms), matchesProject)
		candidates = append(candidates, scoredCandidate{
			entry:             e,
			norm:              normText(e.text),
			layer:             layer,
			isTools:           layer == LayerRule && isToolsFacet(e.facet),
			fullMatch:         matched == len(terms),
			matchedTerms:      matched,
			matchTier:         tier,
			sameProject:       matchesProject,
			discriminativeHit: discriminativeHit,
			lexicalMatch:      lexicalMatch,
			lexicalScore:      lexicalScore,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	slices.SortStableFunc(candidates, compareSNR)
	for i := range candidates {
		candidates[i].index = i
	}

	var out []SelectedEntry
	ledger.selectAndCommitWithTier1Subjects(session, func(
		delivered func(string, string, []string) bool,
		commit func(string, string),
		tier1Used int,
		addTier1Bytes func(int),
	) {
		chosen, tier1Added := selectWithinBudget(candidates, delivered, tier1Used, maxBytes)
		if len(chosen) == 0 {
			return
		}
		slices.SortStableFunc(chosen, compareSNR)
		out = make([]SelectedEntry, 0, len(chosen))
		for _, c := range chosen {
			commit(c.entry.id, c.norm)
			out = append(out, SelectedEntry{entry: c.entry, layer: c.layer, matchTier: c.matchTier})
		}
		if tier1Added > 0 {
			addTier1Bytes(tier1Added)
		}
	})
	return out
}

func recallEntrySubjects(e RecallEntry) []string {
	rawID := strings.TrimSpace(e.rawID)
	id := strings.TrimSpace(e.id)
	if rawID == "" || rawID == id || rawID == strings.TrimPrefix(id, memoryExtensionIDPrefix) {
		return e.tags
	}
	subjects := make([]string, 0, len(e.tags)+1)
	subjects = append(subjects, rawID)
	subjects = append(subjects, e.tags...)
	return subjects
}

func selectWithinBudget(
	sorted []scoredCandidate,
	delivered func(id, norm string, subjects []string) bool,
	tier1Used int,
	maxBytes int,
) (selected []scoredCandidate, tier1Added int) {
	var (
		summaryStrong      []scoredCandidate
		ruleStrong         []scoredCandidate
		ruleBehaviorStrong []scoredCandidate
		factStrong         []scoredCandidate
		tier1All           []scoredCandidate
	)
	hasToolsStrong := false
	hasBehaviorStrong := false
	for _, c := range sorted {
		if delivered(c.entry.id, c.norm, recallEntrySubjects(c.entry)) || len(c.entry.text) > maxBytes {
			continue
		}
		if c.layer == LayerSummary {
			summaryStrong = append(summaryStrong, c)
			continue
		}
		if c.matchTier >= MatchTierMedium {
			if c.layer == LayerRule {
				ruleStrong = append(ruleStrong, c)
				if c.isTools {
					hasToolsStrong = true
				} else {
					hasBehaviorStrong = true
					ruleBehaviorStrong = append(ruleBehaviorStrong, c)
				}
			} else {
				factStrong = append(factStrong, c)
			}
			continue
		}
		tier1All = append(tier1All, c)
	}

	turnTier1Left := max(0, TurnTier1MaxBytes-tier1Used)
	hasOtherStrong := len(ruleStrong) > 0 || len(factStrong) > 0
	hasOtherTier1 := false
	if !hasOtherStrong && turnTier1Left > 0 {
		tier1Cap := min(maxBytes, Tier1ZeroStrongMaxBytes, turnTier1Left)
		for _, c := range tier1All {
			if (c.entry.rank >= Tier1MinRank || c.discriminativeHit) && len(c.entry.text) <= tier1Cap {
				hasOtherTier1 = true
				break
			}
		}
	}

	// Summary Gate lone-match exception: when no other layer has eligible hits, admit at most
	// one summary block up to the full recall budget.
	if !hasOtherStrong && !hasOtherTier1 {
		for _, c := range summaryStrong {
			if len(c.entry.text) <= maxBytes {
				return []scoredCandidate{c}, 0
			}
		}
		return nil, 0
	}

	remaining := maxBytes
	pickedIdx := make(map[int]bool, len(sorted))
	pickedIDs := make(map[string]bool, len(sorted))
	pickedNorms := make(map[string]bool, len(sorted))
	skippedBehavior := make(map[int]bool, len(ruleBehaviorStrong))
	summaryMaxBytes := maxBytes * SummaryBudgetPercent / 100
	summaryCount := 0
	toolsBytes := 0
	behaviorBytes := 0

	isPicked := func(c scoredCandidate) bool {
		if pickedIdx[c.index] {
			return true
		}
		if id := strings.TrimSpace(c.entry.id); id != "" && pickedIDs[id] {
			return true
		}
		if norm := strings.TrimSpace(c.norm); norm != "" && pickedNorms[norm] {
			return true
		}
		return false
	}

	hasRemainingBehavior := func() bool {
		for _, rb := range ruleBehaviorStrong {
			if !isPicked(rb) && !skippedBehavior[rb.index] && len(rb.entry.text) <= remaining {
				return true
			}
		}
		return false
	}

	minFittingBytes := func(pool []scoredCandidate) int {
		best := 0
		for _, c := range pool {
			if isPicked(c) || len(c.entry.text) > remaining {
				continue
			}
			if best == 0 || len(c.entry.text) < best {
				best = len(c.entry.text)
			}
		}
		return best
	}

	admit := func(c scoredCandidate) {
		pickedIdx[c.index] = true
		if id := strings.TrimSpace(c.entry.id); id != "" {
			pickedIDs[id] = true
		}
		if norm := strings.TrimSpace(c.norm); norm != "" {
			pickedNorms[norm] = true
		}
		selected = append(selected, c)
		remaining -= len(c.entry.text)
		switch c.layer {
		case LayerSummary:
			summaryCount++
		case LayerRule:
			if c.isTools {
				toolsBytes += len(c.entry.text)
			} else {
				behaviorBytes += len(c.entry.text)
			}
		}
	}

	dualLayerActive := len(ruleStrong) > 0 && len(factStrong) > 0
	toolsCapActive := hasToolsStrong && hasBehaviorStrong

	// Phase 1: Dual-layer anti-starvation reserve (>= 2 entries or >= 30% budget each).
	if dualLayerActive {
		minLayerBytes := maxBytes * DualLayerMinBudgetPercent / 100
		ruleCount, ruleBytes := 0, 0
		factCount, factBytes := 0, 0

		pickRuleReserve := func() bool {
			// When the opposing layer still has 0 entries, prefer a candidate that leaves
			// room for at least the opposing layer's smallest eligible strong entry.
			limits := []int{remaining}
			if factCount == 0 {
				if otherMin := minFittingBytes(factStrong); otherMin > 0 && otherMin < remaining {
					limits = []int{remaining - otherMin, remaining}
				}
			}
			for _, limit := range limits {
				if toolsCapActive && hasRemainingBehavior() {
					for _, c := range ruleStrong {
						if isPicked(c) || len(c.entry.text) > limit {
							continue
						}
						if c.isTools && toolsBytes+len(c.entry.text) > behaviorBytes {
							continue
						}
						admit(c)
						ruleCount++
						ruleBytes += len(c.entry.text)
						return true
					}
				}
				for _, c := range ruleStrong {
					if isPicked(c) || len(c.entry.text) > limit {
						continue
					}
					admit(c)
					ruleCount++
					ruleBytes += len(c.entry.text)
					return true
				}
			}
			return false
		}

		pickFactReserve := func() bool {
			limits := []int{remaining}
			if ruleCount == 0 {
				if otherMin := minFittingBytes(ruleStrong); otherMin > 0 && otherMin < remaining {
					limits = []int{remaining - otherMin, remaining}
				}
			}
			for _, limit := range limits {
				for _, c := range factStrong {
					if isPicked(c) || len(c.entry.text) > limit {
						continue
					}
					admit(c)
					factCount++
					factBytes += len(c.entry.text)
					return true
				}
			}
			return false
		}

		ruleFirst := compareSNR(ruleStrong[0], factStrong[0]) <= 0
		for {
			needRule := ruleCount < DualLayerMinCount && ruleBytes < minLayerBytes
			needFact := factCount < DualLayerMinCount && factBytes < minLayerBytes
			if !needRule && !needFact {
				break
			}
			progressed := false
			if ruleFirst {
				if needRule && pickRuleReserve() {
					progressed = true
				}
				if needFact && pickFactReserve() {
					progressed = true
				}
			} else {
				if needFact && pickFactReserve() {
					progressed = true
				}
				if needRule && pickRuleReserve() {
					progressed = true
				}
			}
			if !progressed {
				break
			}
		}
	}

	// Phase 2: Free competition across remaining strong candidates (MatchTier >= 2)
	// in unified sort order, enforcing Summary Gate (<= 1 block, <= 25%) and the
	// LayerRule tools 50% soft cap (toolsBytes <= behaviorBytes while behavioral hits remain).
	var deferredTools []scoredCandidate
	drainDeferredTools := func() {
		for len(deferredTools) > 0 {
			progressed := false
			kept := deferredTools[:0]
			for _, dt := range deferredTools {
				if isPicked(dt) {
					continue
				}
				if len(dt.entry.text) <= remaining && (!hasRemainingBehavior() || toolsBytes+len(dt.entry.text) <= behaviorBytes) {
					admit(dt)
					progressed = true
					continue
				}
				kept = append(kept, dt)
			}
			deferredTools = kept
			if !progressed {
				break
			}
		}
	}

	for _, c := range sorted {
		if isPicked(c) || delivered(c.entry.id, c.norm, recallEntrySubjects(c.entry)) || len(c.entry.text) > maxBytes {
			continue
		}
		if c.layer != LayerSummary && c.matchTier < MatchTierMedium {
			continue
		}
		if c.layer == LayerSummary {
			if summaryCount >= SummaryMaxCount || len(c.entry.text) > summaryMaxBytes || len(c.entry.text) > remaining {
				continue
			}
			admit(c)
			drainDeferredTools()
			continue
		}
		if c.layer == LayerRule && c.isTools && toolsCapActive && hasRemainingBehavior() {
			if toolsBytes+len(c.entry.text) > behaviorBytes {
				deferredTools = append(deferredTools, c)
				continue
			}
		}
		if len(c.entry.text) > remaining {
			if c.layer == LayerRule && !c.isTools {
				skippedBehavior[c.index] = true
				if !hasRemainingBehavior() {
					drainDeferredTools()
				}
			}
			continue
		}
		admit(c)
		drainDeferredTools()
	}

	// Phase 3: 100% backfill of deferred tools candidates into unused strong budget.
	for _, dt := range deferredTools {
		if isPicked(dt) || len(dt.entry.text) > remaining {
			continue
		}
		admit(dt)
	}

	// Phase 4: Tier 1 marginal-gain cutoff and per-turn 1,500 B stop-loss.
	// Sparse strong regimes (0..3 short entries under 900 B) share the default SNR gate
	// and <= 6 / <= 1,200 B cap so Tier 1 allowance narrows monotonically as strong hits grow.
	strongCount := len(selected)
	strongBytes := maxBytes - remaining
	if remaining > 0 && turnTier1Left > 0 && len(tier1All) > 0 {
		needSNR := true
		callMaxCount := Tier1ZeroStrongMaxCount
		callMaxBytes := min(remaining, Tier1ZeroStrongMaxBytes, turnTier1Left)
		if strongCount >= Tier1StrongEnoughCount || strongBytes >= Tier1StrongEnoughBytes {
			needSNR = false
			callMaxCount = Tier1AfterStrongMaxCount
			callMaxBytes = min(remaining, Tier1AfterStrongMaxBytes, turnTier1Left)
		}
		tier1Count := 0
		for _, c := range tier1All {
			if tier1Count >= callMaxCount || tier1Added >= callMaxBytes {
				break
			}
			if isPicked(c) {
				continue
			}
			if needSNR && c.entry.rank < Tier1MinRank && !c.discriminativeHit {
				continue
			}
			if len(c.entry.text) > callMaxBytes-tier1Added {
				continue
			}
			admit(c)
			tier1Count++
			tier1Added += len(c.entry.text)
		}
	}

	return selected, tier1Added
}

// OrderForAssembly orders entries with standing items first and higher rank first
// (preserving input order among ties), then reverses the slice so the assembler can
// iterate oldest-first while spending newest/most-important entries first.
func OrderForAssembly[T any](items []T, standing func(T) bool, rank func(T) int) {
	slices.SortStableFunc(items, func(x, y T) int {
		xs, ys := standing(x), standing(y)
		if xs != ys {
			if xs {
				return -1
			}
			return 1
		}
		return cmp.Compare(rank(y), rank(x))
	})
	slices.Reverse(items)
}
