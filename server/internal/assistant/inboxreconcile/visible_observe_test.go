package inboxreconcile

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func captureInboxObserveLogs(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var logs []string
	inboxObserveMu.Lock()
	prev := inboxObserveLogf
	inboxObserveLogf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	inboxObserveMu.Unlock()
	t.Cleanup(func() {
		inboxObserveMu.Lock()
		inboxObserveLogf = prev
		inboxObserveMu.Unlock()
	})
	return &logs
}

func TestObserveSuggestDraftAndLiveCheckSuggestCore(t *testing.T) {
	t.Run("reply kind observes text and changes[].value with connector options", func(t *testing.T) {
		changes := []byte(`[{"field":"status","value":"Linked MR !258 and ch_9f8e7d6c"}]`)
		res := ObserveSuggestDraft("reply", "Cluster 501410382 recovered.", changes, visiblewrite.WithHandlePrefixes([]string{"ch_"}))
		if !res.Checked() || !res.HasFindings() {
			t.Fatalf("expected findings, got checked=%v obs=%+v", res.Checked(), res.Observations())
		}
		obs := res.Observations()
		if len(obs) != 3 ||
			obs[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
			obs[1].Code != proto.VoiceLintObservationCodeBAREMRREF ||
			obs[2].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
			t.Fatalf("unexpected observations: %+v", obs)
		}
	})

	t.Run("wrapped changes object and malformed JSON fail open", func(t *testing.T) {
		wrapped := []byte(`{"changes":[{"value":"Deploy 15528421"}]}`)
		res := ObserveSuggestDraft("reply", "Looks good.", wrapped)
		if !res.Checked() || len(res.Observations()) != 1 ||
			res.Observations()[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("wrapped changes observations = %+v", res.Observations())
		}

		bad := ObserveSuggestDraft("reply", "Task 305132802 ready.", []byte(`{not-json`))
		if !bad.Checked() || len(bad.Observations()) != 1 ||
			bad.Observations()[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID {
			t.Fatalf("malformed changesJSON must fail open and still observe text: %+v", bad.Observations())
		}
	})

	t.Run("non-reply kinds skip visible write boundary", func(t *testing.T) {
		for _, kind := range []string{"", "agent", "handoff", "conclusion", "todo"} {
			if res := ObserveSuggestDraft(kind, "Cluster 501410382", nil); res.Checked() {
				t.Fatalf("kind %q must not cross human-external boundary: %+v", kind, res)
			}
		}
	})

	t.Run("CheckSuggestCore live path observes validated reply drafts anonymously", func(t *testing.T) {
		logs := captureInboxObserveLogs(t)

		// 1. Validated reply with bare labeled entity ID emits strictly anonymous observation log.
		_, _, _, _, _, _, _, _, _, _, err := CheckSuggestCore(
			"reply", "Cluster 501410382 recovered.", "", "", "", "", "", "", "", "",
			false, false, false, false, false, false, false, "", "", nil, nil,
		)
		if err != nil {
			t.Fatalf("valid reply unexpectedly failed: %v", err)
		}
		if len(*logs) != 1 {
			t.Fatalf("expected 1 anonymous log, got %d: %v", len(*logs), *logs)
		}
		if !strings.Contains((*logs)[0], "surface=inbox_suggest") ||
			!strings.Contains((*logs)[0], "BARE_LABELED_ENTITY_ID:1") {
			t.Fatalf("unexpected live inbox_suggest log: %s", (*logs)[0])
		}
		for _, forbidden := range []string{"501410382", "Cluster", "recovered"} {
			if strings.Contains((*logs)[0], forbidden) {
				t.Fatalf("inbox_suggest log leaked raw prose/ID %q: %s", forbidden, (*logs)[0])
			}
		}

		// 2. Clean reply emits no log.
		if _, _, _, _, _, _, _, _, _, _, err := CheckSuggestCore(
			"reply", "Got it, thanks!", "", "", "", "", "", "", "", "",
			false, false, false, false, false, false, false, "", "", nil, nil,
		); err != nil {
			t.Fatalf("clean reply failed: %v", err)
		}
		if len(*logs) != 1 {
			t.Fatalf("clean reply must emit no log, got %v", *logs)
		}

		// 3. Non-reply kinds (conclusion/todo/agent) emit no log even when text carries IDs.
		if _, _, _, _, _, _, _, _, _, _, err := CheckSuggestCore(
			"conclusion", "Cluster 501410382 closed.", "done", "", "", "", "", "", "", "",
			false, false, false, false, false, false, false, "", "", nil, nil,
		); err != nil {
			t.Fatalf("conclusion failed: %v", err)
		}
		if len(*logs) != 1 {
			t.Fatalf("non-reply kind must emit no log, got %v", *logs)
		}

		// 4. Failed validation (placeholder found) emits no log.
		if _, _, _, _, _, _, _, _, _, _, err := CheckSuggestCore(
			"reply", "Cluster 501410382 [TBD]", "", "", "", "", "", "", "", "",
			false, false, false, false, false, false, false, "", "", nil,
			func(s string) string { return "[TBD]" },
		); err == nil {
			t.Fatal("expected placeholder validation error")
		}
		if len(*logs) != 1 {
			t.Fatalf("rejected reply draft must emit no log, got %v", *logs)
		}
	})
}
