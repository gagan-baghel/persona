package triage_test

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

// longLines are 20 lines of a Persona conversation, each at the most text a line shows and with two long reply items
// after it: together over triage.InputMax, each half under it (#28875). short makes them one word each, no reply.
func longLines(short bool) ([]db.OwnerUtteranceRow, map[string][2][]db.SearchItemRow) {
	text, reply := strings.Repeat("话", 1500), strings.Repeat("答", 800)
	if short {
		text, reply = "好", ""
	}
	var lines []db.OwnerUtteranceRow
	turns := map[string][2][]db.SearchItemRow{}
	for i := range 20 {
		item := "item-" + strconv.Itoa(i+1)
		lines = append(lines, db.OwnerUtteranceRow{ID: int64(i + 1), At: day.Add(time.Duration(i) * time.Minute), Channel: db.UtteranceChannelPersona,
			MachineID: "mac-1", SessionID: "chat-1", ItemID: item, Text: text, Source: db.UtteranceSourceOwnerApp,
			Evidence: []byte(`{"rule":"` + chat + `"}`), ConversationTitle: "Example conversation"})
		if reply != "" {
			turns[item] = [2][]db.SearchItemRow{nil, {{Role: "assistant", Body: reply}, {Role: "assistant", Body: reply}}}
		}
	}
	return lines, turns
}

// notTasks answers every line of a batch not a task.
func notTasks(in prompts.OwnerWordsTriageInput) string {
	var out []string
	for _, l := range in.Lines {
		out = append(out, `{"id":"`+l.ID+`","decision":"not_task","reason":"Small talk."}`)
	}
	return rows(out...)
}

// A batch whose input would be over the bound is sorted in halves, the earlier lines first, each call under the bound
// and every line in exactly one of them; a batch under it is still one call (#28875).
func TestABatchOverTheInputBoundIsSortedInHalves(t *testing.T) {
	for _, short := range []bool{true, false} {
		model, client := newModel(t, notTasks)
		lines, turns := longLines(short)
		st := dryStore()
		st.Turns = turns
		var out bytes.Buffer
		if err := triage.DryRun(t.Context(), st, client, i18n.En, lines, &out, false, 1); err != nil {
			t.Fatal(err)
		}
		calls := model.calls()
		if want := map[bool]int{true: 1, false: 2}[short]; len(calls) != want {
			t.Fatalf("short %v: %d calls, want %d", short, len(calls), want)
		}
		seen := map[string]int{}
		var order []string
		for _, c := range calls {
			if len(c.raw) > triage.InputMax {
				t.Errorf("short %v: a call of %d bytes, over %d", short, len(c.raw), triage.InputMax)
			}
			for _, l := range c.in.Lines {
				seen[l.ID]++
				order = append(order, l.ID)
			}
		}
		if len(seen) != 20 || len(order) != 20 || order[0] != "m1" || order[19] != "m20" {
			t.Fatalf("short %v: lines across the calls %v", short, order)
		}
		if !strings.Contains(out.String(), "attached  opened  not a task  not sure  of those, answer did not hold  left unsorted\n0         0       20") {
			t.Errorf("short %v: the counts:\n%s", short, out.String())
		}
	}
}

// A half whose call fails leaves its lines pending and says how many: the half sorted before it stays sorted.
func TestAFailedHalfLeavesOnlyItsLinesUnsorted(t *testing.T) {
	var model *fakeModel
	model, client := newModel(t, func(in prompts.OwnerWordsTriageInput) string {
		model.mu.Lock()
		model.failing = true // every call after this first one fails
		model.mu.Unlock()
		return notTasks(in)
	})
	lines, turns := longLines(false)
	st := dryStore()
	st.Turns = turns
	var out bytes.Buffer
	if err := triage.DryRun(t.Context(), st, client, i18n.En, lines, &out, false, 1); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"batch 1: the model call failed, 10 of its lines left unsorted",
		"attached  opened  not a task  not sure  of those, answer did not hold  left unsorted\n0         0       10          0         0                              10",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the output lacks %q:\n%s", want, text)
		}
	}
}
