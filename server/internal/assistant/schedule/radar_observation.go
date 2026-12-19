package schedule

import (
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// RadarTodo and RadarLinks are contract-shaped rendering inputs.
type RadarTodo = assistantwire.ScheduleRadarTodo
type RadarLinks = assistantwire.ScheduleRadarLinks

// RadarObservations renders unresolved schedule failures as failed job rows.
// AddRadar supplies the owner-only visibility filter and elapsed minutes.
func RadarObservations(failures []RadarFailure, todo func(string) (RadarTodo, bool), links RadarLinks) []prompts.MatterObservation {
	out := make([]prompts.MatterObservation, 0, len(failures))
	for _, f := range failures {
		owner, origin, title := f.Owner, f.Owner, f.Title
		link := ""
		if f.TodoID != "" && todo != nil {
			if t, ok := todo(string(f.TodoID)); ok {
				if t.Done || t.FollowedUpAt != nil && t.FollowedUpAt.After(f.At) ||
					t.ResumedAt != nil && t.ResumedAt.After(f.At) ||
					t.ProgressAt != nil && t.ProgressAt.After(f.At) {
					continue
				}
				if t.Supervisor != "" {
					owner = t.Supervisor
				}
				if t.Origin != "" {
					origin = t.Origin
				}
				if t.Title != "" {
					title = t.Title
				}
				if links.Todo != nil {
					link = links.Todo(string(t.ID))
				}
			}
		}
		if link == "" && owner != "" && links.Conversation != nil {
			link = links.Conversation(string(f.MachineID), owner)
		}
		supervisor := owner
		if links.Name != nil {
			if name := links.Name(owner); name != "" {
				supervisor = name
			}
		}
		reason := fmt.Sprintf("%s; failed_at=%s; supervisor=%s; occurrences=%d", f.Reason,
			f.At.UTC().Format(time.RFC3339), supervisor, f.Count)
		if link != "" {
			reason += "; link=" + link
		}
		out = append(out, prompts.MatterObservation{Kind: "job", ID: string(f.TodoID), Owner: owner, Origin: origin,
			Title: title, State: "failed", Reason: reason, Since: f.At})
	}
	return out
}
