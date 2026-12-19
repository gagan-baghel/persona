package workspace

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/todo/journey"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the read views take from the rest of the assistant: the platform's base and its routes, and what they
// ask of the to-do book, the started plans, the asks and a to-do's repositories, each the root Service's member it
// names, narrowed to the values the views read (docs/server/architecture.md "The assistant root package"). The root's
// taskworkspace_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// EnsureTodosLoaded loads the to-do book if it is not yet (Service.ensureTodosLoaded).
	EnsureTodosLoaded(ctx context.Context) error
	// LoadTodoInventory loads the to-do book's inventory if it is not yet, and says whether this call loaded it
	// (Service.loadTodoInventory).
	LoadTodoInventory(ctx context.Context) (bool, error)
	// TodosUnavailable is the root's error for a to-do book that could not be loaded (errTodosUnavailable): the views
	// answer 503 with it.
	TodosUnavailable() error
	// TodosHidden are the to-dos among ids an extension may not see, by id (Service.todosHidden).
	TodosHidden(ctx context.Context, ids []string, read map[[2]string]proto.Session) map[string]bool
	// TodoViewNow is the to-do views' clock (Service.todoViewNow).
	TodoViewNow() time.Time
	// TaskNow is to-do id as the to-do book has it now; false when the book has none.
	TaskNow(id string) (TraceTask, bool)
	// QueueOf is where to-do id waits in the started plans' admission queues (Service.queueCandidatePlans).
	QueueOf(ctx context.Context, id string) []journey.QueueItem
	// ListTodoBlockers are to-do id's blockers; none without a blocker store (Service.listTodoBlockers).
	ListTodoBlockers(ctx context.Context, id string) ([]db.TodoBlockerRow, error)
	// RunSessions are machine's sessions among want, for the runs a journey observes (Service.todoRunSessions).
	RunSessions(ctx context.Context, machine string, want map[string]bool) ([]proto.Session, error)
	// AskWaiting says whether to-do task waits on the owner's answer, and since when: an open decision or a pending
	// outside backing on it, else an open ask of the owner it holds. A task the Host did not hand out is read from the
	// to-do book by its id; one the book does not have waits on no one.
	AskWaiting(ctx context.Context, task TraceTask) (bool, time.Time)
	// Neighbors are to-do task's current one-hop relations, sorted by id. A task the Host did not hand out is read
	// from the to-do book by its id; one the book does not have has none.
	Neighbors(task TraceTask) []TraceTask
	// MergeTrainTasks are the open, uncancelled to-dos with an observed PR, copied from the to-do book.
	MergeTrainTasks() []MergeTrainTask
	// PRExclusions are the PR keys each of the to-dos ids links in a role other than delivery, by to-do.
	PRExclusions(ctx context.Context, ids []string) (map[string]map[string]bool, error)
}

// Component is the Task Workspace's read views on a Host. It holds no state of its own: the to-dos, plans and asks are
// read through the Host at each call.
type Component struct {
	host Host
}

// New is the read views on h.
func New(h Host) *Component { return &Component{host: h} }
