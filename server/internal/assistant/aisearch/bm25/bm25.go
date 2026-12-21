//persona:layer library
package bm25

import (
	"math"
	"sort"
	"strings"
	"time"
)

const (
	fieldTitle = iota
	fieldSpace
	fieldSnippet
	fieldWorkspace
	fieldMeta
	numFields
)

var (
	fieldWeight = [numFields]float64{
		fieldTitle:     4.0,
		fieldSpace:     2.5,
		fieldSnippet:   2.2,
		fieldWorkspace: 1.6,
		fieldMeta:      0.8,
	}
	fieldB = [numFields]float64{
		fieldTitle:     0.40,
		fieldSpace:     0.40,
		fieldSnippet:   0.75,
		fieldWorkspace: 0.45,
		fieldMeta:      0.35,
	}
	fieldLabel = [numFields]string{
		fieldTitle:     "title",
		fieldSpace:     "space",
		fieldSnippet:   "content",
		fieldWorkspace: "workspace",
		fieldMeta:      "",
	}
)

const (
	bm25K1               = 1.2
	prefixWeight         = 0.45
	synonymScale         = 0.35
	maxSynonymHitsPerDoc = 3
	maxQueryTokens       = 48
	maxExpandedTokens    = 32
	scoreBucketScale     = 1e6
	recencyWeight        = 0.60
	recencyHalfLifeHours = 48.0
)

// Document represents one searchable session candidate across five weighted fields.
type Document struct {
	id        string
	title     string
	space     string
	snippet   string
	workspace string
	meta      string
	updatedMS int64
	state     string
}

// NewDocument constructs an immutable searchable session Document.
func NewDocument(id, title, space, snippet, workspace, meta string, updatedMS int64, state string) Document {
	return Document{
		id:        id,
		title:     title,
		space:     space,
		snippet:   snippet,
		workspace: workspace,
		meta:      meta,
		updatedMS: updatedMS,
		state:     state,
	}
}

// ID returns the document's stable candidate identifier.
func (d Document) ID() string { return d.id }

// Result holds the BM25F ranking outcome for a single candidate document.
type Result struct {
	index       int
	score       float64
	updatedMS   int64
	matchFields []string
}

// Index returns the document's position in the input docs slice.
func (r Result) Index() int { return r.index }

// Score returns the computed BM25F + boost relevance score.
func (r Result) Score() float64 { return r.score }

// UpdatedMS returns the candidate's timestamp in Unix milliseconds.
func (r Result) UpdatedMS() int64 { return r.updatedMS }

// MatchFields returns the matched field labels ("title", "space", "content", "workspace").
func (r Result) MatchFields() []string { return r.matchFields }

type docMeta struct {
	folded [numFields]string
	dl     [numFields]int
}

type prefixTarget struct {
	term string
	idx  int
}

type synContrib struct {
	score    float64
	fieldHit [numFields]bool
}

