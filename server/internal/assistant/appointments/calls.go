package appointments

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/db"
)

func (service handler) active(ctx context.Context, occurrence wire.AppointmentOccurrence) (db.TodoAppointment, error) {
	row, err := service.Appointment(ctx, service.owner, occurrence.ExternalRef)
	if err != nil {
		return row, err
	}
	if row.Binding == "" || row.Binding != occurrence.Binding {
		return row, denied
	}
	if row.Done || row.DueAt == nil || !row.DueAt.Equal(occurrence.ExpectedDueAt) {
		return row, changed
	}
	return row, nil
}

func (service handler) locked(ctx context.Context, row db.TodoAppointment, operation func(pgx.Tx) error) error {
	err := service.Transaction(ctx, func(tx pgx.Tx) error {
		if err := db.LockAppointmentTx(ctx, tx, row); err != nil {
			return err
		}
		return operation(tx)
	})
	switch {
	case errors.Is(err, db.ErrAppointmentDenied):
		return denied
	case errors.Is(err, db.ErrAppointmentChanged), errors.Is(err, db.ErrTodoNotFound):
		return changed
	}
	return err
}

func (service handler) status(ctx context.Context, request wire.AppointmentStatusParams) (wire.AppointmentCallStatus, error) {
	var result wire.AppointmentCallStatus
	row, err := service.active(ctx, request.Occurrence)
	if err != nil {
		return result, err
	}
	err = service.locked(ctx, row, func(tx pgx.Tx) error {
		var state string
		err := tx.QueryRow(ctx, `SELECT c.state FROM appointment_call_receipts r JOIN urgent_calls c ON c.id = r.call_id
			WHERE r.binding = $1 AND r.due_at = $2 AND r.receipt = $3`,
			row.Binding, row.DueAt, request.Receipt).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		result.Found = true
		switch state {
		case urgentcall.CallRinging:
			result.State = wire.AppointmentCallStateRinging
		case urgentcall.CallAnswered:
			result.State = wire.AppointmentCallStateAnswered
		case urgentcall.CallEnded:
			result.State = wire.AppointmentCallStateEnded
		default:
			result.State = wire.AppointmentCallStateMissed
		}
		return nil
	})
	if err != nil {
		return wire.AppointmentCallStatus{}, err
	}
	return result, nil
}

func previousRing(ctx context.Context, tx pgx.Tx, row db.TodoAppointment, approval wire.AppointmentApprovalID) (wire.AppointmentRingResult, error) {
	var result wire.AppointmentRingResult
	var state string
	err := tx.QueryRow(ctx, `SELECT r.outcome, COALESCE(r.receipt,''), COALESCE(c.state,'')
		FROM appointment_call_receipts r LEFT JOIN urgent_calls c ON c.id = r.call_id
		WHERE r.binding = $1 AND r.due_at = $2 AND r.approval_id = $3`, row.Binding, row.DueAt, approval).
		Scan(&result.Outcome, &result.Receipt, &state)
	if state == urgentcall.CallFailed {
		result.Outcome = wire.AppointmentRingOutcomeNoDevice
	}
	return result, err
}

func callProposal(row db.TodoAppointment, request wire.AppointmentRingParams) proposal {
	return proposal{Owner: row.Owner, CallNow: true, BriefHash: fmt.Sprintf("%x", sha256.Sum256([]byte(request.Brief))),
		Navigation: request.Occurrence.NavigationRef, UpdatedAt: row.UpdatedAt.UTC(),
		Request: wire.AppointmentBookParams{ExternalRef: row.Ref, Binding: row.Binding, ExpectedDueAt: row.DueAt.UTC()}}
}

