// Package truth projects scoped, answerable waits for recovery and handoffs.
//
//persona:layer library
package truth

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type Host interface {
	ReadWaits(context.Context, *Projection)
}

// A zero projection is unknown. Only Read can certify a completed scan.
type Projection struct {
	cards       []prompts.RecoveryEntry
	seen        map[prompts.RecoveryEntry]bool
	ids         map[string]bool
	missing     []string
	scanned     bool
	unreachable map[string]bool
}

func Read(ctx context.Context, h Host) Projection {
	p := Projection{ids: map[string]bool{}, seen: map[prompts.RecoveryEntry]bool{}}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	h.ReadWaits(ctx, &p)
	if ctx.Err() != nil {
		p.Missing("timeout")
	}
	slices.SortStableFunc(p.cards, func(a, b prompts.RecoveryEntry) int {
		if c := strings.Compare(a.Source, b.Source); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
	p.scanned = true
	return p
}

func (p *Projection) Missing(source string) {
	if !slices.Contains(p.missing, source) {
		p.missing = append(p.missing, source)
	}
}

func (p Projection) Complete() bool { return p.scanned && len(p.missing) == 0 }
func (p Projection) Apply(d *prompts.CompactRecovery) {
	d.Waits = p.cards
	d.TimedOut = slices.Contains(p.missing, "timeout")
	d.Unknown = strings.Join(p.missing, ", ")
	if !p.scanned {
		d.Unknown = "snapshot"
	}
}

func (p *Projection) add(id, kind string, related ...string) {
	p.ids[id] = true
	for _, task := range related {
		if task != "" {
			p.ids[task] = true
		}
	}
	card := prompts.RecoveryEntry{Source: id, Text: kind}
	if !p.seen[card] {
		p.seen[card] = true
		p.cards = append(p.cards, card)
	}
}
func (p *Projection) Ask(id string, related ...string)  { p.add(id, "ask", related...) }
func (p *Projection) Plan(id string, related ...string) { p.add(id, "plan_start", related...) }
func (p *Projection) Approval(id string)                { p.add(id, "approval") }
func (p *Projection) Acceptance(id string, decision, briefing bool) {
	switch {
	case briefing:
		p.add(id, "decision_can_wait")
	case decision:
		p.add(id, "decision")
	default:
		p.add(id, "user_check")
	}
}
func (p *Projection) A2A(id, state string) {
	if state == "input_required" || state == "auth_required" {
		p.add(id, "a2a_input")
	}
}
func Pending(c proto.Session) bool {
	return c.State == proto.StateNeedsYou || c.PendingInteractions > 0
}
func (p *Projection) Worker(id string, c proto.Session, awaiting, unread bool) {
	if Pending(c) || awaiting || unread && (c.AwaitsReply || c.Work != nil && c.Work.Phase == proto.WorkBlocked && c.Work.On == proto.WaitUser) {
		p.add(id, "worker_interaction")
	}
}

// A2A reads only participant rows for an already scoped session. A full page
// cannot establish absence, even when a database returns no error.
func (p *Projection) ReadA2A(ctx context.Context, store interface {
	A2AList(context.Context, string, string, string, string, string, string, bool, *time.Time, int) ([]db.A2ARow, error)
}, owner, machine, session string, ids []string) {
	if machine == "" || session == "" {
		p.Missing("a2a")
		return
	}
	for _, state := range []string{"input_required", "auth_required"} {
		if ctx.Err() != nil {
			return
		}
		rows, err := store.A2AList(ctx, owner, machine, session, "", state, "", true, nil, 101)
		if err != nil || len(rows) >= 101 {
			p.Missing("a2a")
		}
		for _, r := range rows {
			for _, id := range ids {
				p.A2A(id, r.State)
			}
		}
	}
}

// Unreachable retains the global recovery warning and records which
// task cannot support a negative liveness decision.
func (p *Projection) Unreachable(id string) {
	p.Missing("agents")
	if p.unreachable == nil {
		p.unreachable = map[string]bool{}
	}
	p.unreachable[id] = true
}

type ParticipantReader interface {
	A2AWaitingParticipants(context.Context, []db.A2AParticipant) ([]db.A2AParticipant, error)
}

// ReadParticipants takes one consistent cut across every linked session.
func ReadParticipants[T comparable](ctx context.Context, p *Projection, st ParticipantReader, refs map[T][]string, participant func(T) db.A2AParticipant) {
	if len(refs) == 0 {
		return
	}
	ids := make(map[db.A2AParticipant][]string, len(refs))
	keys := make([]db.A2AParticipant, 0, len(refs))
	for ref, list := range refs {
		key := participant(ref)
		if key.Machine == "" || key.Session == "" || key.Owner == "" {
			p.Missing("a2a")
			continue
		}
		ids[key] = list
		keys = append(keys, key)
	}
	rows, err := st.A2AWaitingParticipants(ctx, keys)
	if err != nil {
		p.Missing("a2a")
		return
	}
	for _, row := range rows {
		for _, id := range ids[row] {
			p.add(id, "a2a_input")
		}
	}
}
