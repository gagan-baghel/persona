package organization

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	sourceSpawned        = "spawned"
	reviewPending        = "pending_review"
	reviewNeedsUser      = "needs_user"
	autoRunning          = "running"
	admissionSampleFresh = 30 * time.Second
)

// Agent is one todo-agent binding.
type Agent interface {
	MachineID() string
	SessionID() string
	LinkedAt() time.Time
	Title() string
	StartError() string
	Source() string
	Via() string
	Active() bool
}

// Task is the read-only todo facts used by the projection.
type Task interface {
	ID() string
	Title() string
	UpdatedAt() time.Time
	PlanID() string
	DirectionID() string
	Project() string
	StartError() string
	Agents() []Agent
	HasSupervision() bool
	Supervisor() string
	DoneWhen() []string
	SupervisionUpdatedAt() time.Time
	ReviewState() string
	ReviewPending() bool
	AutoReviewRunning() bool
	ReviewEvents() (times []time.Time, verdicts []string)
	AutoReviewTimes() (started time.Time, ended *time.Time, state string)
	OwnerDecision() (source string, at time.Time, live bool)
	Planned() bool
	DirectionIdle() bool
}

// Tree is the already loaded direction tree.
type Tree interface {
	OpenIDs() []string
	Tasks() map[string]Task
	State(id string) string
	Section(id string) string
	LeaderAgent(task Task) ([2]string, bool)
	ParseLeaderRef(ref string) (machine, session string, ok bool)
}

// BriefLink is one continuation edge.
type BriefLink interface {
	Brief() string
	Continues() string
	At() time.Time
}

// Acceptance is one open owner-decision round.
type Acceptance interface {
	Todo() string
	Machine() string
	Session() string
	AskedAt() time.Time
	P0() bool
}

// Host is the read-only assistant surface needed by this projection.
type Host interface {
	Config() (main, mainMachine, machine string)
	OwnerName() string
	Location() *time.Location
	WebBase() string
	Conversation(id string) (title, machine string)
	DirectionNames() map[string]string
	BriefLinks() (map[string]string, map[string]map[string]BriefLink)
	Initial() (map[[2]string]proto.Session, map[string][]proto.Session, map[string]error)
	StorePlanPresets(ctx context.Context, ids []string) map[string]string
	Tree() Tree
	Leads() []string
	Canonical(string) string
	SupervisorSeats() ([]supervisionstore.Record, map[string]string)
	ResolveTaskScope(task Task) (scope, raw, status, reason, source string)
	Direction(id string) (current bool, machine, project string, at time.Time)
	ReadMachine(machine string) ([]proto.Session, error)
	ListDevices() ([]assistantwire.Device, error)
	ListInteractions() ([]proto.Interaction, error)
	Admission() (assistantwire.AdmissionSettings, map[string]int, map[string]int, bool)
	MachineFreshness(machine string, device assistantwire.Device, now time.Time) (fleet bool, shownUntil, previousConnection, connectedAt time.Time, sample *proto.MetricSample, silent bool)
	DirectionRunning(direction string) int
	DirectionCap(direction, project string, cfg assistantwire.AdmissionSettings) int
	WorkingSessions(machine string) (count int, ok bool)
	MachineLimit(machine string, cfg assistantwire.AdmissionSettings) int
	RemoteSessionListComplete() bool
	BriefCriteria(todo string) ([]string, bool)
	Transcript(ctx context.Context, machine, session string, before int) (items []proto.Item, partial, more bool, hasMore *bool, err error)
	SessionState(session proto.Session) string
	DayStart(time.Time) time.Time
	AwaitingAcceptance(ctx context.Context) []Acceptance
}

type orgSubagent struct {
	parent [2]string
	info   proto.Subagent
}

type orgWork struct {
	key           [2]string
	node          *node
	scope         string
	scopeStatus   availability
	scopeConflict bool
	candidates    map[[2]string]map[string]bool
	todoIDs       []string
	session       *proto.Session
	subagent      *proto.Subagent
}

type organizationBuild struct {
	s               Host
	ctx             context.Context
	now             time.Time
	cfg             settings
	tb              Tree
	tasks           map[string]Task
	names           map[string]string
	titles          map[string]string
	briefOf         map[string]string
	briefLinks      map[string]map[string]BriefLink
	sessions        map[[2]string]proto.Session
	subagents       map[[2]string]orgSubagent
	subagentParents map[[2]string]map[[2]string]bool
	lists           map[string][]proto.Session
	listErrors      map[string]error
	attempted       map[string]bool
	devices         map[string]assistantwire.Device
	deviceListErr   error
	machineFresh    map[string]availability
	machineClaims   map[string]int
	directionClaims map[string]int
	admission       assistantwire.AdmissionSettings
	acceptLoaded    bool
	interactions    []proto.Interaction
	interactionErr  error
	nodeOrder       []*node
	nodeByID        map[string]*node
	work            map[[2]string]*orgWork
	modelByNode     map[string][]modelObservation
	modelRead       map[string]availability
	presetByTodo    map[string]string
	supersededBy    map[string]string
	web             string
}

