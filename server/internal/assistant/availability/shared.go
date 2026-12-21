package availability

// What the metrics use of the root package's own words, here so they do not reach back for them: two strings the
// recorded events carry, which must read as the root writes them, and the three numbers a set of waits is reported
// as. Each is a copy of the root's, which keeps its own.

// reviewAccepted is the verdict a task_review that accepted a task writes, as the recorded task_reviewed event
// carries it. The root's supervise.go has it.
const reviewAccepted = "accepted"

// reviewRework is the verdict a task_review that sends a task back writes. The root's supervise.go has it.
const reviewRework = "rework"

// todoReopenedEvent is the work event a done to-do being reopened writes, whichever way. The root's
// agents_work_wrong_done.go has it, with what its detail says.
const todoReopenedEvent = "todo_reopened"

// waitStats is how long a set of waits took: how many, the median and the 90th percentile, as the read has always
// written them. The root's agents_routes.go has the work stats' own.
type waitStats struct {
	N      int     `json:"n"`
	Median float64 `json:"median_seconds"`
	P90    float64 `json:"p90_seconds"`
}
