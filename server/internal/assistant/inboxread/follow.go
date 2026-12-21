package inboxread

import (
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// FollowView is the immutable slice of a listed Inbox item the follow-up and briefing
// projections read. The root's read owner builds one under the book lock from a
// listed snapshot; this package never sees the mutable item or the book. Its fields
// are unexported so the application-record ratchet counts no exported record here;
// NewFollowView is the only constructor and the projections are pure.
type FollowView struct {
	id            string
	title         string
	where         string
	now           string
	open          bool
	followUpAsk   bool
	checkDue      bool
	follow        *assistantwire.InboxFollow
	handlingSince *time.Time
}

// NewFollowView captures the follow-up fields of one listed item. The root passes the
// state-key booleans it owns (its NowFollowUpAsk/NowCheckDue constants) and independent
// copies of follow and handlingSince.
func NewFollowView(id, title, where, now string, open, followUpAsk, checkDue bool, follow *assistantwire.InboxFollow, handlingSince *time.Time) FollowView {
	return FollowView{
		id: id, title: title, where: where, now: now, open: open,
		followUpAsk: followUpAsk, checkDue: checkDue, follow: follow, handlingSince: handlingSince,
	}
}

func (v FollowView) checkAt() *time.Time {
	if v.follow == nil {
		return nil
	}
	return v.follow.CheckAt
}

// SnapshotFollowing builds the main conversation's short "following" view: earliest
// check first, items without a check last, at most five rows. total counts every
// selected matter, not only the five rows. It is the pure counterpart of the root's
// snapshotFollowing and stays equivalent to it.
func SnapshotFollowing(views []FollowView, loc *time.Location) ([]prompts.SnapshotFollowing, int) {
	sorted := make([]FollowView, len(views))
	copy(sorted, views)
	sort.Slice(sorted, func(i, j int) bool {
		a, b := sorted[i].checkAt(), sorted[j].checkAt()
		switch {
		case a == nil && b != nil:
			return false
		case a != nil && b == nil:
			return true
		case a != nil && b != nil && !a.Equal(*b):
			return a.Before(*b)
		default:
			return sorted[i].id < sorted[j].id
		}
	})
	total := len(sorted)
	if len(sorted) > 5 {
		sorted = sorted[:5]
	}
	out := make([]prompts.SnapshotFollowing, 0, len(sorted))
	for _, it := range sorted {
		row := prompts.SnapshotFollowing{
			Title:       textfmt.Clip(textfmt.OneLine(it.title), 60),
			Where:       textfmt.Clip(textfmt.OneLine(it.where), 40),
			FollowUpAsk: it.followUpAsk,
			CheckDue:    it.checkDue,
		}
		if f := it.follow; f != nil {
			row.Who, row.Next = textfmt.Clip(textfmt.OneLine(f.Who), 40), textfmt.Clip(textfmt.OneLine(f.Next), 80)
			if f.CheckAt != nil {
				row.CheckAt = f.CheckAt.In(loc)
			}
		}
		out = append(out, row)
	}
	return out, total
}

// BriefSignals maps the selected following items to the briefing's immutable signals.
// Every pointer the signal carries is a fresh copy, so the briefing runner cannot
// reach the book's state.
func BriefSignals(views []FollowView) []modapi.BriefInboxSignal {
	out := make([]modapi.BriefInboxSignal, len(views))
	for i, it := range views {
		sig := modapi.BriefInboxSignal{ID: it.id, Title: it.title, Now: it.now, Open: it.open}
		if it.handlingSince != nil {
			t := *it.handlingSince
			sig.WaitingSince = &t
		}
		if f := it.follow; f != nil {
			sig.Who, sig.Next = f.Who, f.Next
			if f.CheckAt != nil {
				t := *f.CheckAt
				sig.CheckAt = &t
			}
		}
		out[i] = sig
	}
	return out
}
