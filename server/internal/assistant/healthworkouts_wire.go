package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/workouts"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The strength-training uploads' side of the root package (#7891, internal/assistant/workouts): the component on each
// use, whose route service.go's New binds, and the Host it reaches the rest of the assistant through.

// workouts is the Service's workout uploads (internal/assistant/workouts). It holds no state, so each use makes it on
// the Service, a Service a test builds as a literal too.
func (s *Service) workouts() *workouts.Component { return workouts.New(workoutsHost{s, s, s}) }

// workoutsHost is the workout uploads' Host: the Service it forwards to, held in a field (platform_host.go says why).
type workoutsHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ workouts.Host = workoutsHost{}

func (h workoutsHost) HealthWorkoutReceived(ctx context.Context, w assistantwire.StrengthWorkout) error {
	return h.s.healthWorkoutReceived(ctx, w)
}

func (h workoutsHost) HealthWorkoutReport(ctx context.Context, id, language string) (assistantwire.StrengthReportPrompt, bool, error) {
	return h.s.healthWorkoutReport(ctx, id, language)
}

func (h workoutsHost) LockedSchedule(ctx context.Context) (*schedule.Schedule, error) {
	return h.s.schedule().LockedSchedule(ctx)
}

func (h workoutsHost) SaveLocked(sc *schedule.Schedule, tasks []schedule.Task) error {
	return h.s.schedule().SaveLocked(sc, tasks)
}
