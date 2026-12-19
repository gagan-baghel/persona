package memrecall

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func makeRecallEntry(rawID, text, facet string, tags []string, rank, order int) RecallEntry {
	return NewRecallEntry(
		"memory-extension:"+rawID,
		rawID,
		text,
		facet,
		tags,
		nil,
		"qa-memory",
		rank,
		order,
	)
}

func selectedRawIDs(items []SelectedEntry) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Entry().RawID()
	}
	return out
}

func TestRecallSNREnabledSwitch(t *testing.T) {
	if RecallSNREnabled(nil) {
		t.Fatal("nil getenv must default to false")
	}
	cases := []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"off", false},
		{"no", false},
		{"unexpected", false},
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"  on  ", true},
		{"Yes", true},
	}
	for _, tc := range cases {
		got := RecallSNREnabled(func(k string) string {
			if k != EnvRecallSNR {
				return ""
			}
			return tc.raw
		})
		if got != tc.want {
			t.Errorf("RecallSNREnabled(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestClassifyLayer(t *testing.T) {
	cases := []struct {
		id, facet, want string
	}{
		{"portrait:overview", "persona", LayerSummary},
		{"memory-extension:portrait:boundaries", "interaction", LayerSummary},
		{"profile:main", "world", LayerSummary},
		{"ledger:rule-1", "interaction", LayerRule},
		{"memory-extension:ov:item-1", "", LayerRule},
		{"lr-1234abcd", "persona", LayerRule},
		{"memory-extension:lr-5678ef01", "workflow", LayerRule},
		{"lg-9999aaaa", "persona", LayerRule},
		{"memory-extension:lg-8888bbbb", "", LayerRule},
		{"lp-7777cccc", "persona", LayerRule},
		{"w-1", "workflow", LayerRule},
		{"j-1", "judgement", LayerRule},
		{"i-1", "interaction", LayerRule},
		{"t-1", "tools", LayerRule},
		{"e-1", "world", LayerFact},
		{"p-1", "people", LayerFact},
		{"person:alex", "interaction", LayerFact},
		{"misc-1", "", LayerFact},
	}
	for _, tc := range cases {
		if got := ClassifyLayer(tc.id, tc.facet); got != tc.want {
			t.Errorf("ClassifyLayer(%q, %q) = %q, want %q", tc.id, tc.facet, got, tc.want)
		}
	}
}

func TestSelectRecallSummaryGate(t *testing.T) {
	const budget = 3072

	t.Run("blocks_body_only_substring_match", func(t *testing.T) {
		entries := []RecallEntry{
			makeRecallEntry("portrait:overview", "overview mentioning cobalt rollout "+strings.Repeat("x", 1200), "persona", []string{"user-profile", "boundaries"}, 990, 1),
			makeRecallEntry("profile:summary", "profile mentioning cobalt notes "+strings.Repeat("y", 900), "persona", []string{"profile-card"}, 980, 2),
			makeRecallEntry("w-cobalt", "cobalt rollout requires canary check", "world", []string{"cobalt"}, 250, 3),
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		if !slices.Equal(ids, []string{"w-cobalt"}) {
			t.Fatalf("Summary Gate failed to block body-only portrait/profile: got %v, want [w-cobalt]", ids)
		}
	})

	t.Run("explicit_subject_capped_at_one_block_and_25_percent_with_other_layers", func(t *testing.T) {
		entries := []RecallEntry{
			// 1,200 B exceeds 25% of 3,072 B (768 B), so blocked when another layer matches.
			makeRecallEntry("portrait:large", "portrait summary "+strings.Repeat("a", 1200), "persona", []string{"portrait"}, 990, 1),
			// Two <= 768 B portraits; only the higher-ranked one should be admitted.
			makeRecallEntry("portrait:compact-1", "portrait compact primary "+strings.Repeat("b", 400), "persona", []string{"portrait"}, 950, 2),
			makeRecallEntry("profile:compact-2", "portrait compact secondary "+strings.Repeat("c", 300), "persona", []string{"portrait"}, 900, 3),
			// Other layer match.
			makeRecallEntry("r-1", "rule noting portrait privacy boundaries", "interaction", []string{"portrait"}, 800, 4),
		}
		got := SelectRecall(entries, "portrait", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		if !slices.Equal(ids, []string{"portrait:compact-1", "r-1"}) {
			t.Fatalf("got %v, want [portrait:compact-1 r-1]", ids)
		}
		if got[0].Layer() != LayerSummary || len(got[0].Text()) > budget/4 {
			t.Fatalf("admitted summary violates layer or 25%% cap: layer=%q len=%d", got[0].Layer(), len(got[0].Text()))
		}
	})

	t.Run("lone_summary_match_allowed_above_25_percent_up_to_max_bytes", func(t *testing.T) {
		entries := []RecallEntry{
			makeRecallEntry("portrait:full", "portrait overview "+strings.Repeat("p", 1400), "persona", []string{"portrait"}, 990, 1),
			makeRecallEntry("profile:second", "portrait extra "+strings.Repeat("q", 500), "persona", []string{"portrait"}, 950, 2),
		}
		got := SelectRecall(entries, "portrait", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		if !slices.Equal(ids, []string{"portrait:full"}) {
			t.Fatalf("lone summary match got %v, want [portrait:full]", ids)
		}
	})
}

func TestSelectRecallMatchTierOverridesStaticRank(t *testing.T) {
	const budget = 3072

	t.Run("single_term_tier3_beats_tier2_beats_tier1_regardless_of_rank", func(t *testing.T) {
		entries := []RecallEntry{
			makeRecallEntry("body-high", "general notes about cobalt pipeline", "interaction", []string{"general"}, 980, 1),
			makeRecallEntry("subj-sub", "pipeline checklist", "world", []string{"cobalt-core"}, 950, 2),
			makeRecallEntry("subj-exact", "exact subject rule for cobalt", "world", []string{"cobalt"}, 250, 3),
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		want := []string{"subj-exact", "subj-sub", "body-high"}
		if !slices.Equal(ids, want) {
			t.Fatalf("order = %v, want %v", ids, want)
		}
		if got[0].MatchTier() != MatchTierStrong || got[1].MatchTier() != MatchTierMedium || got[2].MatchTier() != MatchTierBody {
			t.Fatalf("tiers = [%d %d %d], want [3 2 1]", got[0].MatchTier(), got[1].MatchTier(), got[2].MatchTier())
		}
	})

	t.Run("project_match_and_multi_term_full_match_lexicographic_order", func(t *testing.T) {
		entries := []RecallEntry{
			// 2/2 terms in body -> fullMatch=true, matched=2, Tier 2
			makeRecallEntry("full-body", "release rollback runbook", "workflow", nil, 200, 1),
			// 1/2 terms exact subject + active project -> fullMatch=false, matched=1, Tier 3, sameProject=true
			makeRecallEntry("proj-tier3", "release gate for amber", "workflow", []string{"release", "scope:project:amber"}, 300, 2),
			// 1/2 terms exact subject, global -> fullMatch=false, matched=1, Tier 3, sameProject=false
			makeRecallEntry("global-tier3", "release global rule", "workflow", []string{"release"}, 950, 3),
			// 1/2 terms body only -> fullMatch=false, matched=1, Tier 1
			makeRecallEntry("body-tier1", "rollback log snippet", "world", nil, 990, 4),
		}
		got := SelectRecall(entries, "release rollback", "amber", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		want := []string{"full-body", "proj-tier3", "global-tier3", "body-tier1"}
		if !slices.Equal(ids, want) {
			t.Fatalf("lexicographic order = %v, want %v", ids, want)
		}
	})
}

func TestSelectRecallTier1MarginalCutoffAndTurnStopLoss(t *testing.T) {
	const budget = 3072

	t.Run("after_4_strong_entries_tier1_capped_at_2_entries_and_400B", func(t *testing.T) {
		var entries []RecallEntry
		for i := 1; i <= 4; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("strong-%d", i),
				fmt.Sprintf("strong rule %d for cobalt", i),
				"workflow",
				[]string{"cobalt"},
				800-i,
				i,
			))
		}
		for i := 1; i <= 5; i++ {
			// Each Tier 1 entry is 150 B: 2 fit (300 B <= 400 B), 3rd would exceed both count (2) and bytes (450 > 400).
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("weak-%d", i),
				fmt.Sprintf("cobalt weak body %d %s", i, strings.Repeat("w", 130)),
				"world",
				nil,
				700-i,
				10+i,
			))
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		tier1Count, tier1Bytes := 0, 0
		for _, it := range got {
			if it.MatchTier() == MatchTierBody {
				tier1Count++
				tier1Bytes += len(it.Text())
			}
		}
		if tier1Count != 2 || tier1Bytes > Tier1AfterStrongMaxBytes {
			t.Fatalf("after 4 strong entries: tier1Count=%d tier1Bytes=%d, want 2 and <= %d", tier1Count, tier1Bytes, Tier1AfterStrongMaxBytes)
		}
	})

	t.Run("after_900B_strong_entries_tier1_capped_at_400B", func(t *testing.T) {
		entries := []RecallEntry{
			makeRecallEntry("strong-big-1", "cobalt spec "+strings.Repeat("s", 500), "workflow", []string{"cobalt"}, 850, 1),
			makeRecallEntry("strong-big-2", "cobalt spec "+strings.Repeat("t", 450), "workflow", []string{"cobalt"}, 840, 2),
			makeRecallEntry("weak-260a", "cobalt note a "+strings.Repeat("a", 246), "world", nil, 700, 3),
			makeRecallEntry("weak-260b", "cobalt note b "+strings.Repeat("b", 246), "world", nil, 690, 4),
			makeRecallEntry("weak-120", "cobalt note c "+strings.Repeat("c", 106), "world", nil, 680, 5),
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		tier1Count, tier1Bytes := 0, 0
		for _, it := range got {
			if it.MatchTier() == MatchTierBody {
				tier1Count++
				tier1Bytes += len(it.Text())
			}
		}
		// weak-260a (260 B) + weak-120 (120 B) = 380 B <= 400 B (weak-260b skipped because 520 > 400).
		if tier1Count != 2 || tier1Bytes != 380 {
			t.Fatalf("after >=900B strong: tier1Count=%d tier1Bytes=%d, want 2 and 380", tier1Count, tier1Bytes)
		}
	})

	t.Run("zero_strong_requires_snr_gate_and_caps_at_6_entries_1200B", func(t *testing.T) {
		entries := []RecallEntry{
			// Generic stopword "task" with Rank < 450 must be filtered out.
			makeRecallEntry("low-stopword", "weekly task memo", "world", nil, 300, 1),
			// Rank >= 450 passes SNR gate even for generic stopword.
			makeRecallEntry("high-rank", "important task checkpoint", "world", nil, 450, 2),
		}
		got := SelectRecall(entries, "task", "", "", nil, "", budget, nil)
		if ids := selectedRawIDs(got); !slices.Equal(ids, []string{"high-rank"}) {
			t.Fatalf("zero-strong stopword SNR gate got %v, want [high-rank]", ids)
		}

		// Low-rank entry matching a standalone technical identifier ("pg-18") passes SNR gate,
		// while a substring inside another word ("pg-180") fails whole-word check.
		techEntries := []RecallEntry{
			makeRecallEntry("tech-whole", "cluster runs pg-18 with wal archiving", "world", nil, 250, 1),
			makeRecallEntry("tech-sub", "cluster runs pg-180 legacy node", "world", nil, 250, 2),
		}
		gotTech := SelectRecall(techEntries, "pg-18", "", "", nil, "", budget, nil)
		if ids := selectedRawIDs(gotTech); !slices.Equal(ids, []string{"tech-whole"}) {
			t.Fatalf("zero-strong tech identifier got %v, want [tech-whole]", ids)
		}

		// Non-ASCII 2-char standalone entity passes SNR gate, while 1-char does not.
		cjkEntries := []RecallEntry{
			makeRecallEntry("cjk-low", "synthetic note mentioning 星火 service", "world", nil, 250, 1),
		}
		if got2 := SelectRecall(cjkEntries, "星火", "", "", nil, "", budget, nil); !slices.Equal(selectedRawIDs(got2), []string{"cjk-low"}) {
			t.Fatalf("2-char non-ASCII entity SNR gate got %v, want [cjk-low]", selectedRawIDs(got2))
		}
		if got1 := SelectRecall(cjkEntries, "星", "", "", nil, "", budget, nil); len(got1) != 0 {
			t.Fatalf("1-char non-ASCII should fail zero-strong SNR gate, got %v", selectedRawIDs(got1))
		}

		// Cap at 6 entries when short.
		var shortEntries []RecallEntry
		for i := 1; i <= 10; i++ {
			shortEntries = append(shortEntries, makeRecallEntry(
				fmt.Sprintf("short-%d", i),
				fmt.Sprintf("cobalt short note %d", i),
				"world",
				nil,
				600-i,
				i,
			))
		}
		gotShort := SelectRecall(shortEntries, "cobalt", "", "", nil, "", budget, nil)
		if len(gotShort) != Tier1ZeroStrongMaxCount {
			t.Fatalf("zero-strong short count = %d, want %d", len(gotShort), Tier1ZeroStrongMaxCount)
		}

		// Cap at 1,200 B when entries are 350 B each (3 * 350 = 1,050 B <= 1,200 B; 4th would be 1,400 B).
		var medEntries []RecallEntry
		for i := 1; i <= 6; i++ {
			medEntries = append(medEntries, makeRecallEntry(
				fmt.Sprintf("med-%d", i),
				fmt.Sprintf("cobalt body %d %s", i, strings.Repeat("m", 336)),
				"world",
				nil,
				600-i,
				i,
			))
		}
		gotMed := SelectRecall(medEntries, "cobalt", "", "", nil, "", budget, nil)
		totalBytes := 0
		for _, it := range gotMed {
			totalBytes += len(it.Text())
		}
		if len(gotMed) != 3 || totalBytes > Tier1ZeroStrongMaxBytes {
			t.Fatalf("zero-strong medium cap = %d entries / %d B, want 3 entries / <= %d B", len(gotMed), totalBytes, Tier1ZeroStrongMaxBytes)
		}
	})

	t.Run("turn_ledger_1500B_stoploss_and_tier23_exempt", func(t *testing.T) {
		led := NewTurnRecallLedger(DefaultMaxSessions)
		const sess = "sess-tier1-stoploss"
		led.BeginTurn(sess, NewTurnDedup())

		var pool []RecallEntry
		for i := 1; i <= 12; i++ {
			pool = append(pool, makeRecallEntry(
				fmt.Sprintf("t1-%02d", i),
				fmt.Sprintf("cobalt weak item %02d %s", i, strings.Repeat("x", 230)), // 250 B each
				"world",
				nil,
				600-i,
				i,
			))
		}
		// Call 1: 4 * 250 B = 1,000 B (per-call zero-strong cap is 1,200 B).
		r1 := SelectRecall(pool, "cobalt", "", "", led, sess, budget, nil)
		if len(r1) != 4 || led.SessionTier1Bytes(sess) != 1000 {
			t.Fatalf("call 1: len=%d tier1Bytes=%d, want 4 and 1000", len(r1), led.SessionTier1Bytes(sess))
		}
		// Call 2: turn remaining is 1,500 - 1,000 = 500 B -> admits 2 * 250 B = 500 B.
		r2 := SelectRecall(pool, "cobalt", "", "", led, sess, budget, nil)
		if len(r2) != 2 || led.SessionTier1Bytes(sess) != 1500 {
			t.Fatalf("call 2: len=%d tier1Bytes=%d, want 2 and 1500", len(r2), led.SessionTier1Bytes(sess))
		}
		// Call 3: Tier 1 exhausted (0 B left), but Tier 2 and Tier 3 still pass unrestricted.
		poolWithStrong := append(slices.Clone(pool),
			makeRecallEntry("strong-t3", "cobalt exact subject rule", "workflow", []string{"cobalt"}, 700, 99),
			makeRecallEntry("strong-t2", "cobalt partial subject rule", "judgement", []string{"cobalt-ops"}, 650, 98),
		)
		r3 := SelectRecall(poolWithStrong, "cobalt", "", "", led, sess, budget, nil)
		if ids := selectedRawIDs(r3); !slices.Equal(ids, []string{"strong-t3", "strong-t2"}) {
			t.Fatalf("call 3 after Tier 1 stop-loss: got %v, want [strong-t3 strong-t2]", ids)
		}
		if led.SessionTier1Bytes(sess) != 1500 {
			t.Fatalf("tier1Bytes changed on strong-only call: %d", led.SessionTier1Bytes(sess))
		}
		// Next turn resets Tier 1 byte accounting.
		led.BeginTurn(sess, NewTurnDedup())
		if led.SessionTier1Bytes(sess) != 0 {
			t.Fatalf("BeginTurn did not reset tier1Bytes: %d", led.SessionTier1Bytes(sess))
		}
		rNext := SelectRecall(pool, "cobalt", "", "", led, sess, budget, nil)
		if len(rNext) != 4 {
			t.Fatalf("new turn call len=%d, want 4", len(rNext))
		}
	})

	t.Run("concurrent_calls_zero_duplicates_and_respect_turn_tier1_cap", func(t *testing.T) {
		led := NewTurnRecallLedger(DefaultMaxSessions)
		const sess = "sess-tier1-concurrent"
		led.BeginTurn(sess, NewTurnDedup())

		var pool []RecallEntry
		for i := 1; i <= 20; i++ {
			pool = append(pool, makeRecallEntry(
				fmt.Sprintf("conc-t1-%02d", i),
				fmt.Sprintf("cobalt concurrent item %02d %s", i, strings.Repeat("z", 224)), // 250 B each
				"world",
				nil,
				700-i,
				i,
			))
		}

		const workers = 8
		results := make([][]SelectedEntry, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for w := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				results[idx] = SelectRecall(pool, "cobalt", "", "", led, sess, budget, nil)
			}(w)
		}
		close(start)
		wg.Wait()

		seen := map[string]bool{}
		totalBytes := 0
		for _, res := range results {
			for _, it := range res {
				if seen[it.ID()] {
					t.Fatalf("duplicate entry %q across concurrent SelectRecall calls", it.ID())
				}
				seen[it.ID()] = true
				totalBytes += len(it.Text())
			}
		}
		if totalBytes > TurnTier1MaxBytes {
			t.Fatalf("concurrent Tier 1 total = %d B > %d B", totalBytes, TurnTier1MaxBytes)
		}
		if led.SessionTier1Bytes(sess) != totalBytes {
			t.Fatalf("ledger tier1Bytes = %d, want %d", led.SessionTier1Bytes(sess), totalBytes)
		}
	})
}

func TestSelectRecallDualLayerQuotasAndToolsCap(t *testing.T) {
	const budget = 3072

	t.Run("rule_and_fact_both_protected_from_starvation", func(t *testing.T) {
		var entries []RecallEntry
		// 10 high-rank LayerRule entries (500 B each -> 5,000 B total, would completely fill 3,072 B without quota).
		for i := 1; i <= 10; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("ledger:r-%02d", i),
				fmt.Sprintf("cobalt workflow rule %02d %s", i, strings.Repeat("r", 476)),
				"workflow",
				[]string{"cobalt"},
				950-i,
				100-i,
			))
		}
		// 4 lower-rank LayerFact entries (300 B each).
		for i := 1; i <= 4; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("fact-%02d", i),
				fmt.Sprintf("cobalt world fact %02d %s", i, strings.Repeat("f", 279)),
				"world",
				[]string{"cobalt"},
				700-i,
				50-i,
			))
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ruleCount, factCount := 0, 0
		for _, it := range got {
			switch it.Layer() {
			case LayerRule:
				ruleCount++
			case LayerFact:
				factCount++
			}
		}
		if factCount < DualLayerMinCount {
			t.Fatalf("LayerFact starved: factCount=%d (want >= %d), ruleCount=%d", factCount, DualLayerMinCount, ruleCount)
		}
		if ruleCount < DualLayerMinCount {
			t.Fatalf("LayerRule starved: ruleCount=%d (want >= %d)", ruleCount, DualLayerMinCount)
		}
	})

	t.Run("unused_layer_quota_backfills_100_percent", func(t *testing.T) {
		var entries []RecallEntry
		// Only 1 short LayerFact entry (200 B).
		entries = append(entries, makeRecallEntry(
			"person:sam",
			"cobalt contact note "+strings.Repeat("f", 180),
			"people",
			[]string{"cobalt"},
			700,
			1,
		))
		// 6 LayerRule entries (500 B each -> 5 fit into remaining 2,872 B).
		for i := 1; i <= 6; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("ledger:r-%02d", i),
				fmt.Sprintf("cobalt rule %02d %s", i, strings.Repeat("r", 485)),
				"judgement",
				[]string{"cobalt"},
				900-i,
				10+i,
			))
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ruleCount, factCount, totalBytes := 0, 0, 0
		for _, it := range got {
			totalBytes += len(it.Text())
			if it.Layer() == LayerRule {
				ruleCount++
			} else if it.Layer() == LayerFact {
				factCount++
			}
		}
		if factCount != 1 || ruleCount != 5 || totalBytes != 2700 {
			t.Fatalf("backfill mismatch: fact=%d rule=%d bytes=%d, want 1, 5, 2700", factCount, ruleCount, totalBytes)
		}
	})

	t.Run("tools_soft_capped_at_50_percent_when_behavioral_rules_match", func(t *testing.T) {
		var entries []RecallEntry
		// 5 high-rank tools entries (500 B each).
		for i := 1; i <= 5; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("tool-%02d", i),
				fmt.Sprintf("cobalt tool rule %02d %s", i, strings.Repeat("t", 480)),
				"tools",
				[]string{"cobalt"},
				950-i,
				20+i,
			))
		}
		// 5 lower-rank non-tools behavioral entries (500 B each).
		for i := 1; i <= 5; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("wf-%02d", i),
				fmt.Sprintf("cobalt workflow %02d %s", i, strings.Repeat("w", 481)),
				"workflow",
				[]string{"cobalt"},
				800-i,
				10+i,
			))
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		toolsBytes, behaviorBytes := 0, 0
		for _, it := range got {
			if it.Entry().Facet() == "tools" {
				toolsBytes += len(it.Text())
			} else {
				behaviorBytes += len(it.Text())
			}
		}
		if toolsBytes > behaviorBytes {
			t.Fatalf("tools exceeded 50%% of LayerRule: tools=%d B, behavior=%d B", toolsBytes, behaviorBytes)
		}
		if toolsBytes != 1500 || behaviorBytes != 1500 {
			t.Fatalf("expected 50/50 split (1500/1500 B), got tools=%d behavior=%d", toolsBytes, behaviorBytes)
		}
	})

	t.Run("tools_backfills_100_percent_when_behavioral_candidates_exhausted", func(t *testing.T) {
		var entries []RecallEntry
		for i := 1; i <= 5; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("tool-%02d", i),
				fmt.Sprintf("cobalt tool rule %02d %s", i, strings.Repeat("t", 480)),
				"tools",
				[]string{"cobalt"},
				950-i,
				20+i,
			))
		}
		// Only 1 behavioral entry (400 B); all 5 tools entries (2,500 B) should fit via backfill (total 2,900 B <= 3,072 B).
		entries = append(entries, makeRecallEntry(
			"wf-only",
			"cobalt workflow single "+strings.Repeat("w", 377),
			"workflow",
			[]string{"cobalt"},
			800,
			1,
		))
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		toolsCount, wfCount := 0, 0
		for _, it := range got {
			if it.Entry().Facet() == "tools" {
				toolsCount++
			} else {
				wfCount++
			}
		}
		if wfCount != 1 || toolsCount != 5 {
			t.Fatalf("tools backfill failed: wf=%d tools=%d, want 1 and 5", wfCount, toolsCount)
		}
	})

	t.Run("fact_higher_rank_still_protects_rule_and_tools_50_percent_with_dual_layer", func(t *testing.T) {
		var entries []RecallEntry
		// 6 high-rank LayerFact entries (450 B each -> 2,700 B).
		for i := 1; i <= 6; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("fact-%02d", i),
				fmt.Sprintf("cobalt world fact %02d %s", i, strings.Repeat("f", 429)),
				"world",
				[]string{"cobalt"},
				960-i,
				30+i,
			))
		}
		// 3 tools entries (400 B each, Rank 850) + 3 workflow entries (400 B each, Rank 800).
		for i := 1; i <= 3; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("tool-%02d", i),
				fmt.Sprintf("cobalt tool note %02d %s", i, strings.Repeat("t", 380)),
				"tools",
				[]string{"cobalt"},
				850-i,
				20+i,
			))
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("wf-%02d", i),
				fmt.Sprintf("cobalt workflow %02d %s", i, strings.Repeat("w", 381)),
				"workflow",
				[]string{"cobalt"},
				800-i,
				10+i,
			))
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ruleCount, factCount, toolsBytes, behaviorBytes := 0, 0, 0, 0
		for _, it := range got {
			switch it.Layer() {
			case LayerFact:
				factCount++
			case LayerRule:
				ruleCount++
				if it.Entry().Facet() == "tools" {
					toolsBytes += len(it.Text())
				} else {
					behaviorBytes += len(it.Text())
				}
			}
		}
		if ruleCount < DualLayerMinCount || factCount < DualLayerMinCount {
			t.Fatalf("dual-layer starvation: rule=%d fact=%d, want >= %d each", ruleCount, factCount, DualLayerMinCount)
		}
		if toolsBytes > behaviorBytes {
			t.Fatalf("tools exceeded 50%% of LayerRule under dual-layer contention: tools=%d behavior=%d", toolsBytes, behaviorBytes)
		}
	})
}

