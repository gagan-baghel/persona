package assistantwire

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestOnboardingWireRoundTrip(t *testing.T) {
	at := time.Date(2026, time.December, 15, 8, 0, 0, 0, time.UTC)
	want := OnboardingReply{
		State: OnboardingState{
			Version: 1, Enabled: true, OwnerID: "owner-a", Status: OnboardingInProgress,
			NextStepID: OnboardingStepClaude,
			Steps:      []OnboardingStep{{ID: OnboardingStepComputer, Status: OnboardingStepCompleted, UpdatedAt: at}},
			Receipts: []OnboardingReceipt{{
				ID: "receipt-computer", DeviceID: "device-phone", Action: OnboardingActionComplete,
				StepID: OnboardingStepComputer, CreatedAt: at,
			}},
			StartedAt: at, UpdatedAt: at,
		},
		Receipt: &OnboardingReceipt{
			ID: "receipt-computer", DeviceID: "device-phone", Action: OnboardingActionComplete,
			StepID: OnboardingStepComputer, CreatedAt: at,
		},
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got OnboardingReply
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestOnboardingClosedSetsRejectUnknownValues(t *testing.T) {
	var step struct {
		ID     OnboardingStepID     `json:"id"`
		Status OnboardingStepStatus `json:"status"`
		State  OnboardingStatus     `json:"state"`
		Action OnboardingAction     `json:"action"`
	}
	if err := json.Unmarshal([]byte(`{"id":"future","status":"waiting","state":"paused","action":"reset"}`), &step); err != nil {
		t.Fatal(err)
	}
	if step.ID != "future" || step.ID.Valid() || step.Status != "waiting" || step.Status.Valid() ||
		step.State != "paused" || step.State.Valid() || step.Action != "reset" || step.Action.Valid() {
		t.Fatalf("unknown values were lost or accepted: %+v", step)
	}
	for _, id := range []OnboardingStepID{
		OnboardingStepComputer, OnboardingStepClaude, OnboardingStepModel, OnboardingStepFirstMessage,
	} {
		if !id.Valid() {
			t.Errorf("known step %q is invalid", id)
		}
	}
}
