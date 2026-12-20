package assistantwire

// Wave 2 W2-S3 (#34745, Refs #34278) gives a task its own conversation-rounds read at
// GET /api/v1/tasks/{id}/rounds. It returns the same {rounds,more} page the legacy
// GET /api/v1/todos/{id}/timeline has always returned, so the two timeline-shaped reads no
// longer collide: GET /api/v1/tasks/{id}/timeline stays the task's lifecycle event stream
// (TaskTimeline). The rounds page is served by the same manager handler and pager as the
// /todos route; a manager names CapabilityTaskRounds in its hello when it serves it.
const (
	// CapabilityTaskRounds distinguishes a Manager that serves GET /api/v1/tasks/{id}/rounds.
	CapabilityTaskRounds = "tasks_rounds_v1"

	// RouteTaskRounds is the conversation-rounds page of one task.
	RouteTaskRounds = "GET /api/v1/tasks/{id}/rounds"
)

// TaskRounds is the paged conversation rounds of one task: the same wire shape as TodoTimeline
// ({rounds,more}), named for the canonical /tasks/{id}/rounds route. Rounds are oldest first
// inside a page; `more` is written only when earlier rounds remain.
type TaskRounds struct {
	Rounds []TodoRound `json:"rounds"`
	More   bool        `json:"more,omitempty"`
}

func init() {
	Routes = appendRoutesUnique(Routes, RouteTaskRounds)
}