func TestSelectRecallWithModeSwitchOnOffCompatibility(t *testing.T) {
	const budget = 3072
	entries := []RecallEntry{
		makeRecallEntry("portrait:overview", "summary mentioning deploy "+strings.Repeat("p", 900), "persona", []string{"profile-overview"}, 990, 1),
		makeRecallEntry("qa-global-high", "deploy global checklist", "world", []string{"scope:global"}, 950, 2),
		makeRecallEntry("qa-alpha-below", "deploy amber service", "workflow", []string{"scope:project:amber"}, 740, 3),
	}

	// Switch OFF -> legacy linear scoring:
	// portrait:overview (10+990=1000) > qa-global-high (10+950=960) > qa-alpha-below (10+740+200=950).
	gotLegacy := SelectRecallWithMode(false, entries, "deploy", "amber", "", nil, "", budget, nil)
	wantLegacy := []string{"portrait:overview", "qa-global-high", "qa-alpha-below"}
	if ids := selectedRawIDs(gotLegacy); !slices.Equal(ids, wantLegacy) {
		t.Fatalf("switch OFF (legacy) = %v, want %v", ids, wantLegacy)
	}

	// Switch ON -> SNR mode:
	// portrait:overview blocked by Summary Gate (subjectHits=0);
	// qa-alpha-below (MatchTier 3 via active project) beats qa-global-high (MatchTier 1).
	gotSNR := SelectRecallWithMode(true, entries, "deploy", "amber", "", nil, "", budget, nil)
	wantSNR := []string{"qa-alpha-below", "qa-global-high"}
	if ids := selectedRawIDs(gotSNR); !slices.Equal(ids, wantSNR) {
		t.Fatalf("switch ON (SNR) = %v, want %v", ids, wantSNR)
	}
}

