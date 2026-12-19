package memrecall

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func makeWeightedRecallEntry(rawID, text, facet string, tags, categories []string, rank, order int) RecallEntry {
	return NewRecallEntry(
		"memory-extension:"+rawID,
		rawID,
		text,
		facet,
		tags,
		categories,
		"qa-memory",
		rank,
		order,
	)
}

func TestRecallScoreV2EnabledSwitch(t *testing.T) {
	if RecallScoreV2Enabled(nil) {
		t.Fatal("nil getenv must default to false")
	}
	cases := []struct {
		name      string
		memoryLab string
		scoreV2   string
		want      bool
	}{
		{"both_unset", "", "", false},
		{"score_only", "", "1", false},
		{"lab_only", "1", "", false},
		{"lab_disabled", "0", "1", false},
		{"score_disabled", "1", "0", false},
		{"invalid_lab", "unexpected", "1", false},
		{"invalid_score", "1", "unexpected", false},
		{"both_numeric", "1", "1", true},
		{"both_words", "true", "on", true},
		{"case_and_space", "  YES  ", " TRUE ", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RecallScoreV2Enabled(func(key string) string {
				switch key {
				case EnvMemoryLab:
					return tc.memoryLab
				case EnvRecallScoreV2:
					return tc.scoreV2
				default:
					return ""
				}
			})
			if got != tc.want {
				t.Fatalf("RecallScoreV2Enabled(%q, %q) = %v, want %v", tc.memoryLab, tc.scoreV2, got, tc.want)
			}
		})
	}
}

func TestWeightedLexicalScoreFixedSamples(t *testing.T) {
	cases := []struct {
		name       string
		text       string
		facet      string
		tags       []string
		categories []string
		terms      []string
		wantClass  int
		wantScore  int
	}{
		{
			name: "no_match_returns_none", text: "unrelated note", terms: []string{"cobalt"},
			wantClass: lexicalMatchNone, wantScore: 0,
		},
		{
			name: "exact_tag_beats_body_without_double_counting", text: "cobalt body", tags: []string{"cobalt"}, terms: []string{"cobalt"},
			wantClass: lexicalMatchExactSubject, wantScore: 1000,
		},
		{
			name: "exact_facet", facet: "cobalt", terms: []string{"cobalt"},
			wantClass: lexicalMatchExactSubject, wantScore: 1000,
		},
		{
			name: "partial_tag", tags: []string{"cobalt-rollout"}, terms: []string{"cobalt"},
			wantClass: lexicalMatchPartialSubject, wantScore: 500,
		},
		{
			name: "partial_facet", facet: "cobalt rollout", terms: []string{"cobalt"},
			wantClass: lexicalMatchPartialSubject, wantScore: 500,
		},
		{
			name: "category_beats_body_without_double_counting", text: "cobalt body", categories: []string{"cobalt-operations"}, terms: []string{"cobalt"},
			wantClass: lexicalMatchCategory, wantScore: 200,
		},
		{
			name: "body_only", text: "cobalt body", terms: []string{"cobalt"},
			wantClass: lexicalMatchBody, wantScore: 100,
		},
		{
			name: "distinct_terms_accumulate_their_strongest_fields", text: "deploy body", tags: []string{"cobalt"}, terms: []string{"cobalt", "deploy"},
			wantClass: lexicalMatchExactSubject, wantScore: 1100,
		},
		{
			name: "duplicate_query_terms_do_not_add_score", tags: []string{"cobalt"}, terms: []string{"cobalt", " COBALT ", "cobalt"},
			wantClass: lexicalMatchExactSubject, wantScore: 1000,
		},
		{
			name: "repeated_fields_do_not_add_score", text: "cobalt cobalt", facet: "cobalt", tags: []string{"cobalt", "cobalt"}, categories: []string{"cobalt"}, terms: []string{"cobalt"},
			wantClass: lexicalMatchExactSubject, wantScore: 1000,
		},
		{
			name: "empty_terms_return_none", text: "cobalt", terms: []string{"", "  "},
			wantClass: lexicalMatchNone, wantScore: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotClass, gotScore := weightedLexicalScore(tc.text, tc.facet, tc.tags, tc.categories, tc.terms)
			if gotClass != tc.wantClass || gotScore != tc.wantScore {
				t.Fatalf("weightedLexicalScore() = class %d score %d, want class %d score %d", gotClass, gotScore, tc.wantClass, tc.wantScore)
			}
		})
	}
}

