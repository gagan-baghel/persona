// Package appointments manages owner-approved bookings and their optional personal reminders.
//
//persona:layer application
package appointments

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

const CardPrefix = "ix_appointment_"

type Store interface {
	urgentcall.CallStore
	Transaction(context.Context, func(pgx.Tx) error) error
	Appointment(context.Context, assistantwire.AppointmentInstallation, wire.AppointmentRef) (db.TodoAppointment, error)
	AppointmentConflicts(context.Context, wire.AppointmentBinding, time.Time, time.Time) ([]time.Time, error)
	InteractionRecord(context.Context, string) (*db.InteractionRecord, error)
}

type Host interface {
	Calls() *urgentcall.Component
	StartConversation(context.Context, assistantwire.WeeklyReviewID, string, string, time.Time) (string, string)
	Ask(context.Context, string, json.RawMessage) (string, error)
}

type personalReminders interface {
	Insert(context.Context, db.TodoRow) error
	Change(context.Context, db.TodoAppointment, *db.TodoEdit) error
}

type handler struct {
	Host
	Store
	owner assistantwire.AppointmentInstallation
	zone  *time.Location
	lang  i18n.Lang
	quiet settings.QuietWindow
}

var (
	denied  = &rpc.Error{Code: "permission_denied", Message: "appointment not authorized"}
	invalid = &rpc.Error{Code: "invalid_params", Message: "invalid appointment request"}
	changed = &rpc.Error{Code: "appointment_conflict", Message: "appointment changed; refresh availability"}
)

func Request(ctx context.Context, method string, raw json.RawMessage, host Host, store Store, quiet string, zone *time.Location, lang i18n.Lang) (any, error) {
	owner, live := assistantwire.AppointmentCaller(ctx)
	if !live || owner.StorageID == "" || owner.Extension == "" || owner.InstalledAt.IsZero() {
		return nil, denied
	}
	if store == nil {
		return nil, &rpc.Error{Code: "assistant_offline", Message: "appointment store unavailable"}
	}
	if err := wire.ValidateParams(method, raw); err != nil {
		return nil, invalid
	}
	service := handler{Host: host, Store: store, owner: owner, zone: zone, lang: lang}
	service.quiet, _ = settings.ParseQuietHours(quiet)
	switch method {
	case assistantwire.MethodAppointmentsAvailability:
		var query wire.AppointmentQuery
		if json.Unmarshal(raw, &query) != nil {
			return nil, invalid
		}
		return service.availability(ctx, query)
	case assistantwire.MethodAppointmentsBook:
		var request wire.AppointmentBookParams
		if json.Unmarshal(raw, &request) != nil {
			return nil, invalid
		}
		return service.book(ctx, request)
	case assistantwire.MethodAppointmentsCancel, assistantwire.MethodAppointmentsFinish:
		var occurrence wire.AppointmentOccurrence
		if json.Unmarshal(raw, &occurrence) != nil {
			return nil, invalid
		}
		return service.close(ctx, occurrence, method == assistantwire.MethodAppointmentsFinish)
	case assistantwire.MethodAppointmentsRing:
		var request wire.AppointmentRingParams
		if json.Unmarshal(raw, &request) != nil {
			return nil, invalid
		}
		return service.ring(ctx, request)
	case assistantwire.MethodAppointmentsStatus:
		var request wire.AppointmentStatusParams
		if json.Unmarshal(raw, &request) != nil {
			return nil, invalid
		}
		return service.status(ctx, request)
	default:
		return nil, invalid
	}
}

func booking(row db.TodoAppointment) wire.AppointmentBooking {
	switch {
	case row.Binding == "":
		return wire.AppointmentBooking{State: wire.AppointmentStateAbsent}
	case row.Done:
		return wire.AppointmentBooking{State: wire.AppointmentStateDone}
	case row.DueAt == nil:
		return wire.AppointmentBooking{State: wire.AppointmentStateCancelled}
	default:
		return wire.AppointmentBooking{State: wire.AppointmentStateBooked, Binding: row.Binding, DueAt: row.DueAt.UTC()}
	}
}

func (service handler) availability(ctx context.Context, query wire.AppointmentQuery) (wire.AppointmentAvailability, error) {
	row, err := service.Appointment(ctx, service.owner, query.ExternalRef)
	if err != nil {
		return wire.AppointmentAvailability{}, err
	}
	now := time.Now().UTC()
	conflicts, err := service.AppointmentConflicts(ctx, row.Binding, now, now.Add(7*24*time.Hour))
	if _, live := assistantwire.AppointmentCaller(ctx); !live {
		return wire.AppointmentAvailability{}, denied
	}
	result := wire.AppointmentAvailability{Timezone: service.zone.String(), Conflicts: conflicts, Booking: booking(row)}
	if start, end := service.quiet.Minutes(); start != end {
		result.QuietHours = &wire.AppointmentQuietHours{StartMinute: start, EndMinute: end}
	}
	return result, err
}

