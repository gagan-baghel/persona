package assistant

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/parkwatch"
)

const (
	sigParkContactDue  = "park_contact_due"
	sigParkPRReviewDue = "park_pr_review_due"
	parkPRReviewAfter  = 72 * time.Hour
)

func parkFollowUpSignals(t Todo, now time.Time) []superviseSignal {
	p := todoParking(t)
	if p == nil || p.Handoff != nil || p.Evidence == nil || p.AgentWait != nil {
		// An Agent-owned wait owns its wake until the condition or timeout. Only parked_due may return it to its
		// supervisor early; ordinary contact and review nagging would recreate the polling pressure this avoids.
		return nil
	}
	var signals []superviseSignal
	e := p.Evidence
	if c := e.Contact; c != nil && c.Status == "sent" && !c.SentAt.IsZero() && c.Request != "" && parkwatch.SourceURL(c.URL) {
		var after time.Duration
		switch e.Kind {
		case "person_reply":
			after = 24 * time.Hour
		case "merge_review":
			after = 72 * time.Hour
		}
		if after > 0 && !now.Before(c.SentAt.Add(after)) {
			signals = append(signals, superviseSignal{Todo: t.ID, Kind: sigParkContactDue, Key: parkKey(p),
				Detail: "The recorded request is due for follow-up. Check its receipt and reassess the wait: " + c.URL})
		}
	}
	o := p.ExternalPR
	if o != nil && o.Delivers && o.URL == externalParkPRURL(p) && o.State == "open" && o.HeadOID != "" && // its own PR
		o.CurrentHeadReviewed != nil && !*o.CurrentHeadReviewed && !o.ReadySince.IsZero() &&
		o.CheckedAt.Sub(o.ReadySince) >= parkPRReviewAfter && !now.Before(o.CheckedAt) &&
		now.Sub(o.CheckedAt) <= deployRecheck+time.Minute {
		signals = append(signals, superviseSignal{Todo: t.ID, Kind: sigParkPRReviewDue, Key: parkKey(p) + "@" + o.HeadOID,
			Detail: fmt.Sprintf("The bound PR is ready and head %s still has no submitted review: %s. Ready on this head since at least %s; checked %s. Reassess the wait.",
				o.HeadOID, o.URL, o.ReadySince.Format(time.RFC3339), o.CheckedAt.Format(time.RFC3339))})
	}
	return signals
}

func parkDueExhausted(p *TaskReview, now time.Time) bool {
	return p != nil && p.Handoff == nil && !p.DueAt.IsZero() && p.DueResends >= maxParkedDueResends &&
		!now.Before(laterTime(p.DueAt, p.Until).Add(parkedDueResendAfter))
}

// The queue receipt drives retries. This separate timestamp means an input actually reached the supervisor.
func (s *Service) parkedDueDelivered(ctx context.Context, list []superviseSignal) {
	for _, g := range list {
		if g.Kind != sigParkedDue {
			continue
		}
		_, _, err := s.updateSupervision(ctx, g.Todo, func(v *Supervision) bool {
			p := v.parking()
			if p == nil || !p.DueDeliveredAt.IsZero() || g.Key != parkKey(p) && !strings.HasPrefix(g.Key, parkKey(p)+"#resend=") {
				return false
			}
			p.DueDeliveredAt = time.Now().UTC()
			return true
		})
		if err != nil {
			s.logf("task %s: confirm parked reminder delivery: %v", g.Todo, err)
		}
	}
}