func weightedOrderFixture() []RecallEntry {
	return []RecallEntry{
		makeWeightedRecallEntry("body", "cobalt body note", "world", nil, nil, 400, 1),
		makeWeightedRecallEntry("category", "category note", "world", nil, []string{"cobalt-operations"}, 300, 2),
		makeWeightedRecallEntry("partial-tag", "partial subject note", "world", []string{"cobalt-rollout"}, nil, 200, 3),
		makeWeightedRecallEntry("exact-tag", "exact subject note", "world", []string{"cobalt"}, nil, 100, 4),
		makeWeightedRecallEntry("no-match", "unrelated note", "world", nil, nil, 1000, 5),
	}
}

func TestSelectRecallScoreV2SwitchMatrix(t *testing.T) {
	wantV2 := []string{"exact-tag", "partial-tag", "category", "body"}
	for _, snrEnabled := range []bool{false, true} {
		for _, scoreV2 := range []bool{false, true} {
			t.Run(fmt.Sprintf("snr_%t_score_v2_%t", snrEnabled, scoreV2), func(t *testing.T) {
				t.Setenv(EnvMemoryLab, "1")
				scoreValue := "0"
				if scoreV2 {
					scoreValue = "1"
				}
				t.Setenv(EnvRecallScoreV2, scoreValue)
				entries := weightedOrderFixture()
				got := SelectRecallWithMode(snrEnabled, entries, "cobalt", "", "", nil, "", 4096, nil)
				if scoreV2 {
					if ids := selectedRawIDs(got); !slices.Equal(ids, wantV2) {
						t.Fatalf("v2 strict field order = %v, want %v", ids, wantV2)
					}
					duplicateQuery := SelectRecallWithMode(snrEnabled, entries, "cobalt COBALT cobalt", "", "", nil, "", 4096, nil)
					if ids := selectedRawIDs(duplicateQuery); !slices.Equal(ids, wantV2) {
						t.Fatalf("duplicate query terms changed v2 order = %v, want %v", ids, wantV2)
					}
					return
				}

				var want []SelectedEntry
				if snrEnabled {
					want = SelectRecall(entries, "cobalt", "", "", nil, "", 4096, nil)
				} else {
					want = SelectRecallLegacy(entries, "cobalt", "", "", nil, "", 4096, nil)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("score v2 off changed the original path:\ngot  %+v\nwant %+v", got, want)
				}
			})
		}
	}
}

func TestSelectRecallScoreV2MemoryLabGateCompatibility(t *testing.T) {
	for _, memoryLab := range []string{"", "0", "off"} {
		for _, snrEnabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("lab_%q_snr_%t", memoryLab, snrEnabled), func(t *testing.T) {
				t.Setenv(EnvMemoryLab, memoryLab)
				t.Setenv(EnvRecallScoreV2, "1")
				entries := weightedOrderFixture()
				got := SelectRecallWithMode(snrEnabled, entries, "cobalt", "", "", nil, "", 4096, nil)
				var want []SelectedEntry
				if snrEnabled {
					want = SelectRecall(entries, "cobalt", "", "", nil, "", 4096, nil)
				} else {
					want = SelectRecallLegacy(entries, "cobalt", "", "", nil, "", 4096, nil)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("memory lab off changed the original path:\ngot  %+v\nwant %+v", got, want)
				}
			})
		}
	}
}

