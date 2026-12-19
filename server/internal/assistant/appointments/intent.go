package appointments

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
)

const intentPrefix = "intent_"

type ownerIntent struct {
	revision db.AppointmentRevision
	request  proposal
	expires  time.Time
}

var intents sync.Map

func verifiedAppointmentOwner(revision db.AppointmentRevision) bool {
	return revision.TrustedBuiltin || revision.FreshOfficial && revision.Owner.Extension == "weekly-review"
}

func AuthorizeOwner(revision db.AppointmentRevision, row db.TodoAppointment, book *wire.AppointmentBookParams, ring *wire.AppointmentRingParams) (wire.AppointmentApprovalID, func(), error) {
	if !verifiedAppointmentOwner(revision) || revision.Owner != row.Owner || revision.Version == "" || revision.UpdatedAt.IsZero() || (book == nil) == (ring == nil) {
		return "", nil, denied
	}
	var ask proposal
	if book != nil {
		if book.ApprovalID != "" || book.ExternalRef != row.Ref || book.Binding != row.Binding {
			return "", nil, denied
		}
		ask = proposal{Owner: row.Owner, Request: *book}
		ask.Request.DueAt, ask.Request.ExpectedDueAt = book.DueAt.UTC(), book.ExpectedDueAt.UTC()
		if book.Binding != "" {
			ask.UpdatedAt = row.UpdatedAt.UTC()
		}
	} else {
		if ring.Mode != wire.AppointmentRingModeManual || ring.ApprovalID != "" || ring.Occurrence.ExternalRef != row.Ref ||
			ring.Occurrence.Binding != row.Binding || row.DueAt == nil || !row.DueAt.Equal(ring.Occurrence.ExpectedDueAt) {
			return "", nil, denied
		}
		ask = callProposal(row, *ring)
	}
	id := wire.AppointmentApprovalID(intentPrefix + rand.Text())
	intents.Store(id, ownerIntent{revision, ask, time.Now().Add(time.Minute)})
	return id, func() { intents.Delete(id) }, nil
}

func redeemOwner(ctx context.Context, id wire.AppointmentApprovalID, ask proposal) (decision, error) {
	value, ok := intents.LoadAndDelete(id)
	if !ok {
		return decision{}, denied
	}
	intent := value.(ownerIntent)
	if intent.revision != db.AppointmentRevisionOf(ctx) || intent.request != ask || !time.Now().Before(intent.expires) {
		return decision{}, denied
	}
	return decision{expires: intent.expires}, nil
}
