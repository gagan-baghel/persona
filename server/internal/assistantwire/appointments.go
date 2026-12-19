package assistantwire

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	MethodAppointmentsAvailability = "appointments.availability"
	MethodAppointmentsBook         = "appointments.book"
	MethodAppointmentsCancel       = "appointments.cancel"
	MethodAppointmentsFinish       = "appointments.finish"
	MethodAppointmentsRing         = "appointments.ring"
	MethodAppointmentsStatus       = "appointments.status"
)

type AppointmentInstallation struct {
	Extension   wireids.ExtensionID `json:"extension"`
	StorageID   wireids.ExtensionID `json:"storage_id"`
	InstalledAt time.Time           `json:"installed_at"`
}

type appointmentCallerKey struct{}

type appointmentCaller struct {
	installation AppointmentInstallation
	current      func() bool
}

func WithAppointmentCaller(ctx context.Context, owner AppointmentInstallation, current func() bool) context.Context {
	return context.WithValue(ctx, appointmentCallerKey{}, appointmentCaller{owner, current})
}

func AppointmentCaller(ctx context.Context) (AppointmentInstallation, bool) {
	caller, ok := ctx.Value(appointmentCallerKey{}).(appointmentCaller)
	return caller.installation, ok && caller.current()
}