func TestSelectRecallScoreV2NoMatchAndTieBreakers(t *testing.T) {
	t.Setenv(EnvMemoryLab, "1")
	t.Setenv(EnvRecallScoreV2, "1")
	for _, snrEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("snr_%t", snrEnabled), func(t *testing.T) {
			if got := SelectRecallWithMode(snrEnabled, weightedOrderFixture(), "absent", "", "", nil, "", 4096, nil); len(got) != 0 {
				t.Fatalf("no lexical match returned entries: %v", selectedRawIDs(got))
			}

			entries := []RecallEntry{
				makeWeightedRecallEntry("rank-low", "low", "world", []string{"cobalt"}, nil, 700, 4),
				makeWeightedRecallEntry("order-old", "old", "world", []string{"cobalt"}, nil, 800, 2),
				makeWeightedRecallEntry("rank-high", "high", "world", []string{"cobalt"}, nil, 900, 1),
				makeWeightedRecallEntry("order-new", "new", "world", []string{"cobalt"}, nil, 800, 3),
			}
			got := SelectRecallWithMode(snrEnabled, entries, "cobalt", "", "", nil, "", 4096, nil)
			want := []string{"rank-high", "order-new", "order-old", "rank-low"}
			if ids := selectedRawIDs(got); !slices.Equal(ids, want) {
				t.Fatalf("rank/order tie-breakers = %v, want %v", ids, want)
			}
		})
	}
	if tier := ComputeMatchTier(0, 0, 0, 1, false); tier != MatchTierNone {
		t.Fatalf("no match tier = %d, want MatchTierNone", tier)
	}
}

func TestSelectRecallScoreV2ProjectOnlyAndScopeCompatibility(t *testing.T) {
	entries := []RecallEntry{
		makeWeightedRecallEntry("wrong-project", "cobalt wrong project", "world", []string{"cobalt", "scope:project:other"}, nil, 1000, 1),
		makeWeightedRecallEntry("project-match", "cobalt project match", "world", []string{"scope:project:amber"}, nil, 800, 2),
		makeWeightedRecallEntry("global", "cobalt global", "world", []string{"scope:global"}, nil, 900, 3),
	}
	t.Setenv(EnvMemoryLab, "1")
	t.Setenv(EnvRecallScoreV2, "1")
	for _, snrEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("snr_%t", snrEnabled), func(t *testing.T) {
			gotProjectOnly := SelectRecallWithMode(snrEnabled, entries, "", "amber", "", nil, "", 4096, nil)
			var wantProjectOnly []SelectedEntry
			if snrEnabled {
				wantProjectOnly = SelectRecall(entries, "", "amber", "", nil, "", 4096, nil)
			} else {
				wantProjectOnly = SelectRecallLegacy(entries, "", "amber", "", nil, "", 4096, nil)
			}
			if !reflect.DeepEqual(gotProjectOnly, wantProjectOnly) {
				t.Fatalf("project-only recall changed under v2:\ngot  %+v\nwant %+v", gotProjectOnly, wantProjectOnly)
			}

			got := SelectRecallWithMode(snrEnabled, entries, "cobalt", "amber", "", nil, "", 4096, nil)
			ids := selectedRawIDs(got)
			if slices.Contains(ids, "wrong-project") {
				t.Fatalf("v2 admitted a non-active project entry: %v", ids)
			}
			if !slices.Contains(ids, "project-match") || !slices.Contains(ids, "global") {
				t.Fatalf("v2 dropped eligible project or global entries: %v", ids)
			}
		})
	}
}

type weightedQualityEntry struct {
	entry     RecallEntry
	relevant  bool
	pollution bool
}

