package testkit

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// WritePromptSizeBaseline updates the snapshot when the measured sizes meet the ratchet.
func WritePromptSizeBaseline(t testing.TB, path string, baseline, current map[string]int) {
	t.Helper()
	verdict := DecidePromptSizeUpdate(baseline, current)
	if !verdict.Accept {
		for _, r := range verdict.Raised {
			t.Errorf("%s grew from %d to %d bytes", r.Key, r.From, r.To)
		}
		t.Fatalf("not rewriting %s: the total went from %d to %d bytes, or a %s* entry grew; both only go down",
			path, verdict.BaselineTotal, verdict.CurrentTotal, "fixed_prefix.")
	}
	for _, r := range verdict.Raised {
		t.Logf("raised %s from %d to %d bytes (moved text; total went from %d to %d)",
			r.Key, r.From, r.To, verdict.BaselineTotal, verdict.CurrentTotal)
	}
	added, removed, lowered := 0, 0, 0
	for key, to := range current {
		switch from, ok := baseline[key]; {
		case !ok:
			added++
			t.Logf("added %s at %d bytes", key, to)
		case to < from:
			lowered++
			t.Logf("lowered %s from %d to %d bytes", key, from, to)
		}
	}
	for key := range baseline {
		if _, ok := current[key]; !ok {
			removed++
			t.Logf("removed %s", key)
		}
	}
	out, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("rewrote %s: %d entries (%d added, %d removed, %d lowered, %d raised by a move), total %d -> %d bytes; read the diff before committing it",
		path, len(current), added, removed, lowered, len(verdict.Raised), verdict.BaselineTotal, verdict.CurrentTotal)
}

// PromptSizeChange is one baseline entry that grew, with its old and new size in bytes.
type PromptSizeChange struct {
	Key      string
	From, To int
}

// PromptSizeVerdict is whether the baseline may be rewritten for the measured sizes, with the entries that grew
// and the two totals the decision was made on.
type PromptSizeVerdict struct {
	Accept                      bool
	Raised                      []PromptSizeChange
	BaselineTotal, CurrentTotal int
}

// DecidePromptSizeUpdate reports whether the baseline may be rewritten for the measured sizes: yes when the total
// does not grow, so text can move between entries (one rises while others fall by more, as when a rule leaves the
// supervision events for the shared instructions), no when the total grows. The totals are the sums over the whole
// maps less the fixed prefixes (sums of the other entries), so a new entry counts against the baseline and a removed
// one stops counting. A fixed prefix that grows is refused whatever the total: it only goes down.
func DecidePromptSizeUpdate(baseline, current map[string]int) PromptSizeVerdict {
	verdict := PromptSizeVerdict{Accept: true}
	for key, size := range baseline {
		if !strings.HasPrefix(key, "fixed_prefix.") {
			verdict.BaselineTotal += size
		}
	}
	for key, size := range current {
		if !strings.HasPrefix(key, "fixed_prefix.") {
			verdict.CurrentTotal += size
		}
	}
	for key, from := range baseline {
		if to, ok := current[key]; ok && to > from {
			verdict.Raised = append(verdict.Raised, PromptSizeChange{Key: key, From: from, To: to})
			if strings.HasPrefix(key, "fixed_prefix.") {
				verdict.Accept = false
			}
		}
	}
	sort.Slice(verdict.Raised, func(i, j int) bool { return verdict.Raised[i].Key < verdict.Raised[j].Key })
	verdict.Accept = verdict.Accept && verdict.CurrentTotal <= verdict.BaselineTotal
	return verdict
}