func TestSelectRecallIntraCallDedup(t *testing.T) {
	const budget = 3072

	t.Run("suppresses_same_normalized_text_same_layer_and_cross_layer", func(t *testing.T) {
		led := NewTurnRecallLedger(DefaultMaxSessions)
		const sess = "sess-intra-dedup"
		led.BeginTurn(sess, NewTurnDedup())

		entries := []RecallEntry{
			// Rule + backing fact with different IDs but identical normalized text.
			makeRecallEntry("lr-rule-1", "Always verify cobalt backup checksums", "workflow", []string{"cobalt"}, 920, 1),
			makeRecallEntry("w-backing-1", "  always   verify cobalt backup checksums ", "world", []string{"cobalt"}, 700, 2),
			// Distinct fact entry so dual-layer reserve still selects real unique facts.
			makeRecallEntry("w-distinct", "cobalt secondary mirror lives in region-west", "world", []string{"cobalt"}, 650, 3),
			// Two Tier 1 duplicates with identical normalized text should only be admitted & counted once.
			makeRecallEntry("t1-dup-a", "cobalt staging log retention is 14 days", "world", nil, 600, 4),
			makeRecallEntry("t1-dup-b", "  COBALT staging log retention is 14 days ", "world", nil, 590, 5),
		}
		got := SelectRecall(entries, "cobalt", "", "", led, sess, budget, nil)
		ids := selectedRawIDs(got)
		want := []string{"lr-rule-1", "w-distinct", "t1-dup-a"}
		if !slices.Equal(ids, want) {
			t.Fatalf("intra-call dedup = %v, want %v", ids, want)
		}
		// Tier 1 bytes must count only t1-dup-a once.
		if gotBytes, wantBytes := led.SessionTier1Bytes(sess), len("cobalt staging log retention is 14 days"); gotBytes != wantBytes {
			t.Fatalf("tier1Bytes = %d, want %d (duplicate should not double-count)", gotBytes, wantBytes)
		}
	})

	t.Run("shadowing_last_behavioral_rule_unlocks_deferred_tools", func(t *testing.T) {
		entries := []RecallEntry{
			// Highest-ranked LayerFact shadows the only non-tools behavioral rule via identical normalized text.
			makeRecallEntry("fact-shadow", "cobalt shared check "+strings.Repeat("s", 180), "world", []string{"cobalt"}, 960, 1),
			makeRecallEntry("wf-shadowed", "  COBALT shared check "+strings.Repeat("s", 180)+" ", "workflow", []string{"cobalt"}, 800, 2),
			// High-rank tools entries (400 B each) should immediately unlock once wf-shadowed is shadowed,
			// ahead of lower-ranked fact-low entries.
			makeRecallEntry("tool-1", "cobalt tool primary "+strings.Repeat("t", 380), "tools", []string{"cobalt"}, 900, 3),
			makeRecallEntry("tool-2", "cobalt tool secondary "+strings.Repeat("u", 378), "tools", []string{"cobalt"}, 890, 4),
			makeRecallEntry("fact-low", "cobalt low fact "+strings.Repeat("f", 384), "world", []string{"cobalt"}, 700, 5),
		}
		// Budget 1,000 B: fact-shadow (200 B) + fact-low reserve (400 B) -> remaining 400 B goes to tool-1 (400 B),
		// never admitting wf-shadowed.
		got := SelectRecall(entries, "cobalt", "", "", nil, "", 1000, nil)
		ids := selectedRawIDs(got)
		if slices.Contains(ids, "wf-shadowed") {
			t.Fatalf("shadowed duplicate wf-shadowed must not be admitted: %v", ids)
		}
		if !slices.Contains(ids, "fact-shadow") || !slices.Contains(ids, "tool-1") {
			t.Fatalf("expected fact-shadow and unlocked tool-1, got %v", ids)
		}
	})
}

