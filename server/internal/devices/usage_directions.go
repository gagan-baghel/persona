package devices

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type usageDirectionStore interface {
	UsageDirectionSpans(context.Context, time.Time, time.Time) ([]db.UsageDirectionSpan, error)
}

// directionWindow includes the current bucket. Only ten-minute resolution
// survives for a full week. Never prorate a stored bucket.
func directionWindow(now time.Time, name string) (time.Time, time.Time, bool) {
	step := time.Minute
	var length time.Duration
	switch name {
	case "8h":
		length = 8 * time.Hour
	case "24h":
		length = 24 * time.Hour
	case "7d":
		length = 7 * 24 * time.Hour
		step = 10 * time.Minute
	default:
		return time.Time{}, time.Time{}, false
	}
	end := now.Truncate(step).Add(step)
	return end.Add(-length), end, true
}

func (d *Devices) usageDirectionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/usage/directions", func(w http.ResponseWriter, r *http.Request) {
		name := cmp.Or(r.URL.Query().Get("range"), "24h")
		from, to, ok := directionWindow(time.Now(), name)
		if !ok {
			writeErr(w, http.StatusBadRequest, errors.New("range must be 8h, 24h or 7d"))
			return
		}
		out, err := d.usageDirections(r.Context(), name, from, to)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, devicewire.UsageDirectionsReply{Usage: out})
	})
}

func (d *Devices) usageDirections(ctx context.Context, name string, from, to time.Time) (devicewire.UsageDirections, error) {
	out := devicewire.UsageDirections{Range: name, From: from.Unix(), To: to.Unix(), Directions: []devicewire.UsageDirection{}}
	var spans []db.UsageDirectionSpan
	if st, ok := d.opts.Store.(usageDirectionStore); ok {
		var err error
		spans, err = st.UsageDirectionSpans(ctx, from, to)
		if err != nil {
			return out, err
		}
		out.Stored = true
	} else {
		// No durable store: memory retains totals, never raw session detail.
		for _, s := range d.usage.dirSpans([]time.Time{from, to}, true, nil) {
			spans = append(spans, db.UsageDirectionSpan{Model: s.Model, Launcher: s.Launcher, Agent: s.Agent, Total: dirSpanTokens(s)})
		}
	}
	sums := map[wireids.ConversationID]*directionSum{}
	for _, s := range spans {
		addTokens(&out.Total, s.Total)
		left := s.Total
		for _, p := range s.Parts {
			if !left.Take(p.UsageTokens) {
				// An older writer may have replaced the parent on rollback.
				s.Parts, left = nil, s.Total
				break
			}
		}
		addTokens(&out.NotSplit, left)
		if left != (devicewire.UsageTokens{}) {
			s.Parts = append(s.Parts, devicewire.UsageAllocation{UsageOwner: unassignedUsage, UsageTokens: left})
		}
		for _, p := range s.Parts {
			sum := sums[p.DirectionID]
			if sum == nil {
				sum = &directionSum{models: partSums{}, launchers: partSums{}, agents: partSums{}, roles: partSums{}}
				sums[p.DirectionID] = sum
			}
			addTokens(&sum.total, p.UsageTokens)
			sum.models.add(s.Model, p.UsageTokens)
			sum.launchers.add(s.Launcher, p.UsageTokens)
			sum.agents.add(s.Agent, p.UsageTokens)
			sum.roles.add(string(p.Role), p.UsageTokens)
		}
	}
	for id, sum := range sums {
		out.Directions = append(out.Directions, sum.direction(id))
	}
	slices.SortFunc(out.Directions, func(a, b devicewire.UsageDirection) int {
		return cmp.Or(cmp.Compare(tokensTotal(b.Total), tokensTotal(a.Total)), cmp.Compare(a.DirectionID, b.DirectionID))
	})
	return out, nil
}

type directionSum struct {
	total                            devicewire.UsageTokens
	models, launchers, agents, roles partSums
}

func (s *directionSum) direction(id wireids.ConversationID) devicewire.UsageDirection {
	parts := func(p partSums) []devicewire.UsageDirectionPart {
		out := make([]devicewire.UsageDirectionPart, 0, len(p))
		for _, v := range p {
			out = append(out, devicewire.UsageDirectionPart{Key: v.Key, Tokens: v.Tokens, Share: share(tokensTotal(v.Tokens), tokensTotal(s.total))})
		}
		slices.SortFunc(out, func(a, b devicewire.UsageDirectionPart) int {
			return cmp.Or(cmp.Compare(tokensTotal(b.Tokens), tokensTotal(a.Tokens)), cmp.Compare(a.Key, b.Key))
		})
		return out
	}
	d := devicewire.UsageDirection{DirectionID: id, Total: s.total, Models: parts(s.models), Launchers: parts(s.launchers), Agents: parts(s.agents)}
	for _, v := range parts(s.roles) {
		d.Roles = append(d.Roles, devicewire.UsageRolePart{Role: devicewire.UsageRole(v.Key), Tokens: v.Tokens})
	}
	return d
}
