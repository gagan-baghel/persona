package onboarding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type fixtureFile struct {
	Cases []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	Name       string             `json:"name"`
	Enabled    bool               `json:"enabled"`
	Operations []fixtureOperation `json:"operations"`
}

type fixtureOperation struct {
	Op             string `json:"op"`
	Owner          string `json:"owner"`
	Device         string `json:"device"`
	Receipt        string `json:"receipt"`
	Step           string `json:"step"`
	WantEnabled    bool   `json:"want_enabled"`
	WantStatus     string `json:"want_status"`
	WantNext       string `json:"want_next"`
	WantReceipt    string `json:"want_receipt"`
	WantDuplicate  bool   `json:"want_duplicate"`
	WantStep       string `json:"want_step"`
	WantStepStatus string `json:"want_step_status"`
	WantWrites     int    `json:"want_writes"`
}

func TestSharedOnboardingFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "spec", "fixtures", "onboarding", "cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixtures fixtureFile
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures.Cases) != 8 {
		t.Fatalf("got %d fixture cases, want all 8 scenarios", len(fixtures.Cases))
	}
	for _, fixture := range fixtures.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			store := newMemoryStore(fixture.Enabled)
			service := newFixtureService(store)
			for i, operation := range fixture.Operations {
				if operation.Op == "restart" {
					store = store.reopen()
					service = newFixtureService(store)
					continue
				}
				owner := assistantwire.OnboardingOwnerID(operation.Owner)
				var reply assistantwire.OnboardingReply
				var err error
				switch operation.Op {
				case "start":
					reply, err = service.Start(t.Context(), owner, assistantwire.OnboardingStartRequest{
						DeviceID:  assistantwire.OnboardingDeviceID(operation.Device),
						ReceiptID: assistantwire.OnboardingReceiptID(operation.Receipt),
					})
				case "resume":
					reply, err = service.Resume(t.Context(), owner)
				case "complete", "skip":
					req := assistantwire.OnboardingStepRequest{
						DeviceID:  assistantwire.OnboardingDeviceID(operation.Device),
						ReceiptID: assistantwire.OnboardingReceiptID(operation.Receipt),
						StepID:    assistantwire.OnboardingStepID(operation.Step),
					}
					if operation.Op == "complete" {
						reply, err = service.Complete(t.Context(), owner, req)
					} else {
						reply, err = service.Skip(t.Context(), owner, req)
					}
				default:
					t.Fatalf("operation %d has unknown op %q", i, operation.Op)
				}
				if err != nil {
					t.Fatalf("operation %d (%s): %v", i, operation.Op, err)
				}
				assertFixtureReply(t, operation, reply)
				if got := store.writeCount(); got != operation.WantWrites {
					t.Fatalf("operation %d (%s) committed %d states, want %d", i, operation.Op, got, operation.WantWrites)
				}
			}
			if !fixture.Enabled && len(store.values) != 0 {
				t.Fatalf("disabled fixture wrote keys: %v", store.values)
			}
		})
	}
}

func assertFixtureReply(t *testing.T, operation fixtureOperation, reply assistantwire.OnboardingReply) {
	t.Helper()
	state := reply.State
	if state.Enabled != operation.WantEnabled || string(state.Status) != operation.WantStatus ||
		string(state.NextStepID) != operation.WantNext || reply.Duplicate != operation.WantDuplicate {
		t.Fatalf("%s reply mismatch: got enabled=%v status=%s next=%s duplicate=%v", operation.Op,
			state.Enabled, state.Status, state.NextStepID, reply.Duplicate)
	}
	if operation.WantReceipt != "" {
		if reply.Receipt == nil || string(reply.Receipt.ID) != operation.WantReceipt {
			t.Fatalf("%s receipt = %+v, want %s", operation.Op, reply.Receipt, operation.WantReceipt)
		}
	} else if reply.Receipt != nil {
		t.Fatalf("%s returned unexpected receipt %+v", operation.Op, reply.Receipt)
	}
	if operation.WantStep != "" {
		step, ok := stateRecord{Steps: state.Steps}.step(assistantwire.OnboardingStepID(operation.WantStep))
		if !ok || string(step.Status) != operation.WantStepStatus {
			t.Fatalf("%s step %s = %+v, want status %s", operation.Op, operation.WantStep, step, operation.WantStepStatus)
		}
	}
}