func TestSelectRecallLedgerPrefixesWithPersonaFacet(t *testing.T) {
	const budget = 3072
	// Guardrail lg-* with facet="persona" must be LayerRule (non-tools), activating the
	// tools 50% soft cap and never consuming LayerFact's anti-starvation reserve.
	var entries []RecallEntry
	for i := 1; i <= 4; i++ {
		entries = append(entries, makeRecallEntry(
			fmt.Sprintf("lg-guard-%02d", i),
			fmt.Sprintf("cobalt guardrail %02d %s", i, strings.Repeat("g", 380)),
			"persona",
			[]string{"cobalt"},
			935-i,
			30+i,
		))
		entries = append(entries, makeRecallEntry(
			fmt.Sprintf("tool-%02d", i),
			fmt.Sprintf("cobalt tool rule %02d %s", i, strings.Repeat("t", 380)),
			"tools",
			[]string{"cobalt"},
			960-i,
			20+i,
		))
	}
	for i := 1; i <= 3; i++ {
		entries = append(entries, makeRecallEntry(
			fmt.Sprintf("w-fact-%02d", i),
			fmt.Sprintf("cobalt world fact %02d %s", i, strings.Repeat("f", 279)),
			"world",
			[]string{"cobalt"},
			650-i,
			10+i,
		))
	}
	got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
	factCount, guardCount, toolsBytes, guardBytes := 0, 0, 0, 0
	for _, it := range got {
		rawID := it.Entry().RawID()
		switch {
		case strings.HasPrefix(rawID, "w-fact-"):
			factCount++
		case strings.HasPrefix(rawID, "lg-guard-"):
			if it.Layer() != LayerRule {
				t.Fatalf("guardrail %q classified as %q, want %q", rawID, it.Layer(), LayerRule)
			}
			guardCount++
			guardBytes += len(it.Text())
		case strings.HasPrefix(rawID, "tool-"):
			toolsBytes += len(it.Text())
		}
	}
	if factCount < DualLayerMinCount {
		t.Fatalf("real world facts starved by lg-* guardrails: factCount=%d (want >= %d)", factCount, DualLayerMinCount)
	}
	if guardCount == 0 || toolsBytes > guardBytes {
		t.Fatalf("tools 50%% cap failed against lg-* persona guardrails: guardCount=%d toolsBytes=%d guardBytes=%d", guardCount, toolsBytes, guardBytes)
	}
}

