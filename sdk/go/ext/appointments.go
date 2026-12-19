package ext

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
)

func (h *Hub) AppointmentsAvailability(ctx context.Context, query wire.AppointmentQuery) (wire.AppointmentAvailability, error) {
	return callHub[wire.AppointmentAvailability](ctx, h, "appointments.availability", query)
}

func (h *Hub) AppointmentsBook(ctx context.Context, request wire.AppointmentBookParams) (wire.AppointmentBooking, error) {
	return callHub[wire.AppointmentBooking](ctx, h, "appointments.book", request)
}

func (h *Hub) AppointmentsCancel(ctx context.Context, occurrence wire.AppointmentOccurrence) (wire.AppointmentBooking, error) {
	return callHub[wire.AppointmentBooking](ctx, h, "appointments.cancel", occurrence)
}

func (h *Hub) AppointmentsFinish(ctx context.Context, occurrence wire.AppointmentOccurrence) (wire.AppointmentBooking, error) {
	return callHub[wire.AppointmentBooking](ctx, h, "appointments.finish", occurrence)
}

func (h *Hub) AppointmentsRing(ctx context.Context, request wire.AppointmentRingParams) (wire.AppointmentRingResult, error) {
	return callHub[wire.AppointmentRingResult](ctx, h, "appointments.ring", request)
}

func (h *Hub) AppointmentsStatus(ctx context.Context, request wire.AppointmentStatusParams) (wire.AppointmentCallStatus, error) {
	return callHub[wire.AppointmentCallStatus](ctx, h, "appointments.status", request)
}