// Rank scores and stably sorts docs for query using Okapi BM25F across all five
// fields, with Robertson-Sparck Jones IDF, per-field length normalization,
// word-boundary phrase boosts, CJK run bonuses, discounted synonym expansion,
// and mild recency/state tie-breaking.
func Rank(query string, docs []Document, now time.Time, synonymGroups [][]string) []Result {
	if len(docs) == 0 {
		return nil
	}
	q := ExtractQuery(query, synonymGroups)
	if q.folded == "" {
		out := make([]Result, len(docs))
		for i, d := range docs {
			out[i] = Result{index: i, updatedMS: d.updatedMS}
		}
		sortResults(out, docs)
		return out
	}

	tokens := q.tokens
	if len(tokens) > maxQueryTokens {
		tokens = tokens[:maxQueryTokens]
	}
	expanded := q.expanded
	if len(expanded) > maxExpandedTokens {
		expanded = expanded[:maxExpandedTokens]
	}

	numPrimary := len(tokens)
	numExpanded := len(expanded)

	primaryIdx := make(map[string]int, numPrimary)
	isSingleCJK := make([]bool, numPrimary)
	var singleCJKIndices []int
	for idx, tok := range tokens {
		primaryIdx[tok] = idx
		if isCJKToken(tok) && len([]rune(tok)) == 1 {
			isSingleCJK[idx] = true
			singleCJKIndices = append(singleCJKIndices, idx)
		}
	}
	var prefixTargets []prefixTarget
	for _, pt := range q.prefixEligible {
		if idx, ok := primaryIdx[pt]; ok {
			prefixTargets = append(prefixTargets, prefixTarget{term: pt, idx: idx})
		}
	}
	// Sort prefix targets longest-first so each document token matches at most its
	// single most-specific prefix target (preventing overlapping prefix inflation).
	sort.SliceStable(prefixTargets, func(i, j int) bool {
		if len(prefixTargets[i].term) != len(prefixTargets[j].term) {
			return len(prefixTargets[i].term) > len(prefixTargets[j].term)
		}
		return prefixTargets[i].idx < prefixTargets[j].idx
	})

	expandedIdx := make(map[string]int, numExpanded)
	isSingleCJKExp := make([]bool, numExpanded)
	var singleCJKExpIndices []int
	for idx, tok := range expanded {
		expandedIdx[tok] = idx
		if isCJKToken(tok) && len([]rune(tok)) == 1 {
			isSingleCJKExp[idx] = true
			singleCJKExpIndices = append(singleCJKExpIndices, idx)
		}
	}

	// Flat contiguous TF matrices indexed by ((doc * numFields + field) * stride + termIdx)
	// eliminate per-document map allocations during bulk session ranking.
	nDocs := len(docs)
	primaryTF := make([]float64, nDocs*numFields*numPrimary)
	expandedTF := make([]float64, nDocs*numFields*numExpanded)
	meta := make([]docMeta, nDocs)

	dfPrimary := make([]int, numPrimary)
	dfExpanded := make([]int, numExpanded)
	seenPrimaryEpoch := make([]int, numPrimary)
	seenExpandedEpoch := make([]int, numExpanded)

	var totalDL [numFields]int
	var nonEmpty [numFields]int

	for i, d := range docs {
		epoch := i + 1
		rawFields := [numFields]string{
			fieldTitle:     d.title,
			fieldSpace:     d.space,
			fieldSnippet:   d.snippet,
			fieldWorkspace: d.workspace,
			fieldMeta:      d.meta,
		}
		docPrimBase := i * numFields * numPrimary
		docExpBase := i * numFields * numExpanded

		for f := 0; f < numFields; f++ {
			raw := rawFields[f]
			if raw == "" {
				continue
			}
			primBase := docPrimBase + f*numPrimary
			expBase := docExpBase + f*numExpanded

			folded, dl := scanField(raw, q.hasSingleWordToken, func(tok string, isCompound bool) {
				if idx, ok := primaryIdx[tok]; ok {
					if !isSingleCJK[idx] {
						primaryTF[primBase+idx] += 1.0
						if seenPrimaryEpoch[idx] != epoch {
							seenPrimaryEpoch[idx] = epoch
							dfPrimary[idx]++
						}
					}
					return
				}
				// Never run prefix matching on synthetic camelCase compounds to avoid double-counting
				// (e.g. "SearchIndex" already emitted sub-token "search").
				if !isCompound && len(prefixTargets) > 0 && !isCJKToken(tok) {
					for _, pt := range prefixTargets {
						if len(tok) > len(pt.term) && strings.HasPrefix(tok, pt.term) {
							primaryTF[primBase+pt.idx] += prefixWeight
							if seenPrimaryEpoch[pt.idx] != epoch {
								seenPrimaryEpoch[pt.idx] = epoch
								dfPrimary[pt.idx]++
							}
							break
						}
					}
				}
				if numExpanded > 0 {
					if idx, ok := expandedIdx[tok]; ok && !isSingleCJKExp[idx] {
						expandedTF[expBase+idx] += 1.0
						if seenExpandedEpoch[idx] != epoch {
							seenExpandedEpoch[idx] = epoch
							dfExpanded[idx]++
						}
					}
				}
			})
			if folded == "" {
				continue
			}
			meta[i].folded[f] = folded
			meta[i].dl[f] = dl
			totalDL[f] += dl
			nonEmpty[f]++

			// Single-character CJK terms match anywhere inside multi-character CJK runs.
			for _, idx := range singleCJKIndices {
				if c := strings.Count(folded, tokens[idx]); c > 0 {
					primaryTF[primBase+idx] = float64(c)
					if seenPrimaryEpoch[idx] != epoch {
						seenPrimaryEpoch[idx] = epoch
						dfPrimary[idx]++
					}
				}
			}
			for _, idx := range singleCJKExpIndices {
				if c := strings.Count(folded, expanded[idx]); c > 0 {
					expandedTF[expBase+idx] = float64(c)
					if seenExpandedEpoch[idx] != epoch {
						seenExpandedEpoch[idx] = epoch
						dfExpanded[idx]++
					}
				}
			}
		}
	}

	var avgDL [numFields]float64
	for f := 0; f < numFields; f++ {
		if nonEmpty[f] > 0 {
			avgDL[f] = math.Max(1.0, float64(totalDL[f])/float64(nonEmpty[f]))
		} else {
			avgDL[f] = 1.0
		}
	}

	nDocsF := float64(nDocs)
	calcIDF := func(df int) float64 {
		return math.Log(1.0 + (nDocsF-float64(df)+0.5)/(float64(df)+0.5))
	}

	idfPrimary := make([]float64, numPrimary)
	totalIDF := 0.0
	for idx := 0; idx < numPrimary; idx++ {
		v := calcIDF(dfPrimary[idx])
		idfPrimary[idx] = v
		totalIDF += v
	}
	meanIDF := 1.0
	if numPrimary > 0 {
		meanIDF = totalIDF / float64(numPrimary)
	}
	idfExpanded := make([]float64, numExpanded)
	for idx := 0; idx < numExpanded; idx++ {
		idfExpanded[idx] = calcIDF(dfExpanded[idx])
	}

	// Pass 2: compute Okapi BM25F score per document.
	nowMS := now.UnixMilli()
	out := make([]Result, nDocs)
	// Allow 1-rune literal matching when query has no alphanumeric/CJK tokens (e.g. standalone emoji/symbol).
	checkExactPhrase := len([]rune(q.folded)) >= 2 || numPrimary == 0

	for i, d := range docs {
		m := &meta[i]
		var fieldHit [numFields]bool
		var fieldNorm [numFields]float64
		for f := 0; f < numFields; f++ {
			if m.dl[f] > 0 {
				denom := 1.0 - fieldB[f] + fieldB[f]*(float64(m.dl[f])/avgDL[f])
				if denom <= 0 {
					denom = 1.0
				}
				fieldNorm[f] = fieldWeight[f] / denom
			}
		}

		lexical := 0.0
		docPrimBase := i * numFields * numPrimary
		docExpBase := i * numFields * numExpanded

		// 1. Primary tokens: Okapi BM25F with length-normalized weighted pseudo-TF.
		matchedPrimary := 0
		matchedIDF := 0.0
		for idx := 0; idx < numPrimary; idx++ {
			pseudoTF := 0.0
			for f := 0; f < numFields; f++ {
				tf := primaryTF[docPrimBase+f*numPrimary+idx]
				if tf <= 0 {
					continue
				}
				pseudoTF += tf * fieldNorm[f]
				fieldHit[f] = true
			}
			if pseudoTF > 0 {
				idf := idfPrimary[idx]
				lexical += idf * ((bm25K1 + 1.0) * pseudoTF) / (bm25K1 + pseudoTF)
				matchedPrimary++
				matchedIDF += idf
			}
		}

		// 2. Exact phrase and contiguous CJK run boosts (respecting Unicode word boundaries).
		if checkExactPhrase || len(q.cjkRuns) > 0 {
			for f := 0; f < numFields; f++ {
				fld := m.folded[f]
				if fld == "" {
					continue
				}
				if checkExactPhrase && hasBoundaryMatch(fld, q.folded, q.needLeftBoundary, q.needRightBoundary) {
					lexical += fieldWeight[f] * 1.8
					if f == fieldTitle && strings.HasPrefix(fld, q.folded) {
						lexical += fieldWeight[f] * 0.9
					}
					fieldHit[f] = true
				}
				for _, run := range q.cjkRuns {
					if strings.Contains(fld, run) {
						lexical += fieldWeight[f] * 1.1
						fieldHit[f] = true
					}
				}
			}
		}

		// 3. Multi-term IDF-weighted coverage bonus.
		if numPrimary > 1 && matchedPrimary > 0 && totalIDF > 0 {
			coverage := matchedIDF / totalIDF
			lexical += coverage * 1.5 * meanIDF
			if matchedPrimary == numPrimary {
				lexical += 2.2 * meanIDF
			}
		}

		// 4. Discounted synonym expansion: keep the top maxSynonymHitsPerDoc highest-scoring
		// synonym contributions so ranking is independent of synonym group insertion order.
		if numExpanded > 0 {
			var topSyn [maxSynonymHitsPerDoc]synContrib
			topCount := 0
			for idx := 0; idx < numExpanded; idx++ {
				pseudoTF := 0.0
				var synFields [numFields]bool
				for f := 0; f < numFields; f++ {
					tf := expandedTF[docExpBase+f*numExpanded+idx]
					if tf <= 0 {
						continue
					}
					pseudoTF += tf * fieldNorm[f]
					synFields[f] = true
				}
				if pseudoTF <= 0 {
					continue
				}
				contrib := synonymScale * idfExpanded[idx] * ((bm25K1 + 1.0) * pseudoTF) / (bm25K1 + pseudoTF)
				cand := synContrib{score: contrib, fieldHit: synFields}
				if topCount < maxSynonymHitsPerDoc {
					topSyn[topCount] = cand
					topCount++
				} else {
					minIdx := 0
					for k := 1; k < maxSynonymHitsPerDoc; k++ {
						if topSyn[k].score < topSyn[minIdx].score {
							minIdx = k
						}
					}
					if cand.score > topSyn[minIdx].score {
						topSyn[minIdx] = cand
					}
				}
			}
			for k := 0; k < topCount; k++ {
				lexical += topSyn[k].score
				for f := 0; f < numFields; f++ {
					if topSyn[k].fieldHit[f] {
						fieldHit[f] = true
					}
				}
			}
		}

		// 5. Mild recency & active-state tie-breaking only for lexically matched sessions.
		total := lexical
		if total > 0 {
			if d.updatedMS > 0 && nowMS >= d.updatedMS {
				ageHours := float64(nowMS-d.updatedMS) / float64(time.Hour/time.Millisecond)
				total += recencyWeight * math.Pow(0.5, ageHours/recencyHalfLifeHours)
			}
			switch strings.ToLower(d.state) {
			case "needs_you", "working":
				total += 0.30
			case "unread":
				total += 0.18
			}
		}

		var fields []string
		for f := 0; f < numFields; f++ {
			if fieldHit[f] && fieldLabel[f] != "" {
				fields = append(fields, fieldLabel[f])
			}
		}
		out[i] = Result{
			index:       i,
			score:       total,
			updatedMS:   d.updatedMS,
			matchFields: fields,
		}
	}

	sortResults(out, docs)
	return out
}

// sortResults orders results deterministically under a strict weak ordering by
// quantizing scores to discrete 1e-6 buckets (avoiding epsilon-band intransitivity).
func sortResults(out []Result, docs []Document) {
	sort.SliceStable(out, func(i, j int) bool {
		si := math.Round(out[i].score * scoreBucketScale)
		sj := math.Round(out[j].score * scoreBucketScale)
		if si != sj {
			return si > sj
		}
		if out[i].updatedMS != out[j].updatedMS {
			return out[i].updatedMS > out[j].updatedMS
		}
		return docs[out[i].index].id < docs[out[j].index].id
	})
}
