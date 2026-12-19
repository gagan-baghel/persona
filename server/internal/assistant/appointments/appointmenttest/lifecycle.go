// Package appointmenttest exercises the Assistant's owner cards, to-do writes and Postgres together.
//
//persona:layer testkit
package appointmenttest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func Run(t *testing.T, database *db.DB, routes http.Handler, request rpc.Handler) {
	t.Helper()
	installed := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "slot", InstalledAt: installed}
	live := func() bool { return true }
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, live)
	retireAtWrite := func() context.Context {
		checks := 0
		return assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool {
			checks++
			return checks <= 2
		})
	}
	call := func(caller context.Context, method string, params any, code string) any {
		t.Helper()
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		out, err := request(caller, method, raw)
		var refusal *rpc.Error
		if code != "" {
			if !errors.As(err, &refusal) || refusal.Code != code {
				t.Fatalf("%s: got %v, want %s", method, err, code)
			}
			return nil
		}
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		encoded, err := json.Marshal(out)
		if err != nil || wire.ValidateResult(method, encoded) != nil {
			t.Fatalf("%s: invalid reply %s (%v)", method, encoded, err)
		}
		return out
	}
	httpCall := func(method, path, body string, asOwner bool, want int) {
		t.Helper()
		actor := t.Context()
		if asOwner {
			actor = devicewire.WithOwnerAnswer(actor)
		}
		recorder := httptest.NewRecorder()
		routes.ServeHTTP(recorder, httptest.NewRequestWithContext(actor, method, path, strings.NewReader(body)))
		if recorder.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, recorder.Code, recorder.Body, want)
		}
	}
	book := func(input wire.AppointmentBookParams) wire.AppointmentBooking {
		t.Helper()
		return call(ctx, "appointments.book", input, "").(wire.AppointmentBooking)
	}
	availability := func(caller context.Context, ref wire.AppointmentRef) wire.AppointmentAvailability {
		t.Helper()
		return call(caller, "appointments.availability", wire.AppointmentQuery{ExternalRef: ref}, "").(wire.AppointmentAvailability)
	}
	approve := func(input wire.AppointmentBookParams) wire.AppointmentBookParams {
		t.Helper()
		pending := book(input)
		if pending.State != wire.AppointmentStatePending || pending.ApprovalID == "" || pending.Binding != "" {
			t.Fatalf("missing approval: %+v", pending)
		}
		input.ApprovalID = pending.ApprovalID
		card, err := database.InteractionRecord(ctx, string(input.ApprovalID))
		if err != nil || card == nil || !strings.Contains(card.Interaction.Summary, "sample") || !strings.Contains(card.Interaction.Summary, "Planning") {
			t.Fatalf("missing confirmation details: %+v %v", card, err)
		}
		path := "/api/v1/interactions/" + string(pending.ApprovalID) + "/resolve"
		httpCall("POST", path, `{"allow":true}`, false, http.StatusForbidden)
		if got := book(input); got != pending {
			t.Fatalf("non-owner approved: %+v", got)
		}
		httpCall("POST", path, `{"allow":true}`, true, http.StatusOK)
		return input
	}
	due := installed.Add(24 * time.Hour).Truncate(time.Minute)
	create := wire.AppointmentBookParams{ExternalRef: "next", Title: "Planning", DueAt: due}
	denied := book(create)
	httpCall("POST", "/api/v1/interactions/"+string(denied.ApprovalID)+"/resolve", `{"allow":false}`, true, http.StatusOK)
	create.ApprovalID = denied.ApprovalID
	call(ctx, "appointments.book", create, "permission_denied")
	create.ApprovalID = ""
	create = approve(create)
	if got := availability(ctx, create.ExternalRef).Booking.State; got != wire.AppointmentStateAbsent {
		t.Fatalf("unredeemed proposal created a to-do: %s", got)
	}
	forged := create
	forged.DueAt = due.Add(time.Minute)
	call(ctx, "appointments.book", forged, "permission_denied")
	other := owner
	other.StorageID = "another-slot"
	foreign := assistantwire.WithAppointmentCaller(t.Context(), other, live)
	call(foreign, "appointments.book", create, "permission_denied")
	call(retireAtWrite(), "appointments.book", create, "permission_denied")
	if got := availability(ctx, create.ExternalRef).Booking.State; got != wire.AppointmentStateAbsent {
		t.Fatalf("retired create left a binding: %s", got)
	}
	booked := book(create)
	if booked.State != wire.AppointmentStateBooked || booked.Binding == "" || !booked.DueAt.Equal(due) || book(create) != booked {
		t.Fatalf("create/retry: %+v", booked)
	}
	row, err := database.Appointment(ctx, owner, create.ExternalRef)
	if err != nil || row.TodoID == "" || row.TodoID == string(booked.Binding) || row.Title != create.Title {
		t.Fatalf("missing personal to-do or exposed identifier: %+v %v", row, err)
	}
	occurrence := wire.AppointmentOccurrence{ExternalRef: create.ExternalRef, Binding: booked.Binding, ExpectedDueAt: due}
	move := wire.AppointmentBookParams{ExternalRef: create.ExternalRef, Binding: booked.Binding, ExpectedDueAt: due, DueAt: due.Add(time.Hour)}
	reinstalled := owner
	reinstalled.InstalledAt = installed.Add(time.Second)
	for _, stranger := range []context.Context{foreign, assistantwire.WithAppointmentCaller(t.Context(), reinstalled, live)} {
		view := availability(stranger, create.ExternalRef)
		if view.Booking.State != wire.AppointmentStateAbsent || len(view.Conflicts) != 1 || !view.Conflicts[0].Equal(due) {
			t.Fatalf("foreign booking exposed or missing time-only conflict: %+v", view)
		}
		call(stranger, "appointments.book", move, "permission_denied")
		call(stranger, "appointments.cancel", occurrence, "permission_denied")
		call(stranger, "appointments.finish", occurrence, "permission_denied")
	}
	if view := availability(ctx, create.ExternalRef); view.Booking != booked || len(view.Conflicts) != 0 {
		t.Fatalf("own appointment conflicts with itself: %+v", view)
	}
	approvedMove := approve(move)
	call(retireAtWrite(), "appointments.book", approvedMove, "permission_denied")
	call(retireAtWrite(), "appointments.finish", occurrence, "permission_denied")
	call(retireAtWrite(), "appointments.cancel", occurrence, "permission_denied")
	if got := availability(ctx, create.ExternalRef).Booking; got != booked {
		t.Fatalf("retired write changed the original booking: %+v", got)
	}
	moved := book(approvedMove)
	if moved.Binding != booked.Binding || !moved.DueAt.Equal(move.DueAt) {
		t.Fatalf("move changed binding or ignored new time: %+v", moved)
	}
	call(ctx, "appointments.cancel", occurrence, "appointment_conflict")
	move.ExpectedDueAt, move.DueAt = moved.DueAt, due.Add(2*time.Hour)
	move = approve(move)
	entered, release := make(chan struct{}), make(chan struct{})
	checks := 0
	paused := assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool {
		checks++
		if checks == 2 {
			close(entered)
			<-release
		}
		return true
	})
	result := make(chan error, 1)
	go func() {
		params, _ := json.Marshal(move)
		_, err := request(paused, "appointments.book", params)
		result <- err
	}()
	manual := due.Add(3 * time.Hour)
	path := "/api/v1/todos/" + row.TodoID
	select {
	case <-entered:
		func() {
			defer close(release)
			httpCall("PATCH", path, fmt.Sprintf(`{"due_at":%q}`, manual.Format(time.RFC3339)), true, http.StatusOK)
		}()
	case err := <-result:
		t.Fatalf("move ended before write: %v", err)
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	var conflict *rpc.Error
	if err := <-result; !errors.As(err, &conflict) || conflict.Code != "appointment_conflict" {
		t.Fatalf("stale write: %v", err)
	}
	if got := availability(ctx, create.ExternalRef).Booking; got.Binding != moved.Binding || !got.DueAt.Equal(manual) {
		t.Fatalf("external edit lost: %+v", got)
	}
	httpCall("DELETE", path, "", true, http.StatusOK)
	if got := availability(ctx, create.ExternalRef).Booking.State; got != wire.AppointmentStateCancelled {
		t.Fatalf("deletion did not cancel: %s", got)
	}
	for _, method := range []string{"appointments.finish", "appointments.cancel", "appointments.cancel"} {
		call(ctx, method, occurrence, "")
	}
	call(ctx, "appointments.book", create, "appointment_conflict")
	for _, method := range []string{"appointments.finish", "appointments.cancel"} {
		input := wire.AppointmentBookParams{ExternalRef: wire.AppointmentRef(method), Title: "Planning", DueAt: due}
		current := book(approve(input))
		target := wire.AppointmentOccurrence{ExternalRef: input.ExternalRef, Binding: current.Binding, ExpectedDueAt: due}
		wrong := target
		wrong.Binding = booked.Binding
		call(ctx, method, wrong, "permission_denied")
		call(ctx, method, target, "")
		call(ctx, method, target, "")
		call(ctx, "appointments.cancel", target, "")
		want := wire.AppointmentStateCancelled
		if method == "appointments.finish" {
			want = wire.AppointmentStateDone
		}
		if got := availability(ctx, input.ExternalRef).Booking.State; got != want {
			t.Fatalf("%s ended %s, want %s", method, got, want)
		}
	}
}