func TestSelectRecallProvenanceTailExcludedFromScoring(t *testing.T) {
	const budget = 100
	origText := "cobalt deployment uses canary rollout"
	renderedText := origText + " (from workspace-zebra notes)"
	e := NewRecallEntry("memory-extension:w-1", "w-1", renderedText, "world", nil, nil, "qa-memory", 800, 1).
		WithMatchText(origText)

	// Querying a term that appears ONLY in the provenance tail must NOT match in either legacy or SNR mode.
	if got := SelectRecallLegacy([]RecallEntry{e}, "workspace-zebra", "", "", nil, "", budget, nil); len(got) != 0 {
		t.Fatalf("legacy mode matched provenance tail: %v", selectedRawIDs(got))
	}
	if got := SelectRecall([]RecallEntry{e}, "workspace-zebra", "", "", nil, "", budget, nil); len(got) != 0 {
		t.Fatalf("SNR mode matched provenance tail: %v", selectedRawIDs(got))
	}

	// Querying a term in origText matches, outputs renderedText, and budgets against len(renderedText).
	if got := SelectRecallLegacy([]RecallEntry{e}, "canary", "", "", nil, "", budget, nil); len(got) != 1 || got[0].Text() != renderedText {
		t.Fatalf("legacy mode did not preserve renderedText: %+v", got)
	}
	// Budget tighter than len(renderedText) (66 B) but larger than len(origText) (37 B) must skip the entry.
	if got := SelectRecallLegacy([]RecallEntry{e}, "canary", "", "", nil, "", 50, nil); len(got) != 0 {
		t.Fatalf("legacy mode budgeted against origText instead of renderedText: %+v", got)
	}
	if got := SelectRecall([]RecallEntry{e}, "canary", "", "", nil, "", 50, nil); len(got) != 0 {
		t.Fatalf("SNR mode budgeted against origText instead of renderedText: %+v", got)
	}
}