type proposal struct {
	Owner      assistantwire.AppointmentInstallation `json:"owner"`
	Request    wire.AppointmentBookParams            `json:"request"`
	UpdatedAt  time.Time                             `json:"updated_at,omitzero"`
	CallNow    bool                                  `json:"call_now,omitempty"`
	BriefHash  string                                `json:"brief_hash,omitempty"`
	Navigation wire.AppointmentRef                   `json:"navigation,omitempty"`
}

type decision struct {
	pending wire.AppointmentApprovalID
	expires time.Time
}

func (service handler) consent(ctx context.Context, ask proposal, title string, approval wire.AppointmentApprovalID) (decision, error) {
	if approval == "" {
		raw, err := json.Marshal(ask)
		if err != nil {
			return decision{}, err
		}
		format := func(at time.Time) string { return at.In(service.zone).Format("2006-01-02 15:04:05.999999 Z07:00") }
		args := i18n.Args{"extension": service.owner.Extension, "time": format(ask.Request.DueAt), "title": title}
		summary := i18n.T(service.lang, "extension-permissions.appointment_create", args)
		if ask.CallNow {
			summary = i18n.T(service.lang, "extension-permissions.appointment_call", args)
		} else if ask.Request.Binding != "" {
			args["before"] = format(ask.Request.ExpectedDueAt)
			summary = i18n.T(service.lang, "extension-permissions.appointment_move", args)
		}
		if _, live := assistantwire.AppointmentCaller(ctx); !live {
			return decision{}, denied
		}
		id, err := service.Ask(ctx, summary, raw)
		return decision{pending: wire.AppointmentApprovalID(id)}, err
	}
	if strings.HasPrefix(string(approval), intentPrefix) {
		return redeemOwner(ctx, approval, ask)
	}
	if !strings.HasPrefix(string(approval), CardPrefix) {
		return decision{}, denied
	}
	record, err := service.InteractionRecord(ctx, string(approval))
	if err != nil {
		return decision{}, err
	}
	var saved proposal
	if record == nil || !time.Now().Before(record.Interaction.ExpiresAt) ||
		json.Unmarshal(record.Interaction.ToolInput, &saved) != nil || saved != ask {
		return decision{}, denied
	}
	if record.Status == "pending" {
		return decision{pending: approval}, nil
	}
	if record.Status != "resolved" || record.Resolution == nil || !record.Resolution.UserAllowed() {
		return decision{}, denied
	}
	expires := record.Interaction.ExpiresAt
	if ask.CallNow {
		if record.ResolvedAt == nil {
			return decision{}, denied
		}
		if deadline := record.ResolvedAt.Add(time.Minute); deadline.Before(expires) {
			expires = deadline
		}
	}
	return decision{expires: expires}, nil
}

