package memrecall

import (
	"fmt"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

func setTurnFatigueEnv(t *testing.T, memoryLab, fatigue string) {
	t.Helper()
	t.Setenv(EnvMemoryLab, memoryLab)
	t.Setenv(memorycontrols.EnvRepeatMemoryCooldown, fatigue)
}

func injectFatigueEntry(led *TurnRecallLedger, session, query, cwd, id, text string) bool {
	led.BeginTurnWithContext(session, nil, query, cwd)
	norm := defaultNormText(text)
	injected := false
	led.SelectAndCommit(session, func(delivered func(string, string) bool, commit func(string, string)) {
		if delivered(id, norm) {
			return
		}
		commit(id, norm)
		injected = true
	})
	return injected
}

func TestTurnFatigueEnabledRequiresBothGates(t *testing.T) {
	cases := []struct {
		name      string
		memoryLab string
		fatigue   string
		want      bool
	}{
		{name: "both_unset"},
		{name: "only_memory_lab", memoryLab: "1"},
		{name: "only_fatigue", fatigue: "1"},
		{name: "memory_lab_off", memoryLab: "0", fatigue: "1"},
		{name: "fatigue_off", memoryLab: "1", fatigue: "0"},
		{name: "true_is_not_one", memoryLab: "true", fatigue: "true"},
		{name: "both_on", memoryLab: " 1 ", fatigue: " 1 ", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				if key == EnvMemoryLab {
					return tc.memoryLab
				}
				if key == memorycontrols.EnvRepeatMemoryCooldown {
					return tc.fatigue
				}
				return "unexpected"
			}
			if got := turnFatigueEnabled(getenv); got != tc.want {
				t.Fatalf("turnFatigueEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
	if turnFatigueEnabled(nil) {
		t.Fatal("nil getenv must default to false")
	}
}

func TestTurnFatigueFourIdenticalTurnsThroughRecall(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	var led TurnRecallLedger // The zero value must support cooling too.
	entry := makeRecallEntry(
		"project-fact",
		"Verify the offsite backup checksum",
		"world",
		[]string{ProjectScopePrefix + "alpha"},
		500,
		0,
	)
	wantCounts := []int{1, 0, 0, 1}
	for turn, want := range wantCounts {
		led.BeginTurnWithContext("session-four-turns", nil, "", "/work/alpha")
		got := SelectRecallLegacy(
			[]RecallEntry{entry}, "", "alpha", "Project Alpha",
			&led, "session-four-turns", 4096, defaultNormText,
		)
		if len(got) != want {
			t.Fatalf("turn %d injected %d entries, want %d", turn+1, len(got), want)
		}
	}
}

func TestTurnFatigueSimilarQueryAndNormalizedText(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(4)
	const (
		session = "session-similar"
		id      = "memory-extension:backup"
	)
	turns := []struct {
		query string
		text  string
		want  bool
	}{
		{query: "Show current status", text: "  Verify   BACKUP checksum ", want: true},
		{query: " show   current  status ", text: "verify backup checksum", want: false},
		{query: "Show current status please", text: "verify backup checksum", want: false},
		{query: "Show current status please", text: "verify backup checksum", want: true},
	}
	for i, tc := range turns {
		if got := injectFatigueEntry(led, session, tc.query, "/work/alpha", id, tc.text); got != tc.want {
			t.Fatalf("turn %d injected = %v, want %v", i+1, got, tc.want)
		}
	}
}

func TestTurnFatigueProjectOrQueryChangeResets(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(4)
	const (
		session = "session-context-change"
		id      = "memory-extension:backup"
		text    = "verify backup checksum"
	)
	turns := []struct {
		name  string
		query string
		cwd   string
		want  bool
	}{
		{name: "first", query: "status update", cwd: "/work/alpha", want: true},
		{name: "cooled", query: "status update", cwd: "/work/alpha", want: false},
		{name: "project_changed", query: "status update", cwd: "/work/beta", want: true},
		{name: "new_project_cooled", query: "status update", cwd: "/work/beta", want: false},
		{name: "query_changed", query: "completely different topic", cwd: "/work/beta", want: true},
	}
	for _, tc := range turns {
		t.Run(tc.name, func(t *testing.T) {
			if got := injectFatigueEntry(led, session, tc.query, tc.cwd, id, text); got != tc.want {
				t.Fatalf("injected = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTurnFatigueExplicitSubjectMentionBypasses(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	entry := makeRecallEntry("falcon-rule", "Falcon deployment runbook", "workflow", []string{"Falcon"}, 800, 0)

	t.Run("curated_tag_bypasses_legacy_and_snr", func(t *testing.T) {
		for _, snr := range []bool{false, true} {
			led := NewTurnRecallLedger(4)
			session := fmt.Sprintf("session-explicit-snr-%v", snr)
			for turn := 1; turn <= 3; turn++ {
				led.BeginTurnWithContext(session, nil, "Falcon status", "/work/alpha")
				got := SelectRecallWithMode(
					snr, []RecallEntry{entry}, "Falcon status", "", "",
					led, session, 4096, defaultNormText,
				)
				if len(got) != 1 {
					t.Fatalf("snr=%v turn %d explicit tag mention injected %d entries, want 1", snr, turn, len(got))
				}
			}
		}
	})

	t.Run("entry_id_bypasses_cooling", func(t *testing.T) {
		led := NewTurnRecallLedger(4)
		idOnly := makeRecallEntry("falcon-rule", "Verify the deployment checksum", "workflow", []string{ProjectScopePrefix + "alpha"}, 800, 0)
		for turn := 1; turn <= 3; turn++ {
			led.BeginTurnWithContext("session-explicit-id", nil, "check falcon-rule status", "/work/alpha")
			got := SelectRecallLegacy(
				[]RecallEntry{idOnly}, "", "alpha", "Project Alpha",
				led, "session-explicit-id", 4096, defaultNormText,
			)
			if len(got) != 1 {
				t.Fatalf("turn %d explicit ID mention injected %d entries, want 1", turn, len(got))
			}
		}
	})

	if !explicitTurnFatigueMention("check acme-gateway status", "memory-extension:gw", []string{"example-org/acme-gateway"}) {
		t.Fatal("a high-discriminability curated repo tag must bypass cooling")
	}
	if explicitTurnFatigueMention("Falcon2 status", "memory-extension:falcon-rule", []string{"Falcon"}) {
		t.Fatal("an ASCII subject must match at a whole-word boundary")
	}
	if explicitTurnFatigueMention("status only", "memory-extension:falcon-rule", []string{"Falcon"}) {
		t.Fatal("an unrelated query must not bypass cooling")
	}
	if explicitTurnFatigueMention("deployment status", "memory-extension:falcon-rule", []string{"Falcon"}) {
		t.Fatal("an uncurated body word must not bypass cooling")
	}
}

func TestTurnFatigueCommonEnglishWordsDoNotBypassCooling(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	entry := makeRecallEntry(
		"offsite-backup-check",
		"Verify the offsite backup checksum and report with details for compliance when this or that check will not pass from archive",
		"world",
		[]string{ProjectScopePrefix + "alpha"},
		500,
		0,
	)
	const query = "what is the status for this and with that"
	wantCounts := []int{1, 0, 0, 1}

	for _, snr := range []bool{false, true} {
		t.Run(fmt.Sprintf("recall_snr_%v", snr), func(t *testing.T) {
			led := NewTurnRecallLedger(4)
			session := fmt.Sprintf("session-common-words-%v", snr)
			for turn, want := range wantCounts {
				led.BeginTurnWithContext(session, nil, query, "/work/alpha")
				got := SelectRecallWithMode(
					snr, []RecallEntry{entry}, query, "alpha", "Project Alpha",
					led, session, 4096, defaultNormText,
				)
				if len(got) != want {
					t.Fatalf("turn %d injected %d entries, want %d", turn+1, len(got), want)
				}
			}
		})
	}

	t.Run("ledger_direct_common_words_cool", func(t *testing.T) {
		led := NewTurnRecallLedger(4)
		want := []bool{true, false, false, true}
		for turn, w := range want {
			got := injectFatigueEntry(
				led, "session-direct-common", "what is the status", "/work/alpha",
				"memory-extension:offsite-backup-check",
				"Verify the offsite backup checksum and report with details for compliance",
			)
			if got != w {
				t.Fatalf("turn %d injected = %v, want %v", turn+1, got, w)
			}
		}
	})

	t.Run("function_words_rejected_even_as_subjects", func(t *testing.T) {
		functionWords := []string{
			"the", "and", "for", "with", "this", "that", "from", "have",
			"are", "was", "were", "will", "can", "not", "the status", "org/the",
		}
		fullQuery := "what is the status and for with this that from have are was were will can not"
		for _, word := range functionWords {
			if explicitTurnFatigueMention(fullQuery, "memory-extension:offsite-backup-check", []string{word}) {
				t.Fatalf("function word %q must not bypass cooling", word)
			}
		}
	})
}

func TestTurnFatigueGatesOffPreserveLegacyBehavior(t *testing.T) {
	cases := []struct {
		name      string
		memoryLab string
		fatigue   string
	}{
		{name: "both_unset"},
		{name: "only_memory_lab", memoryLab: "1"},
		{name: "only_fatigue", fatigue: "1"},
		{name: "memory_lab_off", memoryLab: "0", fatigue: "1"},
		{name: "fatigue_off", memoryLab: "1", fatigue: "0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setTurnFatigueEnv(t, tc.memoryLab, tc.fatigue)
			led := NewTurnRecallLedger(4)
			for turn := 1; turn <= 4; turn++ {
				if !injectFatigueEntry(led, "session-legacy", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
					t.Fatalf("turn %d: legacy first recall must remain eligible", turn)
				}
			}
		})
	}
}

func TestTurnFatigueFirstTurnArrivalAndRepeatReduction(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(8)
	const arrivals = 100
	for i := range arrivals {
		session := fmt.Sprintf("session-arrival-%d", i)
		if !injectFatigueEntry(led, session, "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
			t.Fatalf("first arrival failed for session %d", i)
		}
	}

	countInjections := func(enabled bool) int {
		setTurnFatigueEnv(t, "1", map[bool]string{true: "1", false: "0"}[enabled])
		led := NewTurnRecallLedger(4)
		count := 0
		for range 3 {
			if injectFatigueEntry(led, "session-reduction", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
				count++
			}
		}
		return count
	}
	baseline := countInjections(false)
	cooled := countInjections(true)
	if baseline != 3 || cooled != 1 {
		t.Fatalf("three-turn injections: baseline=%d cooled=%d, want 3 and 1", baseline, cooled)
	}
	// Measure duplicate injections inside the two-turn cooling window, excluding
	// each run's first eligible arrival. Two legacy repeats become zero here.
	reduction := float64((baseline-1)-(cooled-1)) / float64(baseline-1)
	if reduction < 0.80 {
		t.Fatalf("cooling-window repeat reduction = %.1f%%, want at least 80%%", reduction*100)
	}
}

func TestTurnFatigueLRUEvictionFailsOpen(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(1)
	if !injectFatigueEntry(led, "session-a", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("session-a first arrival must inject")
	}
	if injectFatigueEntry(led, "session-a", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("session-a second turn must cool down")
	}
	if !injectFatigueEntry(led, "session-b", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("session-b first arrival must inject")
	}
	if !injectFatigueEntry(led, "session-a", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("evicted session-a must fail open")
	}
}

func TestTurnFatigueEntryLRUEvictionFailsOpen(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(2)
	const session = "session-entry-lru"
	led.BeginTurnWithContext(session, nil, "", "/work/alpha")
	led.SelectAndCommit(session, func(_ func(string, string) bool, commit func(string, string)) {
		for i := range turnFatigueMaxEntries + 1 {
			id := fmt.Sprintf("memory-extension:entry-%02d", i)
			commit(id, fmt.Sprintf("body-%02d", i))
		}
	})
	led.BeginTurnWithContext(session, nil, "", "/work/alpha")
	injected := make(map[string]bool)
	led.SelectAndCommit(session, func(delivered func(string, string) bool, commit func(string, string)) {
		for _, i := range []int{0, turnFatigueMaxEntries} {
			id := fmt.Sprintf("memory-extension:entry-%02d", i)
			norm := fmt.Sprintf("body-%02d", i)
			if !delivered(id, norm) {
				injected[id] = true
				commit(id, norm)
			}
		}
	})
	if !injected["memory-extension:entry-00"] {
		t.Fatal("the evicted oldest entry must fail open")
	}
	if injected[fmt.Sprintf("memory-extension:entry-%02d", turnFatigueMaxEntries)] {
		t.Fatal("the newest retained entry must still cool down")
	}
}

func TestTurnFatigueConcurrent1000BeginTurnRace(t *testing.T) {
	setTurnFatigueEnv(t, "1", "1")
	led := NewTurnRecallLedger(4)
	const workers = 1000
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			led.BeginTurnWithContext("session-race-1000", nil, "concurrent status", "/work/race")
			id := fmt.Sprintf("memory-extension:race-%04d", i)
			led.SelectAndCommit("session-race-1000", func(delivered func(string, string) bool, commit func(string, string)) {
				if !delivered(id, "concurrent body") {
					commit(id, "concurrent body")
				}
			})
		}()
	}
	close(start)
	wg.Wait()
	if got := led.SessionGen("session-race-1000"); got != workers {
		t.Fatalf("SessionGen = %d, want %d", got, workers)
	}
	if got := led.SessionCount(); got != 1 {
		t.Fatalf("SessionCount = %d, want 1", got)
	}
}