func TestComputeMatchTierAndDiscriminativeTermTightening(t *testing.T) {
	// Exported ComputeMatchTier must return MatchTierNone when terms were requested but matched == 0.
	if got := ComputeMatchTier(0, 0, 0, 1, true); got != MatchTierNone {
		t.Fatalf("ComputeMatchTier(0,0,0,1,true) = %d, want MatchTierNone (%d)", got, MatchTierNone)
	}
	// Project-only (termCount == 0) with matchesProject == true stays MatchTierStrong.
	if got := ComputeMatchTier(0, 0, 0, 0, true); got != MatchTierStrong {
		t.Fatalf("ComputeMatchTier(0,0,0,0,true) = %d, want MatchTierStrong (%d)", got, MatchTierStrong)
	}

	cases := []struct {
		term string
		want bool
	}{
		{"this", false},
		{"that", false},
		{"with", false},
		{"should", false},
		{"about", false},
		{"(a)", false},
		{"a--", false},
		{"a-", false},
		{"星，", false},
		{"的。", false},
		{"a、", false},
		{"可以", false},
		{"需要", false},
		{"v2", true},
		{"s3", true},
		{"pg-18", true},
		{"cobalt", true},
		{"星火", true},
	}
	for _, tc := range cases {
		if got := IsDiscriminativeTerm(tc.term); got != tc.want {
			t.Errorf("IsDiscriminativeTerm(%q) = %v, want %v", tc.term, got, tc.want)
		}
	}
}