func (service handler) book(ctx context.Context, request wire.AppointmentBookParams) (wire.AppointmentBooking, error) {
	var empty wire.AppointmentBooking
	request.DueAt = request.DueAt.UTC()
	request.ExpectedDueAt = request.ExpectedDueAt.UTC()
	if !request.DueAt.After(time.Now()) || request.DueAt.Nanosecond()%1000 != 0 {
		return empty, invalid
	}
	if service.quiet.Contains(request.DueAt.In(service.zone)) {
		return empty, &rpc.Error{Code: "quiet_hours", Message: "appointment falls in quiet hours"}
	}
	row, err := service.Appointment(ctx, service.owner, request.ExternalRef)
	if err != nil {
		return empty, err
	}
	approval := request.ApprovalID
	request.ApprovalID = ""
	ask := proposal{Owner: service.owner, Request: request}
	title := request.Title
	if request.Binding == "" {
		if strings.TrimSpace(title) == "" || !request.ExpectedDueAt.IsZero() || strings.IndexFunc(title, func(char rune) bool {
			return unicode.IsControl(char) || unicode.In(char, unicode.Cf, unicode.Zl, unicode.Zp)
		}) >= 0 {
			return empty, invalid
		}
		if row.Binding != "" && approval != row.Approval {
			return empty, changed
		}
	} else {
		if request.Binding != row.Binding {
			return empty, denied
		}
		if title != "" || request.ExpectedDueAt.IsZero() {
			return empty, invalid
		}
		if row.Done || row.DueAt == nil || !row.DueAt.Equal(request.ExpectedDueAt) {
			return empty, changed
		}
		ask.UpdatedAt, title = row.UpdatedAt.UTC(), row.Title
	}
	answer, err := service.consent(ctx, ask, title, approval)
	if err != nil {
		return empty, err
	}
	if answer.pending != "" {
		return wire.AppointmentBooking{State: wire.AppointmentStatePending, ApprovalID: answer.pending}, nil
	}
	if _, live := assistantwire.AppointmentCaller(ctx); !live {
		return empty, denied
	}
	deadline := answer.expires
	if request.DueAt.Before(deadline) {
		deadline = request.DueAt
	}
	if !time.Now().Before(deadline) {
		return empty, denied
	}
	ctx = db.WithAppointmentDeadline(ctx, deadline)
	if request.Binding != "" {
		err = service.change(ctx, row, &request.DueAt, false)
	} else if row.Binding == "" {
		row.Binding, row.Approval = wire.AppointmentBinding(rand.Text()), approval
		row.Title, row.DueAt, row.UpdatedAt = title, &request.DueAt, time.Now().UTC()
		err = service.create(ctx, row)
	}
	if errors.Is(err, db.ErrAppointmentDenied) {
		return empty, denied
	}
	if err != nil && !errors.Is(err, db.ErrAppointmentChanged) && !errors.Is(err, db.ErrTodoNotFound) {
		return empty, err
	}
	current, err := service.Appointment(ctx, service.owner, request.ExternalRef)
	if err == nil && (current.Binding != row.Binding && current.Approval != approval || current.DueAt == nil || !current.DueAt.Equal(request.DueAt)) {
		return empty, changed
	}
	return booking(current), err
}

func (service handler) create(ctx context.Context, row db.TodoAppointment) error {
	// N-1 expand-contract Phase A (#30273, #30994): v0.17.0 reads bookings and conflicts only through todos.
	// Once this release is the rollback floor, Phase B can skip the projection when Personal To-dos is off.
	if reminders, ok := service.Host.(personalReminders); ok {
		todo := PersonalTodo(row.Title, "", *row.DueAt)
		todo.Appointment = &row
		return reminders.Insert(ctx, todo)
	}
	return service.Transaction(ctx, func(tx pgx.Tx) error {
		return db.CreateAppointmentTx(ctx, tx, row)
	})
}

func (service handler) change(ctx context.Context, row db.TodoAppointment, due *time.Time, finish bool) error {
	if row.TodoID == "" {
		return service.Transaction(ctx, func(tx pgx.Tx) error {
			return db.ChangeStandaloneAppointmentTx(ctx, tx, row, due, finish)
		})
	}
	reminders, ok := service.Host.(personalReminders)
	if !ok {
		return changed
	}
	var edit *db.TodoEdit
	if finish {
		edit = &db.TodoEdit{Done: &finish}
	} else if due != nil {
		edit = &db.TodoEdit{SetDue: true, DueAt: due}
	}
	return reminders.Change(ctx, row, edit)
}

func PersonalTodo(title, notes string, due time.Time) db.TodoRow {
	var id [8]byte
	rand.Read(id[:])
	now, due := time.Now().UTC(), due.UTC()
	return db.TodoRow{ID: "todo_" + hex.EncodeToString(id[:]), Title: title, Notes: notes, CreatedAt: now,
		UpdatedAt: now, DueAt: &due, ItemType: db.ItemTypePersonal, After: []string{}}
}

func (service handler) close(ctx context.Context, occurrence wire.AppointmentOccurrence, finish bool) (wire.AppointmentBooking, error) {
	var empty wire.AppointmentBooking
	row, err := service.Appointment(ctx, service.owner, occurrence.ExternalRef)
	if err != nil {
		return empty, err
	}
	if row.Binding == "" || row.Binding != occurrence.Binding {
		return empty, denied
	}
	if row.Done || row.DueAt == nil {
		return booking(row), nil
	}
	if !row.DueAt.Equal(occurrence.ExpectedDueAt) {
		return empty, changed
	}
	if _, live := assistantwire.AppointmentCaller(ctx); !live {
		return empty, denied
	}
	err = service.change(ctx, row, nil, finish)
	if errors.Is(err, db.ErrAppointmentDenied) {
		return empty, denied
	}
	if err != nil && !errors.Is(err, db.ErrTodoNotFound) && !errors.Is(err, db.ErrAppointmentChanged) {
		return empty, err
	}
	current, err := service.Appointment(ctx, service.owner, occurrence.ExternalRef)
	if err == nil && !current.Done && current.DueAt != nil {
		return empty, changed
	}
	return booking(current), err
}
