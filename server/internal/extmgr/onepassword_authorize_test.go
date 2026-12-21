package extmgr

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestParseOpAuthorizeAnswerRecognizesAllFiveStates(t *testing.T) {
	for _, state := range []string{
		opAuthorizeStateAbsent,
		opAuthorizeStateCold,
		opAuthorizeStateAwaiting,
		opAuthorizeStateOK,
		opAuthorizeStateLocked,
	} {
		t.Run(state, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{
				"state":   state,
				"code":    "locked",
				"reason":  "prompt_timeout",
				"prompt":  true,
				"message": "fixed non-secret guidance",
			})
			a, err := parseOpAuthorizeAnswer(raw)
			if err != nil {
				t.Fatal(err)
			}
			if a.State != state || a.Code != "locked" || a.Reason != "prompt_timeout" || !a.Prompt || a.Message != "fixed non-secret guidance" {
				t.Fatalf("fields not preserved: %+v", a)
			}
			if !a.knownState() {
				t.Fatalf("state %q not recognized", state)
			}
		})
	}
}

func TestParseOpAuthorizeAnswerRequiresStateAndTreatsNewStateForwardCompatibly(t *testing.T) {
	if _, err := parseOpAuthorizeAnswer(json.RawMessage(`{"code":"locked"}`)); !errors.Is(err, errOpAuthorizeStateMissing) {
		t.Fatalf("missing state: %v", err)
	}
	if _, err := parseOpAuthorizeAnswer(json.RawMessage(`{not json`)); err == nil {
		t.Fatal("malformed answer accepted")
	}
	a, err := parseOpAuthorizeAnswer(json.RawMessage(`{"state":"future_state","prompt":false}`))
	if err != nil {
		t.Fatalf("a newer state should pass through: %v", err)
	}
	if a.knownState() {
		t.Fatalf("future state unexpectedly known: %+v", a)
	}
}

func TestOnePasswordCheckAgainGets35SecondsOnlyForItself(t *testing.T) {
	if got := uiActionCallBudget(onepasswordExtensionID, onepasswordConnectionUI, onepasswordCheckAgain, nil); got != 35*time.Second {
		t.Fatalf("Check again budget = %s, want 35s", got)
	}
	for _, tc := range []struct{ id, ui, action string }{
		{onepasswordExtensionID, onepasswordConnectionUI, "other"},
		{onepasswordExtensionID, "vaults", onepasswordCheckAgain},
		{"example-other", onepasswordConnectionUI, onepasswordCheckAgain},
	} {
		if got := uiActionCallBudget(tc.id, tc.ui, tc.action, nil); got != uiTimeout {
			t.Errorf("%s/%s/%s budget = %s, want ordinary %s", tc.id, tc.ui, tc.action, got, uiTimeout)
		}
	}
}

func TestOnePasswordHubVersionGate(t *testing.T) {
	for _, version := range []string{"0.4.9", "0.4.10", "not-a-version", ""} {
		if err := onePasswordUIActionGate(onepasswordExtensionID, onepasswordConnectionUI, onepasswordCheckAgain, version); !errors.Is(err, errOnePasswordHubTooOld) {
			t.Errorf("version %q: err = %v, want update required", version, err)
		}
	}
	for _, version := range []string{"0.4.11", "0.4.12", "0.5.0", "1.0.0"} {
		if err := onePasswordUIActionGate(onepasswordExtensionID, onepasswordConnectionUI, onepasswordCheckAgain, version); err != nil {
			t.Errorf("version %q: %v", version, err)
		}
	}
	if err := onePasswordUIActionGate(onepasswordExtensionID, onepasswordConnectionUI, "other", "0.4.10"); err != nil {
		t.Fatalf("an unrelated action must not be gated: %v", err)
	}
	if err := onePasswordUIActionGate("example-other", onepasswordConnectionUI, onepasswordCheckAgain, "0.4.10"); err != nil {
		t.Fatalf("another extension must not be gated: %v", err)
	}
}

func TestAuthorizeNodeParamsNeverForwardsQuiet(t *testing.T) {
	cleaned, err := authorizeNodeParams(json.RawMessage(`{"within_ms":19500,"quiet":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(cleaned, &fields); err != nil {
		t.Fatal(err)
	}
	if _, found := fields["quiet"]; found {
		t.Fatalf("quiet survived: %s", cleaned)
	}
	if string(fields["within_ms"]) != "19500" {
		t.Fatalf("within_ms changed: %s", cleaned)
	}
	if _, err := authorizeNodeParams(json.RawMessage(`[]`)); err == nil {
		t.Fatal("non-object params accepted")
	}
}

func TestUnknownAuthorizeMethodClassification(t *testing.T) {
	if !isUnknownNodeMethod(errors.New("unknown method op.authorize")) {
		t.Fatal("an old op program should require an extension update")
	}
	if isUnknownNodeMethod(errors.New("unknown method plugin.node.call")) {
		t.Fatal("an old Persona node must not be misreported as an extension update")
	}
	if isUnknownNodeMethod(errors.New("connection refused")) {
		t.Fatal("a transport failure is not an unknown method")
	}
}

func TestParseStoreAuthorizationRequiredData(t *testing.T) {
	for _, reason := range []string{opAuthorizeReasonCold, opAuthorizeReasonIdle, opAuthorizeReasonHard} {
		raw, _ := json.Marshal(map[string]string{
			"state":       opAuthorizeStateCold,
			"reason":      reason,
			"legacy_code": opAuthorizeLegacyCode,
			"action":      opAuthorizeStoreAction,
		})
		d := parseStoreAuthorizationRequired(raw)
		if d == nil || d.State != opAuthorizeStateCold || d.Reason != reason || d.LegacyCode != opAuthorizeLegacyCode || d.Action != opAuthorizeStoreAction {
			t.Fatalf("reason %q: data = %+v", reason, d)
		}
	}
	if parseStoreAuthorizationRequired(json.RawMessage(`{bad`)) != nil {
		t.Fatal("malformed data should be absent, not an error")
	}
	if parseStoreAuthorizationRequired(nil) != nil {
		t.Fatal("empty data should be absent")
	}
}