func (b *organizationBuild) openIDs() []string { return b.tb.OpenIDs() }

// RuntimeState exposes the pure state mapping to the root's compatibility wrapper.
func RuntimeState(session *proto.Session, sub *proto.Subagent, task Task, key [2]string, fresh availability, acceptLoaded bool, stateOf func(proto.Session) string) (*string, string, availability) {
	return orgRuntimeState(session, sub, task, key, fresh, acceptLoaded, stateOf)
}

// Build assembles one read-only snapshot.
func Build(ctx context.Context, h Host, now time.Time) snapshot {
	now = now.UTC()
	of, on := h.BriefLinks()
	sessions, initialLists, initialErrors := h.Initial()
	mainID, mainMachine, machineID := h.Config()
	b := &organizationBuild{
		s: h, ctx: ctx, now: now,
		cfg: settings{main: mainID, mainMachine: mainMachine, machine: machineID},
		tb:  h.Tree(), tasks: h.Tree().Tasks(), names: h.DirectionNames(), titles: map[string]string{},
		briefOf: of, briefLinks: on, sessions: sessions,
		subagents: map[[2]string]orgSubagent{}, subagentParents: map[[2]string]map[[2]string]bool{},
		lists: map[string][]proto.Session{}, listErrors: initialErrors, attempted: map[string]bool{},
		devices: map[string]assistantwire.Device{}, machineFresh: map[string]availability{},
		machineClaims: map[string]int{}, directionClaims: map[string]int{},
		nodeByID: map[string]*node{}, work: map[[2]string]*orgWork{},
		modelByNode: map[string][]modelObservation{}, modelRead: map[string]availability{},
		presetByTodo: map[string]string{}, supersededBy: map[string]string{}, web: h.WebBase(),
	}
	for machine, list := range initialLists {
		b.lists[machine] = list
		b.attempted[machine] = true
	}
	for _, task := range b.tasks {
		for _, agent := range task.Agents() {
			if !agent.Active() {
				continue
			}
			machine := b.s.Canonical(agent.MachineID())
			if !b.attempted[machine] {
				b.attempted[machine] = true
			}
		}
	}
	b.admission, b.machineClaims, b.directionClaims, b.acceptLoaded = h.Admission()
	b.indexSubagents()
	b.makeSupervisorNodes()
	b.makeWorkNodes()
	b.readMachineSources()
	b.attachWorkNodes()
	b.breakParentCycles()
	b.readModelSources()
	b.finishWorkNodes()
	b.finishSupervisorNodes()
	loc := h.Location()
	out := snapshot{
		GeneratedAt: now, Day: now.In(loc).Format(time.DateOnly), TimeZone: loc.String(),
		OpenTodos: b.openTodos(), Machines: b.machines(), ModelsToday: b.modelsToday(), P0Paths: b.p0Paths(),
	}
	out.Nodes = make([]node, 0, len(b.nodeOrder))
	for _, n := range b.nodeOrder {
		out.Nodes = append(out.Nodes, *n)
	}
	return out
}

// Compatibility names keep the moved implementation and root aliases small.
type orgAvailability = availability
type orgField[T any] = field[T]
type orgLink = link
type orgReviewSummary = reviewSummary
type orgConcurrency = concurrency
type orgNode = node
type orgOpenTodo = openTodo
type orgMachine = machine
type orgModelObservation = modelObservation
type orgModelDay = modelDay
type orgP0Item = p0Item
type orgP0Snapshot = p0Snapshot
type orgSnapshot = snapshot

const (
	orgAvailable     = Available
	orgUnknown       = Unknown
	orgOffline       = Offline
	orgStale         = Stale
	orgNotApplicable = NotApplicable
)

// Exported construction helpers for the root compatibility layer.
func Observed(status, reason, source string, at *time.Time) availability {
	return observed(status, reason, source, at)
}
func Value[T any](v T, source string, at *time.Time) field[T] { return fieldValue(v, source, at) }
func NoValue[T any](status, reason, source string) field[T] {
	return noFieldValue[T](status, reason, source)
}
func Time(at time.Time) *time.Time { return timePtr(at) }
func String(v string) *string      { return stringPtr(v) }

func orgValue[T any](v T, source string, at *time.Time) field[T] {
	return fieldValue(v, source, at)
}
func orgNoValue[T any](status, reason, source string) field[T] {
	return noFieldValue[T](status, reason, source)
}

var (
	orgObserved = observed

	orgTime   = timePtr
	orgString = stringPtr
)
