package decisionformat

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func dfOpt(label, leads string) assistantwire.TodoDecisionOption {
	return assistantwire.TodoDecisionOption{Label: label, LeadsTo: leads}
}

func dfNoMidWordCut(t *testing.T, label, text, source string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		idx := strings.Index(line, "…")
		if idx < 0 {
			continue
		}
		runes := []rune(line[:idx])
		end := len(runes)
		start := end
		for start > 0 && IsTokenRune(runes[start-1]) {
			start--
		}
		if start == end {
			continue
		}
		if tok := string(runes[start:end]); !strings.Contains(source, tok) {
			t.Errorf("%s appears mid-word truncated at %q in line %q", label, tok+"…", line)
		}
	}
}

// TestFitOptionsBudgets covers water-filling, the readability floor, legacy leads_to capping and the 10-option stress input.
func TestFitOptionsBudgets(t *testing.T) {
	shortLeads := "Stays paused."
	longLeads1 := "Activates daily 13:17 cluster-b schedule and notifies reviewers on service-alpha."
	longLeads2 := "Runs shadow verification on cluster-b staging tables before promoting changes."
	opts := []assistantwire.TodoDecisionOption{dfOpt("Enable all", longLeads1), dfOpt("Shadow run", longLeads2), dfOpt("Hold", shortLeads)}
	block, trimmed := FitOptions(i18n.En, opts, "Enable all", 190)
	if !trimmed || utf8.RuneCountInString(block) > 190 {
		t.Fatalf("190-rune budget: trimmed=%v block=%q", trimmed, block)
	}
	if !strings.Contains(block, "3. Hold: "+shortLeads) {
		t.Errorf("short option should remain intact via water-filling:\n%s", block)
	}
	lines := strings.Split(block, "\n")
	if len(lines) != 3 || utf8.RuneCountInString(lines[0]) < 60 || utf8.RuneCountInString(lines[1]) < 50 {
		t.Errorf("longer options starved instead of water-filling:\n%s", block)
	}

	opts = []assistantwire.TodoDecisionOption{
		dfOpt("Option Alpha full descriptive label", "Long consequence explaining what choosing option alpha triggers on cluster-b."),
		dfOpt("Option Beta full descriptive label", "Long consequence explaining what choosing option beta triggers on cluster-b."),
		dfOpt("Option Gamma full descriptive label", "Long consequence explaining what choosing option gamma triggers on cluster-b."),
	}
	if block, trimmed = FitOptions(i18n.En, opts, opts[0].Label, 165); !trimmed || utf8.RuneCountInString(block) > 165 || strings.Contains(block, "Long con") {
		t.Fatalf("readability floor: trimmed=%v block=%q", trimmed, block)
	}

	legacyLong := "Starts the automated daily 13:17 schedule across cluster-b shards, notifies service-alpha reviewers, and opens the post-cutover verification audit checklist."
	opts = []assistantwire.TodoDecisionOption{dfOpt("Approve", legacyLong), dfOpt("Hold", "Stays paused.")}
	if block, trimmed = FitOptions(i18n.En, opts, "Approve", CardOptionsMaxRunes); !trimmed || strings.Contains(block, "post-cutover verification audit checklist") {
		t.Fatalf("legacy cap: trimmed=%v block=%q", trimmed, block)
	}
	dfNoMidWordCut(t, "legacy leads_to", block, legacyLong)

	stress := make([]assistantwire.TodoDecisionOption, 10)
	for i := range stress {
		stress[i] = dfOpt("Rollout strategy variant for regional cluster deployment path", "Applies the chosen rollout schedule and verification hooks across service-alpha.")
	}
	block, trimmed = FitOptions(i18n.En, stress, stress[0].Label, CardOptionsMaxRunes)
	if !trimmed || utf8.RuneCountInString(block) > CardOptionsMaxRunes {
		t.Fatalf("10-option stress: trimmed=%v len=%d", trimmed, utf8.RuneCountInString(block))
	}
	dfNoMidWordCut(t, "10-option stress", block, stress[0].Label+" "+stress[0].LeadsTo)

	if block, trimmed = FitOptions(i18n.En, nil, "", 0); block != "" || trimmed {
		t.Fatalf("empty = (%q, %v)", block, trimmed)
	}
	if block, trimmed = FitOptions(i18n.En, []assistantwire.TodoDecisionOption{dfOpt("Approve", "Ships.")}, "Approve", 0); block != "" || !trimmed {
		t.Fatalf("budget=0 = (%q, %v)", block, trimmed)
	}
}

func dfCountFences(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			n++
		}
	}
	return n
}

func TestClipMultilineWordSafeEnforcesBudget(t *testing.T) {
	input := "Intro summary.\n```json\n{\"cluster\": \"cluster-b\"}\n{\"rows\": 1516}\n{\"status\": \"verified_green\"}\n```"
	for maxRunes := 35; maxRunes <= 75; maxRunes++ {
		got := ClipMultilineWordSafe(input, maxRunes)
		if n := utf8.RuneCountInString(got); n > maxRunes {
			t.Fatalf("maxRunes=%d: ClipMultilineWordSafe returned %d runes (> %d):\n%q", maxRunes, n, maxRunes, got)
		}
		if dfCountFences(got)%2 != 0 {
			t.Fatalf("maxRunes=%d: unclosed fence:\n%q", maxRunes, got)
		}
	}
}

func TestSplitPrefixMatchesFullSentence(t *testing.T) {
	fullSentence := "Should we proceed with activating the Region-B automated nightly pipeline on cluster-b for service-alpha?"
	head, overflow := Split(fullSentence, 60)
	if head == "" || !strings.HasPrefix(fullSentence, strings.TrimSuffix(head, "…")) {
		t.Fatalf("Split head = %q, not a prefix of the sentence", head)
	}
	if got := FullQuestion(head, head, overflow+"\n\nExtra metrics: 100% green."); got != fullSentence+"\n\nExtra metrics: 100% green." {
		t.Fatalf("FullQuestion = %q, want full sentence plus the extra detail", got)
	}
}