func TestSelectRecallMonotonicMiddleRegimeAndEdgeCases(t *testing.T) {
	const budget = 3072

	t.Run("sparse_strong_1_to_3_enforces_tier1_snr_and_6_entry_1200B_cap", func(t *testing.T) {
		entries := []RecallEntry{
			// 1 short strong hit (< 4 entries, < 900 B).
			makeRecallEntry("strong-1", "task checklist for release", "workflow", []string{"task"}, 800, 1),
			// Low-rank stopword body hit must be filtered by SNR gate in sparse-strong regime too.
			makeRecallEntry("weak-low-stopword", "weekly task memo", "world", nil, 300, 2),
		}
		for i := 1; i <= 8; i++ {
			entries = append(entries, makeRecallEntry(
				fmt.Sprintf("weak-high-%d", i),
				fmt.Sprintf("task note %d %s", i, strings.Repeat("n", 240)), // ~252 B each -> 4 fit (1,008 B <= 1,200 B)
				"world",
				nil,
				600-i,
				10+i,
			))
		}
		got := SelectRecall(entries, "task", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		if slices.Contains(ids, "weak-low-stopword") {
			t.Fatalf("sparse-strong regime admitted low-rank stopword Tier 1: %v", ids)
		}
		tier1Count, tier1Bytes := 0, 0
		for _, it := range got {
			if it.MatchTier() == MatchTierBody {
				tier1Count++
				tier1Bytes += len(it.Text())
			}
		}
		if tier1Count > Tier1ZeroStrongMaxCount || tier1Bytes > Tier1ZeroStrongMaxBytes {
			t.Fatalf("sparse-strong Tier 1 exceeded default cap: count=%d bytes=%d", tier1Count, tier1Bytes)
		}
		if tier1Count != 4 {
			t.Fatalf("sparse-strong Tier 1 count = %d, want 4 (~1008 B <= 1200 B)", tier1Count)
		}
	})

	t.Run("phase2_overbudget_last_behavior_unlocks_deferred_tools_before_lower_fact", func(t *testing.T) {
		// Budget 1,200 B:
		// - wf-1 (300 B, Rank 950) admitted -> behaviorBytes=300, rem=900
		// - tool-1 (300 B, Rank 940) admitted -> toolsBytes=300, rem=600
		// - tool-2 (300 B, Rank 930) deferred because toolsBytes+300=600 > behaviorBytes=300 while wf-big remains
		// - wf-big (700 B, Rank 920) skipped (> rem=600) -> last behavioral gone -> IMMEDIATELY unlocks tool-2 (300 B)!
		// - fact-low (500 B, Rank 700) does NOT fit after tool-2 took 300 B (rem=300 < 500).
		// (Single-layer rule + lower-ranked fact: use dualLayerActive=false by giving fact-low MatchTier 2? Wait:
		// with dualLayerActive=true, fact-low would be reserved in Phase 1; so test with 2 facts where fact-1
		// and fact-2 satisfy Phase 1 reserve, leaving fact-3 in Phase 2 after wf-big!)
		entries := []RecallEntry{
			makeRecallEntry("wf-1", "cobalt wf1 "+strings.Repeat("a", 189), "workflow", []string{"cobalt"}, 950, 1),   // 200 B
			makeRecallEntry("tool-1", "cobalt t1 "+strings.Repeat("b", 190), "tools", []string{"cobalt"}, 940, 2),     // 200 B
			makeRecallEntry("tool-2", "cobalt t2 "+strings.Repeat("c", 190), "tools", []string{"cobalt"}, 930, 3),     // 200 B
			makeRecallEntry("wf-big", "cobalt wfb "+strings.Repeat("d", 489), "workflow", []string{"cobalt"}, 920, 4), // 500 B
			makeRecallEntry("fact-1", "cobalt f1 "+strings.Repeat("e", 90), "world", []string{"cobalt"}, 800, 5),      // 100 B (reserve)
			makeRecallEntry("fact-2", "cobalt f2 "+strings.Repeat("f", 90), "world", []string{"cobalt"}, 790, 6),      // 100 B (reserve)
			makeRecallEntry("fact-3", "cobalt f3 "+strings.Repeat("g", 290), "world", []string{"cobalt"}, 700, 7),     // 300 B (lower rank than tool-2)
		}
		// Budget 950 B:
		// Phase 1 reserve: wf-1 (200), fact-1 (100), tool-1 (200), fact-2 (100) -> used 600, rem 350.
		// Phase 2: tool-2 (200) deferred (200+200 > 200 while wf-big unselected); wf-big (500 > 350) skipped ->
		// unlocks tool-2 (200 <= 350 -> rem 150) BEFORE fact-3 (300 > 150)!
		got := SelectRecall(entries, "cobalt", "", "", nil, "", 950, nil)
		ids := selectedRawIDs(got)
		if !slices.Contains(ids, "tool-2") || slices.Contains(ids, "fact-3") {
			t.Fatalf("expected deferred tool-2 to unlock ahead of lower-rank fact-3, got %v", ids)
		}
	})

	t.Run("phase1_giant_entry_leaves_room_for_opposing_layer_reserve", func(t *testing.T) {
		entries := []RecallEntry{
			makeRecallEntry("rule-giant", "cobalt giant "+strings.Repeat("r", 2187), "workflow", []string{"cobalt"}, 950, 1), // 2200 B
			makeRecallEntry("rule-small", "cobalt small "+strings.Repeat("s", 387), "workflow", []string{"cobalt"}, 900, 2),  // 400 B
			makeRecallEntry("fact-med", "cobalt fact "+strings.Repeat("f", 938), "world", []string{"cobalt"}, 800, 3),        // 950 B (>= 30% of 3072)
		}
		got := SelectRecall(entries, "cobalt", "", "", nil, "", budget, nil)
		ids := selectedRawIDs(got)
		if !slices.Contains(ids, "fact-med") || !slices.Contains(ids, "rule-small") {
			t.Fatalf("giant rule starved opposing fact reserve: got %v", ids)
		}
	})

	t.Run("boundary_inputs_and_summary_gate_with_unqualified_tier1", func(t *testing.T) {
		entry := makeRecallEntry("w-1", "cobalt note", "world", []string{"cobalt"}, 700, 1)
		if got := SelectRecall(nil, "cobalt", "", "", nil, "", budget, nil); len(got) != 0 {
			t.Fatalf("empty entries = %v, want nil", got)
		}
		if got := SelectRecall([]RecallEntry{entry}, "cobalt", "", "", nil, "", 0, nil); len(got) != 0 {
			t.Fatalf("zero budget = %v, want nil", got)
		}
		if got := SelectRecall([]RecallEntry{entry}, "cobalt", "", "", nil, "", -10, nil); len(got) != 0 {
			t.Fatalf("negative budget = %v, want nil", got)
		}
		huge := makeRecallEntry("w-huge", "cobalt "+strings.Repeat("x", budget), "world", []string{"cobalt"}, 900, 1)
		if got := SelectRecall([]RecallEntry{huge}, "cobalt", "", "", nil, "", budget, nil); len(got) != 0 {
			t.Fatalf("entry > maxBytes = %v, want nil", got)
		}
		// Project-only query (empty tag) excludes LayerSummary even if tagged with project.
		projSummary := makeRecallEntry("portrait:amber", "amber overview", "persona", []string{"scope:project:amber"}, 990, 1)
		projRule := makeRecallEntry("lr-amber", "amber deploy rule", "workflow", []string{"scope:project:amber"}, 800, 2)
		if got := SelectRecall([]RecallEntry{projSummary, projRule}, "", "amber", "", nil, "", budget, nil); !slices.Equal(selectedRawIDs(got), []string{"lr-amber"}) {
			t.Fatalf("project-only query leaked summary: %v", selectedRawIDs(got))
		}
		// Summary Gate lone-match: when the only non-summary Tier 1 hit fails SNR gate (low rank stopword),
		// a >25% explicit-subject summary still qualifies as lone match.
		summaryBig := makeRecallEntry("portrait:profile", "profile summary "+strings.Repeat("p", 1200), "persona", []string{"profile"}, 990, 1)
		weakFailSNR := makeRecallEntry("w-weak", "generic profile mention", "world", nil, 200, 2) // "profile" is in EntityStopwords & rank < 450
		if got := SelectRecall([]RecallEntry{summaryBig, weakFailSNR}, "profile", "", "", nil, "", budget, nil); !slices.Equal(selectedRawIDs(got), []string{"portrait:profile"}) {
			t.Fatalf("lone summary blocked by unqualified Tier 1: %v", selectedRawIDs(got))
		}
		// Once a Tier 1 entry passes SNR (rank >= 450), >25% summary is capped out.
		weakPassSNR := makeRecallEntry("w-strong-t1", "profile checklist note", "world", nil, 500, 3)
		if got := SelectRecall([]RecallEntry{summaryBig, weakPassSNR}, "profile", "", "", nil, "", budget, nil); !slices.Equal(selectedRawIDs(got), []string{"w-strong-t1"}) {
			t.Fatalf(">25%% summary not capped when qualified Tier 1 exists: %v", selectedRawIDs(got))
		}
	})
}
