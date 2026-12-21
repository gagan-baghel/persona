package memorydream

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type preferenceEvidenceTestHost struct {
	page           Page
	snapshot       Snapshot
	legacyBody     string
	recorded       preferenceEvidenceResult
	legacyInputs   []string
	evidenceInputs []string
	changes        []Change
}

func (h *preferenceEvidenceTestHost) Recent(context.Context, string, string) (Page, error) {
	return h.page, nil
}

func (h *preferenceEvidenceTestHost) Memory(context.Context, string, string) (Snapshot, error) {
	return h.snapshot, nil
}

func (h *preferenceEvidenceTestHost) Generate(_ context.Context, input string) (string, error) {
	h.legacyInputs = append(h.legacyInputs, input)
	return h.legacyBody, nil
}

func (h *preferenceEvidenceTestHost) GenerateEvidence(_ context.Context, input string) (preferenceEvidenceResult, error) {
	h.evidenceInputs = append(h.evidenceInputs, input)
	return h.recorded, nil
}

func (*preferenceEvidenceTestHost) CanWrite(context.Context, string, string) bool { return true }

func (h *preferenceEvidenceTestHost) Apply(_ context.Context, _ Run, change Change, _ bool) (WriteState, error) {
	h.changes = append(h.changes, change)
	return Applied, nil
}

func (*preferenceEvidenceTestHost) Message(item proto.Item) (string, bool) {
	return preferenceMessage(item)
}
func (*preferenceEvidenceTestHost) Nonce() string      { return "fixed" }
func (*preferenceEvidenceTestHost) Log(string, ...any) {}

func newPreferenceEvidenceHost(items ...proto.Item) *preferenceEvidenceTestHost {
	note := "# Current"
	return &preferenceEvidenceTestHost{
		page: Page{History: "history", Items: items},
		snapshot: Snapshot{
			Note: &note, Body: "- Existing", Index: "index", Transactional: true, Revision: "revision",
		},
	}
}

func preferenceOwnerMessage(seq int, id, text string) proto.Item {
	return proto.Item{Seq: seq, ID: id, Role: "user", Kind: proto.KindText, Text: text}
}

func runPreferenceEvidenceFixture(t *testing.T, h *preferenceEvidenceTestHost, memoryLab, evidence string) preferencesTestStore {
	t.Helper()
	t.Setenv("PERSONA_MEMORYLAB", memoryLab)
	t.Setenv("PERSONA_MEMORYLAB_PREFERENCE_EVIDENCE", evidence)
	store := make(preferencesTestStore)
	preferencesWithEvidenceGate(store, h).Run(t.Context(), "server", "main", "workspace", "default")
	return store
}

func requirePreferenceNoChange(t *testing.T, store preferencesTestStore) {
	t.Helper()
	status, err := At(store).Status(t.Context(), true, "", time.Now())
	if err != nil || status.Last == nil || status.Last.State != dreamNoChange {
		t.Fatalf("last run = %+v, err = %v; want no-change", status.Last, err)
	}
}

