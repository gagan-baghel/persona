package onboarding

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestConcurrentStepRetriesCommitOnce(t *testing.T) {
	for _, sameReceipt := range []bool{true, false} {
		t.Run(map[bool]string{true: "same receipt", false: "fresh receipts"}[sameReceipt], func(t *testing.T) {
			store := newMemoryStore(true)
			service := newFixtureService(store)
			owner := assistantwire.OnboardingOwnerID("owner-a")
			startForTest(t, service, owner)

			const attempts = 16
			var wg sync.WaitGroup
			errs := make(chan error, attempts)
			receipts := make(chan assistantwire.OnboardingReceiptID, attempts)
			for i := 0; i < attempts; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					receipt := assistantwire.OnboardingReceiptID("receipt-computer")
					if !sameReceipt {
						receipt = assistantwire.OnboardingReceiptID("receipt-attempt-" + string(rune('a'+i)))
					}
					reply, err := service.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
						DeviceID: "device-phone", ReceiptID: receipt, StepID: assistantwire.OnboardingStepComputer,
					})
					if err != nil {
						errs <- err
						return
					}
					if reply.State.NextStepID != assistantwire.OnboardingStepClaude || reply.Receipt == nil {
						errs <- errors.New("retry did not preserve the next step and original receipt")
						return
					}
					receipts <- reply.Receipt.ID
				}(i)
			}
			wg.Wait()
			close(errs)
			close(receipts)
			for err := range errs {
				t.Error(err)
			}
			var original assistantwire.OnboardingReceiptID
			if sameReceipt {
				original = "receipt-computer"
			}
			for receipt := range receipts {
				if original == "" {
					original = receipt
				} else if receipt != original {
					t.Errorf("receipt = %s, want the one committed receipt %s", receipt, original)
				}
			}
			if original == "" {
				t.Error("no concurrent attempt returned a receipt")
			}
			if got := store.writeCount(); got != 2 {
				t.Fatalf("got %d state writes, want start plus one step", got)
			}
		})
	}
}

func TestSettledStepNeverReopens(t *testing.T) {
	store := newMemoryStore(true)
	service := newFixtureService(store)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	startForTest(t, service, owner)
	completeForTest(t, service, owner, assistantwire.OnboardingStepComputer, "receipt-computer")

	_, err := service.Skip(t.Context(), owner, assistantwire.OnboardingStepRequest{
		DeviceID: "device-laptop", ReceiptID: "receipt-different-action", StepID: assistantwire.OnboardingStepComputer,
	})
	if !errors.Is(err, ErrStepSettled) {
		t.Fatalf("Skip completed step error = %v, want ErrStepSettled", err)
	}
	reply, err := service.Resume(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if reply.State.NextStepID != assistantwire.OnboardingStepClaude || reply.State.Steps[0].Status != assistantwire.OnboardingStepCompleted {
		t.Fatalf("completed step reopened: %+v", reply.State)
	}
	if got := store.writeCount(); got != 2 {
		t.Fatalf("refused action wrote state; writes = %d", got)
	}
}

func TestOutOfOrderAndReceiptConflictAreNoWrites(t *testing.T) {
	store := newMemoryStore(true)
	service := newFixtureService(store)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	startForTest(t, service, owner)

	_, err := service.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
		DeviceID: "device-phone", ReceiptID: "receipt-model", StepID: assistantwire.OnboardingStepModel,
	})
	if !errors.Is(err, ErrStepOrder) {
		t.Fatalf("out-of-order error = %v, want ErrStepOrder", err)
	}
	completeForTest(t, service, owner, assistantwire.OnboardingStepComputer, "receipt-computer")
	_, err = service.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
		DeviceID: "device-laptop", ReceiptID: "receipt-computer", StepID: assistantwire.OnboardingStepClaude,
	})
	if !errors.Is(err, ErrReceiptConflict) {
		t.Fatalf("reused receipt error = %v, want ErrReceiptConflict", err)
	}
	if got := store.writeCount(); got != 2 {
		t.Fatalf("conflicts wrote state; writes = %d", got)
	}
}

func TestRepeatedStartDoesNotResetProgress(t *testing.T) {
	store := newMemoryStore(true)
	service := newFixtureService(store)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	startForTest(t, service, owner)
	completeForTest(t, service, owner, assistantwire.OnboardingStepComputer, "receipt-computer")

	reply, err := service.Start(t.Context(), owner, assistantwire.OnboardingStartRequest{
		DeviceID: "device-laptop", ReceiptID: "receipt-start-again",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reply.Duplicate || reply.Receipt == nil || reply.Receipt.ID != "receipt-start" ||
		reply.State.NextStepID != assistantwire.OnboardingStepClaude {
		t.Fatalf("second Start reset progress: %+v", reply)
	}
	if got := store.writeCount(); got != 2 {
		t.Fatalf("second Start wrote state; writes = %d", got)
	}
}

func TestInvalidInputAndCorruptStateNeverWrite(t *testing.T) {
	store := newMemoryStore(true)
	service := newFixtureService(store)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	invalid := []assistantwire.OnboardingStepRequest{
		{DeviceID: "", ReceiptID: "receipt", StepID: assistantwire.OnboardingStepComputer},
		{DeviceID: "device", ReceiptID: "", StepID: assistantwire.OnboardingStepComputer},
		{DeviceID: "device", ReceiptID: "receipt", StepID: "unknown"},
	}
	for _, req := range invalid {
		if _, err := service.Complete(t.Context(), owner, req); err == nil {
			t.Fatalf("Complete accepted invalid request %+v", req)
		}
	}
	if _, err := service.Resume(t.Context(), ""); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("empty owner error = %v", err)
	}
	if got := store.writeCount(); got != 0 {
		t.Fatalf("invalid input wrote %d states", got)
	}

	store.values[stateKey(owner)] = json.RawMessage(`{"version":1,"owner_id":"owner-b"}`)
	if _, err := service.Resume(t.Context(), owner); err == nil {
		t.Fatal("Resume accepted a record belonging to another owner")
	}
	if _, err := service.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
		DeviceID: "device-phone", ReceiptID: "receipt", StepID: assistantwire.OnboardingStepComputer,
	}); err == nil {
		t.Fatal("Complete overwrote a corrupt record")
	}
	if got := store.writeCount(); got != 0 {
		t.Fatalf("corrupt state caused %d writes", got)
	}
}
