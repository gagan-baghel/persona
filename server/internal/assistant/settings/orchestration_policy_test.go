package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOrchestrationPolicyHelpers(t *testing.T) {
	for _, valid := range []string{OrchestrationGuided, OrchestrationAutonomous} {
		if !ValidOrchestrationPolicy(valid) || NormalizeOrchestrationPolicy(valid) != valid {
			t.Fatalf("%q: valid %v, normalized %q", valid, ValidOrchestrationPolicy(valid), NormalizeOrchestrationPolicy(valid))
		}
	}
	// The retired model_led, in any case or spacing, is still accepted on write and is guided.
	for _, legacy := range []string{"model_led", "MODEL_LED", " model_led ", "Model_Led", "\tmodel_led\n"} {
		if !ValidOrchestrationPolicy(legacy) || !IsLegacyModelLed(legacy) || NormalizeOrchestrationPolicy(legacy) != OrchestrationGuided ||
			UsesModelLedOrchestration(legacy) || IsAutonomousOrchestration(legacy) {
			t.Fatalf("legacy %q is not accepted as guided", legacy)
		}
	}
	for _, invalid := range []string{"", "unknown", "AUTONOMOUS", " autonomous", "balanced", "model-led", "modelled"} {
		if ValidOrchestrationPolicy(invalid) || IsLegacyModelLed(invalid) {
			t.Fatalf("ValidOrchestrationPolicy(%q) = true, want false", invalid)
		}
		if got := NormalizeOrchestrationPolicy(invalid); got != OrchestrationGuided {
			t.Fatalf("NormalizeOrchestrationPolicy(%q) = %q, want guided", invalid, got)
		}
	}
	// The Model-Led principles the retired tier introduced are autonomous's alone now.
	if UsesModelLedOrchestration("") || UsesModelLedOrchestration(OrchestrationGuided) || UsesModelLedOrchestration("unknown") {
		t.Fatal("guided/empty/unknown must not enable model_led orchestration")
	}
	if !UsesModelLedOrchestration(OrchestrationAutonomous) || !IsAutonomousOrchestration(OrchestrationAutonomous) {
		t.Fatal("autonomous must inherit Model-Led orchestration")
	}
	if IsAutonomousOrchestration(OrchestrationGuided) || IsAutonomousOrchestration("") {
		t.Fatal("only autonomous should report IsAutonomousOrchestration=true")
	}
}

// The one-time migration's matrix: only a stored model_led (any variant) becomes guided, every other field keeps its
// bytes, and a second run changes nothing.
func TestRetireModelLedPolicyMatrix(t *testing.T) {
	const others = `"wake_on":"whatsapp","autopull_idle_directions":true,"autopull_replenish_idle_directions":true,` +
		`"prompt_runtime_slim":false,"prompt_context_dedup":null,"prompt_worker_slim":true,"notes":"x \u003c y","unknown_future":{"a":[1,2]}`
	for _, tc := range []struct {
		name, policy string // policy is the stored JSON value; "" is no key
		changed      bool
	}{
		{"model_led", `"model_led"`, true},
		{"upper", `"MODEL_LED"`, true},
		{"spaced", `" Model_Led "`, true},
		{"guided", `"guided"`, false},
		{"autonomous", `"autonomous"`, false},
		{"empty string", `""`, false},
		{"absent", "", false},
		{"null", `null`, false},
		{"unknown", `"balanced"`, false},
		{"not a string", `7`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "{" + others
			if tc.policy != "" {
				doc += `,"orchestration_policy":` + tc.policy
			}
			doc += "}"
			var stored map[string]json.RawMessage
			if err := json.Unmarshal([]byte(doc), &stored); err != nil {
				t.Fatal(err)
			}
			before := map[string]string{}
			for k, v := range stored {
				before[k] = string(v)
			}
			if got := RetireModelLedPolicy(stored); got != tc.changed {
				t.Fatalf("changed = %v, want %v", got, tc.changed)
			}
			for k, v := range before {
				want := v
				if k == "orchestration_policy" && tc.changed {
					want = `"guided"`
				}
				if string(stored[k]) != want {
					t.Fatalf("%s = %s, want %s", k, stored[k], want)
				}
			}
			if len(stored) != len(before) {
				t.Fatalf("keys changed: %d -> %d", len(before), len(stored))
			}
			if RetireModelLedPolicy(stored) {
				t.Fatal("a second run changed the settings again")
			}
		})
	}
	if RetireModelLedPolicy(nil) {
		t.Fatal("no settings changed")
	}
}