func TestPreferenceEvidenceRequiresBothGates(t *testing.T) {
	for _, tc := range []struct {
		name, memoryLab, evidence string
		want                      bool
	}{
		{"default", "", "", false},
		{"memory lab only", "1", "", false},
		{"evidence only", "", "1", false},
		{"non-boolean values", "true", "true", false},
		{"both enabled", "1", "1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PERSONA_MEMORYLAB", tc.memoryLab)
			t.Setenv("PERSONA_MEMORYLAB_PREFERENCE_EVIDENCE", tc.evidence)
			if got := preferencesWithEvidenceGate(nil, nil).evidence; got != tc.want {
				t.Fatalf("evidence path enabled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPreferenceEvidenceRejectsClaimsWithoutExactSourceEvidence(t *testing.T) {
	const original = "Every morning, I prefer tea. Please use loose leaf."
	validQuote := preferenceEvidenceQuote{MessageID: "m1", Quote: "I prefer tea."}
	for _, tc := range []struct {
		name  string
		claim preferenceEvidenceClaim
	}{
		{
			name: "fabricated message ID",
			claim: preferenceEvidenceClaim{Preference: "- I prefer tea.", SourceMessageIDs: []string{"invented"},
				Evidence: []preferenceEvidenceQuote{{MessageID: "invented", Quote: "I prefer tea."}}},
		},
		{
			name: "non-verbatim quote",
			claim: preferenceEvidenceClaim{Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
				Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer tea, please."}}},
		},
		{
			name: "one listed source lacks evidence",
			claim: preferenceEvidenceClaim{Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1", "m2"},
				Evidence: []preferenceEvidenceQuote{validQuote}},
		},
		{
			name: "evidence is not tied to a listed source",
			claim: preferenceEvidenceClaim{Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
				Evidence: []preferenceEvidenceQuote{{MessageID: "m2", Quote: "I prefer short answers."}}},
		},
		{
			name: "empty quote",
			claim: preferenceEvidenceClaim{Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
				Evidence: []preferenceEvidenceQuote{{MessageID: "m1"}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPreferenceEvidenceHost(
				preferenceOwnerMessage(1, "m1", original),
				preferenceOwnerMessage(2, "m2", "I prefer short answers."),
			)
			h.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{tc.claim}}
			store := runPreferenceEvidenceFixture(t, h, "1", "1")
			if len(h.changes) != 0 || len(h.evidenceInputs) != 1 || len(h.legacyInputs) != 0 {
				t.Fatalf("writes=%d, evidence calls=%d, legacy calls=%d", len(h.changes), len(h.evidenceInputs), len(h.legacyInputs))
			}
			if got := readPreferenceProgress(t, store).Seq; got != 2 {
				t.Fatalf("checkpoint = %d, want 2", got)
			}
			requirePreferenceNoChange(t, store)
		})
	}
}

func TestPreferenceEvidenceKeepsOnlyValidClaimsFromRecordedResponse(t *testing.T) {
	h := newPreferenceEvidenceHost(
		preferenceOwnerMessage(1, "m1", "Every morning, I prefer tea. Please use loose leaf."),
		preferenceOwnerMessage(2, "m2", "I prefer short answers."),
	)
	h.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{
		{Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
			Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer tea."}}},
		{Preference: "- I prefer coffee.", SourceMessageIDs: []string{"invented"},
			Evidence: []preferenceEvidenceQuote{{MessageID: "invented", Quote: "I prefer coffee."}}},
		{Preference: "- I prefer short answers.", SourceMessageIDs: []string{"m2"},
			Evidence: []preferenceEvidenceQuote{{MessageID: "m2", Quote: "I prefer concise answers."}}},
	}}
	runPreferenceEvidenceFixture(t, h, "1", "1")
	if len(h.changes) != 1 || len(h.evidenceInputs) != 1 || len(h.legacyInputs) != 0 {
		t.Fatalf("writes=%d, evidence calls=%d, legacy calls=%d", len(h.changes), len(h.evidenceInputs), len(h.legacyInputs))
	}
	change := h.changes[0]
	if change.After != "- Existing\n- I prefer tea." {
		t.Fatalf("written body = %q", change.After)
	}
	wantSources := conversationSources(target{machine: "server", session: "main", assistant: "default"}, []string{"m1"})
	if !reflect.DeepEqual(change.Sources, wantSources) {
		t.Fatalf("sources = %+v, want %+v", change.Sources, wantSources)
	}
	wantInput := `{"current_note":"# Current","memory_index":"index","user_messages":[{"message_id":"m1","text":"Every morning, I prefer tea. Please use loose leaf."},{"message_id":"m2","text":"I prefer short answers."}]}`
	if h.evidenceInputs[0] != wantInput {
		t.Fatalf("model input = %s, want %s", h.evidenceInputs[0], wantInput)
	}
}

func TestPreferenceEvidenceFailsClosedForLegacyMessagesWithoutIDs(t *testing.T) {
	h := newPreferenceEvidenceHost(preferenceOwnerMessage(1, "", "I prefer tea."))
	h.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{{
		Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
		Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer tea."}},
	}}}
	store := runPreferenceEvidenceFixture(t, h, "1", "1")
	if len(h.changes) != 0 || len(h.evidenceInputs) != 0 || len(h.legacyInputs) != 0 {
		t.Fatalf("writes=%d, evidence calls=%d, legacy calls=%d", len(h.changes), len(h.evidenceInputs), len(h.legacyInputs))
	}
	if got := readPreferenceProgress(t, store).Seq; got != 1 {
		t.Fatalf("checkpoint = %d, want 1", got)
	}
	requirePreferenceNoChange(t, store)
}

func TestPreferenceEvidenceCanReplaceAnExplicitlyContradictedLine(t *testing.T) {
	h := newPreferenceEvidenceHost(preferenceOwnerMessage(1, "m1", "I no longer want the existing choice; I prefer coffee."))
	h.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{{
		Preference: "- I prefer coffee.", Replaces: "- Existing", SourceMessageIDs: []string{"m1"},
		Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer coffee."}},
	}}}
	runPreferenceEvidenceFixture(t, h, "1", "1")
	if len(h.changes) != 1 || h.changes[0].After != "- I prefer coffee." {
		t.Fatalf("changes = %+v", h.changes)
	}
}

func TestPreferenceEvidenceGateOffPreservesLegacyInputAndWrite(t *testing.T) {
	for _, tc := range []struct{ name, memoryLab, evidence string }{
		{"default", "", ""},
		{"memory lab only", "1", ""},
		{"evidence only", "", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPreferenceEvidenceHost(preferenceOwnerMessage(1, "m1", "I prefer tea."))
			h.legacyBody = "- I prefer tea."
			h.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{{
				Preference: "- I prefer coffee.", SourceMessageIDs: []string{"m1"},
				Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer tea."}},
			}}}
			runPreferenceEvidenceFixture(t, h, tc.memoryLab, tc.evidence)
			wantInput := `{"current_note":"# Current","memory_index":"index","user_messages":["I prefer tea."]}`
			if len(h.legacyInputs) != 1 || h.legacyInputs[0] != wantInput || len(h.evidenceInputs) != 0 {
				t.Fatalf("legacy inputs = %q, evidence inputs = %q", h.legacyInputs, h.evidenceInputs)
			}
			if len(h.changes) != 1 || h.changes[0].Before != "- Existing" || h.changes[0].After != h.legacyBody {
				t.Fatalf("changes = %+v", h.changes)
			}
		})
	}
}

