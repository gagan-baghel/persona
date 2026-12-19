package appointments

import (
	"context"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
)

type appointmentOrigin struct {
	review assistantwire.WeeklyReviewID
}

func callOrigin(ctx context.Context, row db.TodoAppointment, navigation wire.AppointmentRef) appointmentOrigin {
	revision := db.AppointmentRevisionOf(ctx)
	if verifiedAppointmentOwner(revision) && revision.Owner == row.Owner && row.Owner.Extension == "weekly-review" {
		if navigation == "" {
			navigation = row.Ref
		}
		if extwire.ValidReviewWeek(navigation.String()) {
			return appointmentOrigin{review: assistantwire.WeeklyReviewID(navigation)}
		}
	}
	return appointmentOrigin{}
}

func (origin appointmentOrigin) newCall(row db.TodoAppointment, now time.Time) db.UrgentCall {
	if origin.review != "" {
		return urgentcall.NewAppointmentCall(origin.review, row.Title, now)
	}
	return urgentcall.NewExtensionAppointmentCall(row, now)
}