func TestOrchestrationPolicyNotice(t *testing.T) {
	for raw, want := range map[string]string{`"model_led"`: NoticeModelLedRetired, `" MODEL_LED "`: NoticeModelLedRetired,
		`"guided"`: "", `"autonomous"`: "", `null`: "", `7`: "", ``: ""} {
		var in json.RawMessage
		if raw != "" {
			in = json.RawMessage(raw)
		}
		if got := OrchestrationPolicyNotice(in); got != want {
			t.Fatalf("OrchestrationPolicyNotice(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestValidateOrchestrationPolicyHTTP(t *testing.T) {
	yes, no := true, false

	// Absent raw field is a no-op.
	var out string
	if code, err := ValidateOrchestrationPolicyHTTP(nil, nil, &out); code != "" || err != nil || out != "" {
		t.Fatalf("nil raw: code=%q err=%v out=%q", code, err, out)
	}

	// Invalid inputs fail with 400 and no special error code.
	for _, raw := range []string{`""`, `null`, `true`, `17`, `{}`, `"unknown"`, `"AUTONOMOUS"`, `"model-led"`} {
		out = ""
		code, err := ValidateOrchestrationPolicyHTTP(json.RawMessage(raw), &yes, &out)
		if err == nil || code != "" || out != "" {
			t.Fatalf("invalid %s: code=%q err=%v out=%q", raw, code, err, out)
		}
	}

	// guided and the retired model_led (saved as guided) succeed without confirm_autonomous (including explicit false or nil).
	for _, policy := range []string{OrchestrationGuided, "model_led", "MODEL_LED", " model_led "} {
		for _, confirm := range []*bool{nil, &no, &yes} {
			out = ""
			code, err := ValidateOrchestrationPolicyHTTP(json.RawMessage(`"`+policy+`"`), confirm, &out)
			if err != nil || code != "" || out != OrchestrationGuided {
				t.Fatalf("policy=%s confirm=%v: code=%q err=%v out=%q", policy, confirm, code, err, out)
			}
		}
	}

	// autonomous without confirm_autonomous=true fails with CodeAutonomousConfirmRequired.
	for _, confirm := range []*bool{nil, &no} {
		out = ""
		code, err := ValidateOrchestrationPolicyHTTP(json.RawMessage(`"autonomous"`), confirm, &out)
		if err == nil || code != CodeAutonomousConfirmRequired || out != "" {
			t.Fatalf("autonomous confirm=%v: code=%q err=%v out=%q", confirm, code, err, out)
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			if msg := i18n.Localize(err, lang); strings.TrimSpace(msg) == "" {
				t.Fatalf("empty localized error for lang=%s", lang)
			}
		}
	}

	// autonomous with confirm_autonomous=true succeeds.
	out = ""
	if code, err := ValidateOrchestrationPolicyHTTP(json.RawMessage(`"autonomous"`), &yes, &out); err != nil || code != "" || out != OrchestrationAutonomous {
		t.Fatalf("autonomous confirm=true: code=%q err=%v out=%q", code, err, out)
	}
}

func TestValidateOrchestrationPolicyToolWriteBlocksAutonomous(t *testing.T) {
	for _, policy := range []string{OrchestrationGuided, "model_led", "MODEL_LED", " model_led "} {
		got, err := ValidateOrchestrationPolicyToolWrite(json.RawMessage(`"` + policy + `"`))
		if err != nil || got != OrchestrationGuided {
			t.Fatalf("tool write %s: got=%q err=%v", policy, got, err)
		}
	}

	if got, err := ValidateOrchestrationPolicyToolWrite(json.RawMessage(`"autonomous"`)); err == nil || got != "" {
		t.Fatalf("tool write autonomous must be refused: got=%q err=%v", got, err)
	} else {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			if msg := i18n.Localize(err, lang); strings.TrimSpace(msg) == "" {
				t.Fatalf("empty localized autonomous_owner_settings_only for lang=%s", lang)
			}
		}
	}

	for _, bad := range []string{`""`, `null`, `true`, `123`, `"invalid"`} {
		if got, err := ValidateOrchestrationPolicyToolWrite(json.RawMessage(bad)); err == nil || got != "" {
			t.Fatalf("tool write invalid %s: got=%q err=%v", bad, got, err)
		}
	}
}

func TestAutopullAppliedSummariesAlignWithAutonomous(t *testing.T) {
	idle := AutopullIdleAppliedSummary("assistant.autopull_idle_directions", true)
	if !strings.Contains(idle, "is autonomous") || !strings.Contains(idle, "auto_supervision_mode is all or outcomes") {
		t.Fatalf("AutopullIdleAppliedSummary = %q, want autonomous and auto_supervision_mode is all or outcomes", idle)
	}
	rep := AutopullReplenishAppliedSummary("assistant.autopull_replenish_idle_directions", true, "all", "assistant.autopull_idle_directions")
	if !strings.Contains(rep, "is autonomous") || !strings.Contains(rep, "auto_supervision_mode is all,") {
		t.Fatalf("AutopullReplenishAppliedSummary = %q, want autonomous and auto_supervision_mode is all", rep)
	}
	idleAbout := ManagerEntry("assistant.autopull_idle_directions", nil).About
	if !strings.Contains(idleAbout, "is autonomous") || !strings.Contains(idleAbout, "auto_supervision_mode is all or outcomes") {
		t.Fatalf("catalog autopull_idle_directions.About = %q", idleAbout)
	}
	repAbout := ManagerEntry("assistant.autopull_replenish_idle_directions", nil).About
	if !strings.Contains(repAbout, "is autonomous") || !strings.Contains(repAbout, "auto_supervision_mode is all,") {
		t.Fatalf("catalog autopull_replenish_idle_directions.About = %q", repAbout)
	}
}

type retireStore struct{ values map[string]json.RawMessage }

func (m *retireStore) Setting(_ context.Context, key string, out any) (bool, error) {
	raw, ok := m.values[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *retireStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	m.values[key] = raw
	return err
}

type retireHistoryStore struct {
	retireStore
	insertErr error
	records   []proto.Interaction
	outcomes  []string
}

func (m *retireHistoryStore) InsertResolvedInteraction(_ context.Context, ix proto.Interaction, _ *proto.Resolution) error {
	if m.insertErr == nil {
		m.records = append(m.records, ix)
	}
	return m.insertErr
}

func (m *retireHistoryStore) MarkResolvedInteractionOutcome(_ context.Context, _ string, _ time.Time, outcome string, _ time.Time) error {
	m.outcomes = append(m.outcomes, outcome)
	return nil
}

// The startup move rewrites only orchestration_policy, records it in the decision history first when the store keeps
// one (and saves nothing when that record fails), and changes nothing on a second run or for any other stored value.
func TestRetireStoredModelLed(t *testing.T) {
	const doc = `{"main":"main-1","autopull_idle_directions":true,"orchestration_policy":" Model_Led "}`
	newID := func() string { return "ix_retire" }
	plain := &retireStore{values: map[string]json.RawMessage{"assistant": json.RawMessage(doc), "other": json.RawMessage(`{"a":1}`)}}
	if moved, err := RetireStoredModelLed(t.Context(), plain, "assistant", newID, t.Logf); !moved || err != nil ||
		string(plain.values["assistant"]) != `{"autopull_idle_directions":true,"main":"main-1","orchestration_policy":"guided"}` ||
		string(plain.values["other"]) != `{"a":1}` {
		t.Fatalf("plain store: %v %v %s", moved, err, plain.values["assistant"])
	}
	if moved, err := RetireStoredModelLed(t.Context(), plain, "assistant", newID, t.Logf); moved || err != nil {
		t.Fatalf("second run moved %v (%v)", moved, err)
	}
	audited := &retireHistoryStore{retireStore: retireStore{values: map[string]json.RawMessage{"assistant": json.RawMessage(doc)}}}
	if moved, err := RetireStoredModelLed(t.Context(), audited, "assistant", newID, t.Logf); !moved || err != nil || len(audited.records) != 1 ||
		len(audited.outcomes) != 1 || audited.outcomes[0] != "saved" {
		t.Fatalf("audited: %v %v %+v %v", moved, err, audited.records, audited.outcomes)
	}
	var audit struct{ Operation, Setting, Before, After string }
	if ix := audited.records[0]; json.Unmarshal(ix.ToolInput, &audit) != nil || ix.ID != "ix_retire" || ix.Summary != ModelLedRetirementSummary ||
		audit.Operation != ModelLedRetirementOperation || audit.Setting != OrchestrationPolicyKey || audit.Before != " Model_Led " || audit.After != OrchestrationGuided {
		t.Fatalf("audit record %+v: %s", ix, ix.ToolInput)
	}
	failing := &retireHistoryStore{retireStore: retireStore{values: map[string]json.RawMessage{"assistant": json.RawMessage(doc)}}, insertErr: errors.New("down")}
	if moved, err := RetireStoredModelLed(t.Context(), failing, "assistant", newID, t.Logf); moved || err == nil || string(failing.values["assistant"]) != doc {
		t.Fatalf("a failed history write moved the value: %v %v %s", moved, err, failing.values["assistant"])
	}
	for _, other := range []string{`{"orchestration_policy":"autonomous"}`, `{"orchestration_policy":"guided"}`, `{}`} {
		st := &retireHistoryStore{retireStore: retireStore{values: map[string]json.RawMessage{"assistant": json.RawMessage(other)}}}
		if moved, err := RetireStoredModelLed(t.Context(), st, "assistant", newID, t.Logf); moved || err != nil || len(st.records) != 0 || string(st.values["assistant"]) != other {
			t.Fatalf("%s moved %v (%v)", other, moved, err)
		}
	}
	if moved, err := RetireStoredModelLed(t.Context(), &retireStore{values: map[string]json.RawMessage{}}, "assistant", newID, t.Logf); moved || err != nil {
		t.Fatalf("nothing stored: moved %v (%v)", moved, err)
	}
}
