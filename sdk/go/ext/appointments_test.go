package ext

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestAppointmentsWire(t *testing.T) {
	ctx := t.Context()
	due := time.Date(2027, 3, 4, 16, 0, 0, 0, time.UTC)
	booking := wire.AppointmentBooking{State: wire.AppointmentStateBooked, Binding: "opaque", DueAt: due}
	methods := make(chan string, 6)
	hub := scriptedHub(t, func(method string, raw json.RawMessage) (any, *Error) {
		methods <- method
		if err := wire.ValidateParams(method, raw); err != nil {
			t.Errorf("%s: %s: %v", method, raw, err)
		}
		switch method {
		case "appointments.availability":
			return wire.AppointmentAvailability{Timezone: "UTC", Conflicts: []time.Time{due}, Booking: booking}, nil
		case "appointments.cancel":
			return wire.AppointmentBooking{State: wire.AppointmentStateCancelled}, nil
		case "appointments.finish":
			return wire.AppointmentBooking{State: wire.AppointmentStateDone}, nil
		case "appointments.ring":
			return wire.AppointmentRingResult{Outcome: wire.AppointmentRingOutcomeAccepted, Receipt: "receipt"}, nil
		case "appointments.status":
			return wire.AppointmentCallStatus{Found: true, State: wire.AppointmentCallStateAnswered}, nil
		default:
			return booking, nil
		}
	})
	view, err := hub.AppointmentsAvailability(ctx, wire.AppointmentQuery{ExternalRef: "visit"})
	if err != nil || view.Booking != booking || !slices.Equal(view.Conflicts, []time.Time{due}) {
		t.Fatalf("availability: %+v %v", view, err)
	}
	created, err := hub.AppointmentsBook(ctx, wire.AppointmentBookParams{ExternalRef: "visit", Title: "Visit", DueAt: due})
	if err != nil || created != booking {
		t.Fatalf("book: %+v %v", created, err)
	}
	occurrence := wire.AppointmentOccurrence{ExternalRef: "visit", Binding: created.Binding, ExpectedDueAt: created.DueAt}
	if got, err := hub.AppointmentsCancel(ctx, occurrence); err != nil || got.State != wire.AppointmentStateCancelled {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	if got, err := hub.AppointmentsFinish(ctx, occurrence); err != nil || got.State != wire.AppointmentStateDone {
		t.Fatalf("finish: %+v %v", got, err)
	}
	result, err := hub.AppointmentsRing(ctx, wire.AppointmentRingParams{Occurrence: occurrence, Mode: wire.AppointmentRingModeAutomatic})
	if err != nil || result.Receipt != "receipt" {
		t.Fatalf("ring: %+v %v", result, err)
	}
	status, err := hub.AppointmentsStatus(ctx, wire.AppointmentStatusParams{Occurrence: occurrence, Receipt: result.Receipt})
	if err != nil || !status.Found || status.State != wire.AppointmentCallStateAnswered {
		t.Fatalf("status: %+v %v", status, err)
	}
	for _, want := range []string{"appointments.availability", "appointments.book", "appointments.cancel", "appointments.finish", "appointments.ring", "appointments.status"} {
		if got := <-methods; got != want {
			t.Errorf("called %q, want %q", got, want)
		}
	}
}