func weightedQualityFixture() []weightedQualityEntry {
	return []weightedQualityEntry{
		{entry: makeWeightedRecallEntry("exact-tag", "verified exact tag", "world", []string{"cobalt"}, nil, 100, 1), relevant: true},
		{entry: makeWeightedRecallEntry("partial-tag", "verified partial tag", "world", []string{"cobalt-rollout"}, nil, 120, 2), relevant: true},
		{entry: makeWeightedRecallEntry("category", "verified category", "world", nil, []string{"cobalt-operations"}, 140, 3), relevant: true},
		{entry: makeWeightedRecallEntry("exact-facet", "verified exact facet", "cobalt", nil, nil, 160, 4), relevant: true},
		{entry: makeWeightedRecallEntry("relevant-body", "cobalt verified body", "world", nil, nil, 500, 5), relevant: true},
		{entry: makeWeightedRecallEntry("pollution-a", "cobalt unverified noise a", "world", nil, nil, 900, 6), pollution: true},
		{entry: makeWeightedRecallEntry("pollution-b", "cobalt unverified noise b", "world", nil, nil, 890, 7), pollution: true},
		{entry: makeWeightedRecallEntry("pollution-c", "cobalt unverified noise c", "world", nil, nil, 880, 8), pollution: true},
		{entry: makeWeightedRecallEntry("pollution-d", "cobalt unverified noise d", "world", nil, nil, 870, 9), pollution: true},
	}
}

func TestSelectRecallScoreV2FixedTop5Quality(t *testing.T) {
	fixture := weightedQualityFixture()
	entries := make([]RecallEntry, len(fixture))
	labels := make(map[string]weightedQualityEntry, len(fixture))
	for i, item := range fixture {
		entries[i] = item.entry
		labels[item.entry.RawID()] = item
	}
	metrics := func(ids []string) (relevant, pollution int) {
		if len(ids) > 5 {
			ids = ids[:5]
		}
		for _, id := range ids {
			if labels[id].relevant {
				relevant++
			}
			if labels[id].pollution {
				pollution++
			}
		}
		return relevant, pollution
	}

	cases := []struct {
		name       string
		snrEnabled bool
		wantOld    []string
		wantNew    []string
	}{
		{
			name: "legacy", snrEnabled: false,
			wantOld: []string{"pollution-a", "pollution-b", "pollution-c", "pollution-d", "relevant-body"},
			wantNew: []string{"exact-facet", "exact-tag", "partial-tag", "category", "pollution-a"},
		},
		{
			name: "snr", snrEnabled: true,
			wantOld: []string{"exact-facet", "exact-tag", "partial-tag", "pollution-a", "pollution-b"},
			wantNew: []string{"exact-facet", "exact-tag", "partial-tag", "category", "pollution-a"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvMemoryLab, "1")
			t.Setenv(EnvRecallScoreV2, "0")
			oldGot := SelectRecallWithMode(tc.snrEnabled, entries, "cobalt", "", "", nil, "", 4096, nil)
			oldIDs := selectedRawIDs(oldGot)
			if len(oldIDs) < 5 {
				oldIDs = append(slices.Clone(oldIDs), make([]string, 5-len(oldIDs))...)
			}
			oldIDs = oldIDs[:5]
			if !slices.Equal(oldIDs, tc.wantOld) {
				t.Fatalf("fixed old top 5 = %v, want %v", oldIDs, tc.wantOld)
			}

			t.Setenv(EnvRecallScoreV2, "1")
			newGot := SelectRecallWithMode(tc.snrEnabled, entries, "cobalt", "", "", nil, "", 4096, nil)
			newIDs := selectedRawIDs(newGot)
			if len(newIDs) < 5 {
				newIDs = append(slices.Clone(newIDs), make([]string, 5-len(newIDs))...)
			}
			newIDs = newIDs[:5]
			if !slices.Equal(newIDs, tc.wantNew) {
				t.Fatalf("fixed new top 5 = %v, want %v", newIDs, tc.wantNew)
			}

			oldRelevant, oldPollution := metrics(oldIDs)
			newRelevant, newPollution := metrics(newIDs)
			t.Logf(
				"old top5=%v relevant=%.2f pollution=%.2f; new top5=%v relevant=%.2f pollution=%.2f",
				oldIDs, float64(oldRelevant)/5, float64(oldPollution)/5,
				newIDs, float64(newRelevant)/5, float64(newPollution)/5,
			)
			if newRelevant < oldRelevant {
				t.Fatalf("top-5 relevant rate fell: old %d/5, new %d/5", oldRelevant, newRelevant)
			}
			if newPollution > oldPollution {
				t.Fatalf("top-5 pollution rose: old %d/5, new %d/5", oldPollution, newPollution)
			}
		})
	}
}