func (service handler) ring(ctx context.Context, request wire.AppointmentRingParams) (wire.AppointmentRingResult, error) {
	var result wire.AppointmentRingResult
	row, err := service.active(ctx, request.Occurrence)
	if err != nil {
		return result, err
	}
	if request.Mode == wire.AppointmentRingModeAutomatic && request.ApprovalID != "" {
		return result, invalid
	}
	var answer decision
	var approvalErr error
	if request.Mode == wire.AppointmentRingModeManual {
		ask := callProposal(row, request)
		answer, approvalErr = service.consent(ctx, ask, row.Title, request.ApprovalID)
		if answer.pending != "" {
			return wire.AppointmentRingResult{Outcome: wire.AppointmentRingOutcomePending, ApprovalID: answer.pending}, approvalErr
		}
		if request.ApprovalID == "" || approvalErr != nil && strings.HasPrefix(string(request.ApprovalID), intentPrefix) {
			return result, approvalErr
		}
	}
	calls := service.Calls()
	settings, err := calls.Settings(ctx)
	if err != nil {
		return result, err
	}
	var call db.UrgentCall
	origin := callOrigin(ctx, row, request.Occurrence.NavigationRef)
	err = service.locked(ctx, row, func(tx pgx.Tx) error {
		var err error
		result, err = previousRing(ctx, tx, row, request.ApprovalID)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if approvalErr != nil {
			return approvalErr
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('persona.appointment.ring'))`); err != nil {
			return err
		}
		now := time.Now().UTC()
		if request.Mode == wire.AppointmentRingModeManual && !now.Before(answer.expires) {
			return denied
		}
		if request.Mode == wire.AppointmentRingModeAutomatic && (now.Before(*row.DueAt) || !now.Before(row.DueAt.Add(10*time.Minute))) {
			return changed
		}
		local := now.In(service.zone)
		if settings.Quiet.InQuiet(local) || service.quiet.Contains(local) {
			result.Outcome = wire.AppointmentRingOutcomeQuiet
		} else {
			call, err = admit(ctx, tx, row, origin, now)
			if err != nil {
				return err
			}
			result.Outcome = wire.AppointmentRingOutcomeBusy
			if call.ID != "" {
				result.Outcome, result.Receipt = wire.AppointmentRingOutcomeAccepted, wire.AppointmentCallReceipt(rand.Text())
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO appointment_call_receipts (binding, due_at, approval_id, outcome, receipt, call_id)
			VALUES ($1, $2, $3, $4, NULLIF($5,''), NULLIF($6,''))`, row.Binding, row.DueAt, request.ApprovalID, result.Outcome, result.Receipt, call.ID)
		return err
	})
	if err != nil {
		return wire.AppointmentRingResult{}, err
	}
	if call.ID == "" {
		return result, nil
	}
	return service.deliver(ctx, calls, origin, request.Brief, call, result)
}

func (service handler) deliver(ctx context.Context, calls *urgentcall.Component, origin appointmentOrigin, brief string, call db.UrgentCall, result wire.AppointmentRingResult) (wire.AppointmentRingResult, error) {
	delivery, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if origin.review != "" && call.Conversation == "" && brief != "" {
		call.MachineID, call.Conversation = service.StartConversation(delivery, origin.review, call.Body, brief, call.CreatedAt)
		if call.Conversation != "" {
			err := service.Transaction(delivery, func(tx pgx.Tx) error {
				_, err := tx.Exec(delivery, `UPDATE urgent_calls SET machine_id = $2, conversation = $3 WHERE id = $1`, call.ID, call.MachineID, call.Conversation)
				return err
			})
			if err != nil {
				return result, err
			}
		}
	}
	if calls.RingAccepted(delivery, service.Store, &call).Devices == 0 {
		result.Outcome = wire.AppointmentRingOutcomeNoDevice
	}
	return result, nil
}

func admit(ctx context.Context, tx pgx.Tx, row db.TodoAppointment, origin appointmentOrigin, now time.Time) (db.UrgentCall, error) {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM urgent_calls WHERE state IN ($1,$2) AND rang_at > $3)`,
		urgentcall.CallRinging, urgentcall.CallAnswered, now.Add(-urgentcall.ReviewBusy)).Scan(&busy)
	if err != nil || busy {
		return db.UrgentCall{}, err
	}
	call := origin.newCall(row, now)
	if origin.review == "" {
		return call, db.InsertUrgentCallTx(ctx, tx, call)
	}
	err = tx.QueryRow(ctx, `SELECT c.machine_id, c.conversation FROM appointment_call_receipts r JOIN urgent_calls c ON c.id = r.call_id
		WHERE r.binding = $1 AND c.created_at >= $2 AND c.conversation <> '' ORDER BY c.created_at DESC, c.id DESC LIMIT 1`,
		row.Binding, now.Add(-urgentcall.ReviewReuse)).Scan(&call.MachineID, &call.Conversation)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return db.UrgentCall{}, err
	}
	return call, db.InsertUrgentCallTx(ctx, tx, call)
}