type recordedPreferenceJSONModel struct {
	response         string
	system, input    string
	maxTokens, calls int
}

func (m *recordedPreferenceJSONModel) JSONMax(_ context.Context, system, input string, maxTokens int, out any) error {
	m.system, m.input, m.maxTokens = system, input, maxTokens
	m.calls++
	return json.Unmarshal([]byte(m.response), out)
}

func TestMemoryDreamGenerationReplaysRecordedJSONWithFixedParameters(t *testing.T) {
	legacy := &recordedPreferenceJSONModel{response: `{"body":"- I prefer tea."}`}
	body, err := generateMemoryDream(t.Context(), legacy, "legacy input")
	if err != nil || body != "- I prefer tea." || legacy.calls != 1 {
		t.Fatalf("body=%q, calls=%d, err=%v", body, legacy.calls, err)
	}
	if legacy.system != prompts.RenderMemoryDream() || legacy.input != "legacy input" || legacy.maxTokens != 1800 {
		t.Fatalf("legacy prompt=%q, input=%q, max tokens=%d", legacy.system, legacy.input, legacy.maxTokens)
	}

	evidence := &recordedPreferenceJSONModel{response: `{"claims":[{"preference":"- I prefer tea.","source_message_ids":["m1"],"evidence":[{"message_id":"m1","quote":"I prefer tea."}]}]}`}
	result, err := generatePreferenceEvidence(t.Context(), evidence, "evidence input")
	if err != nil || evidence.calls != 1 || len(result.Claims) != 1 || result.Claims[0].Preference != "- I prefer tea." {
		t.Fatalf("result=%+v, calls=%d, err=%v", result, evidence.calls, err)
	}
	if evidence.system != prompts.RenderMemoryDreamEvidence() || evidence.input != "evidence input" || evidence.maxTokens != 1800 {
		t.Fatalf("evidence prompt=%q, input=%q, max tokens=%d", evidence.system, evidence.input, evidence.maxTokens)
	}
}

func TestMemoryDreamEvidencePromptRequiresVerbatimSourceEvidence(t *testing.T) {
	prompt := prompts.RenderMemoryDreamEvidence()
	for _, want := range []string{`"source_message_ids"`, `"message_id"`, `"quote"`, "verbatim substring", "original whitespace and punctuation"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt does not contain %q", want)
		}
	}
	if prompt == prompts.RenderMemoryDream() || strings.HasSuffix(prompt, "\n") {
		t.Fatal("evidence prompt must be independent and trim its file's final newline")
	}
}
