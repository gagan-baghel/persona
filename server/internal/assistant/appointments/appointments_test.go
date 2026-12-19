package appointments

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type fixture struct {
	Host
	Store
	row   db.TodoAppointment
	asked int
	card  *db.InteractionRecord
}

func (test *fixture) InteractionRecord(context.Context, string) (*db.InteractionRecord, error) {
	return test.card, nil
}

func (test *fixture) Appointment(context.Context, assistantwire.AppointmentInstallation, wire.AppointmentRef) (db.TodoAppointment, error) {
	return test.row, nil
}

func (test *fixture) AppointmentConflicts(context.Context, wire.AppointmentBinding, time.Time, time.Time) ([]time.Time, error) {
	return []time.Time{}, nil
}

func (test *fixture) Ask(context.Context, string, json.RawMessage) (string, error) {
	test.asked++
	return CardPrefix + "sample", nil
}

func TestAvailabilityAndQuietHours(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "sample", InstalledAt: time.Now().UTC()}
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool { return true })
	day := time.Now().In(zone).AddDate(0, 0, 2)
	at := func(hour, minute int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, zone).UTC()
	}
	due := at(10, 0)
	test := &fixture{row: db.TodoAppointment{Binding: "opaque", DueAt: &due, Title: "private", TodoID: "secret-id"}}
	call := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(params)
		return Request(ctx, method, raw, test, test, "22:00-07:30", zone, i18n.Lang("en"))
	}
	out, err := call("appointments.availability", wire.AppointmentQuery{ExternalRef: "visit"})
	view, ok := out.(wire.AppointmentAvailability)
	if err != nil || !ok || view.Timezone != zone.String() || view.QuietHours == nil || view.QuietHours.StartMinute != 1320 || view.QuietHours.EndMinute != 450 || !view.Booking.DueAt.Equal(due) {
		t.Fatalf("availability: %+v %v", view, err)
	}
	encoded, _ := json.Marshal(view)
	if strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "secret-id") || wire.ValidateResult("appointments.availability", encoded) != nil {
		t.Fatalf("unexpected projection: %s", encoded)
	}
	test.row = db.TodoAppointment{}
	for _, quiet := range []time.Time{at(22, 0), at(23, 59), at(0, 0), at(7, 29)} {
		_, err := call("appointments.book", wire.AppointmentBookParams{ExternalRef: "visit", Title: "Visit", DueAt: quiet})
		var failure *rpc.Error
		if !errors.As(err, &failure) || failure.Code != "quiet_hours" || test.asked != 0 {
			t.Fatalf("quiet hours at %s: %v", quiet, err)
		}
	}
	if _, err := call("appointments.book", wire.AppointmentBookParams{ExternalRef: "visit", Title: "Visit", DueAt: at(7, 30)}); err != nil || test.asked != 1 {
		t.Fatalf("exclusive end: %v", err)
	}
}

func TestRejectsGuestAuthorityAndRetiredRuns(t *testing.T) {
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "sample", InstalledAt: time.Now().UTC()}
	ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool { return true })
	test := &fixture{}
	for _, raw := range []string{
		`{"external_ref":"visit","todo_id":"another"}`,
		`{"external_ref":"visit","installation":"another"}`,
		`{"external_ref":"visit","why":"review"}`,
		`{"external_ref":"visit","due_at":"2030-01-01T00:00:00Z"}`,
	} {
		if _, err := Request(ctx, "appointments.availability", json.RawMessage(raw), test, test, "", time.UTC, "en"); !errors.Is(err, invalid) {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
	const occurrence = `"occurrence":{"external_ref":"2026-W51","binding":"opaque","expected_due_at":"2026-12-14T12:00:00Z"}`
	for _, fields := range []string{`"mode":"automatic","why":"review"`, `"mode":"automatic","todo_id":"x"`, `"mode":"immediate"`, `"mode":"manual","approved":true`} {
		raw := json.RawMessage(`{` + occurrence + `,` + fields + `}`)
		if _, err := Request(ctx, "appointments.ring", raw, test, test, "", time.UTC, "en"); !errors.Is(err, invalid) {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
	if _, err := Request(ctx, "appointments.status", json.RawMessage(`{`+occurrence+`,"call_id":"x","receipt":"opaque"}`), test, test, "", time.UTC, "en"); !errors.Is(err, invalid) {
		t.Errorf("accepted a call ID: %v", err)
	}
	for _, caller := range []context.Context{t.Context(), assistantwire.WithAppointmentCaller(t.Context(), owner, func() bool { return false })} {
		if _, err := Request(caller, "appointments.cancel", nil, test, test, "", time.UTC, "en"); !errors.Is(err, denied) {
			t.Errorf("untrusted caller: %v", err)
		}
	}
}

func TestExpiredApprovalAndRetirementAfterLookup(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := assistantwire.AppointmentInstallation{Extension: "sample", StorageID: "sample", InstalledAt: now}
	request := wire.AppointmentBookParams{ExternalRef: "visit", DueAt: now.Add(time.Hour), Title: "Visit"}
	input, err := json.Marshal(proposal{Owner: owner, Request: request})
	if err != nil {
		t.Fatal(err)
	}
	allow := true
	test := &fixture{card: &db.InteractionRecord{Status: "resolved", Resolution: &proto.Resolution{Allow: &allow},
		Interaction: proto.Interaction{ExpiresAt: now.Add(-time.Minute), ToolInput: input}}}
	call := func(method string, params any, current func() bool) {
		t.Helper()
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		ctx := assistantwire.WithAppointmentCaller(t.Context(), owner, current)
		if _, err := Request(ctx, method, raw, test, test, "", time.UTC, "en"); !errors.Is(err, denied) || test.asked != 0 {
			t.Fatalf("%s: %v, asked %d times", method, err, test.asked)
		}
	}
	retire := func() func() bool {
		checks := 0
		return func() bool { checks++; return checks == 1 }
	}
	call("appointments.availability", wire.AppointmentQuery{ExternalRef: request.ExternalRef}, retire())
	call("appointments.book", request, retire())
	request.ApprovalID = CardPrefix + "sample"
	call("appointments.book", request, func() bool { return true })
	test.card.Interaction.ExpiresAt = now.Add(time.Hour)
	call("appointments.book", request, retire())
}
