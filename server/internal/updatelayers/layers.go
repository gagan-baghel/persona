// Package updatelayers merges the hub's own update state, each manager's switch object and each node's deploy state
// into one status (docs/assistant/manager-handover.md §11, "Status layers schema"). It is pure: the hub gathers the
// inputs and forwards the result, so the hub package stays a communication center. The shapes it makes are contracts,
// in assistantwire (update_layers.go); this package keeps the merge and the projections. The wire view
// (assistantwire.RedactedUpdateLayers, from Redact) has codes and counts only; titles and refs come from
// assistantwire.UpdateLayers, of which only the authorized detail returns an item (Find).
//
//persona:layer library
package updatelayers

import (
	"reflect"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The layers an item can belong to.
const (
	LayerHub     = "hub"
	LayerManager = "manager"
	LayerNode    = "node"
)

// The item id of the hub's own layer.
const HubID = "hub"

// The state closed set (manager-handover.md §11, "Status layers schema"). A state outside it is shown as blocked with an "other" blocker.
const (
	StateNotNeeded  = assistantwire.SwitchNotNeeded
	StatePending    = assistantwire.SwitchPending
	StatePreparing  = assistantwire.SwitchPreparing
	StateWaiting    = assistantwire.SwitchWaiting
	StateDraining   = assistantwire.SwitchDraining
	StateSwitching  = assistantwire.SwitchSwitching
	StateConfirming = assistantwire.SwitchConfirming
	StateSwitched   = assistantwire.SwitchSwitched
	StateRolledBack = assistantwire.SwitchRolledBack
	StateFailed     = assistantwire.SwitchFailed
	StateBlocked    = assistantwire.SwitchBlocked
)

// blockerOther is the code of a blocker the hub does not know: clients show an unknown code as "other".
const blockerOther = "other"

// maxRefs caps the refs one blocker carries (manager-handover.md §11: at most 5).
const maxRefs = 5

// overall ranks the states: the overall state is the most severe item's, so a failure is never hidden by a success.
var overallRank = map[assistantwire.SwitchState]int{
	StateNotNeeded: 0, StateSwitched: 1, StatePending: 2, StatePreparing: 3, StateWaiting: 4, StateDraining: 5,
	StateConfirming: 6, StateSwitching: 7, StateBlocked: 8, StateRolledBack: 9, StateFailed: 10,
}

// blockerCodes is the closed set of blocker codes (manager-handover.md §11, "Blocker codes").
var blockerCodes = map[string]bool{
	"conversation_turn": true, "conversation_needs_you": true, "conversation_compaction": true,
	"machine_redeploying": true, "machine_unreachable": true, "hub_request": true, "node_request": true,
	"hub_event_backlog": true, "extension_request": true, "extension_busy": true, "extension_live_view": true, "voice_call": true,
	"task_starting": true, "schedule_sending": true, "channel_answer": true, "work_triage": true,
	"handover_drain": true, "schema_incompatible": true, "snapshot_unsupported": true, "hub_epoch_ahead": true,
	"legacy_runners": true, "node_handover": true, blockerOther: true,
}

// degradationCodes is the closed set of §9 degradations (manager-handover.md §11, "Degradation codes").
var degradationCodes = map[string]bool{
	"voice_deferred": true, "voice_cut": true, "takeback_hold_exceeded": true, "crash_extensions_restarted": true,
	"child_extensions_restarted": true, "stage_b_failed": true, "epoch_fence_absent": true, "fallback_restart": true,
}

// hubStates maps the hub's update states (hub/selfupdate.go) onto the state closed set.
var hubStates = map[string]assistantwire.SwitchState{
	"idle": StateNotNeeded, "checking": StatePending, "available": StatePending,
	"downloading": StatePreparing, "resolving": StatePreparing, "building": StatePreparing,
	"backing_up": StatePreparing, "applying_backup": StatePreparing, "installing": StatePreparing,
	"waiting_idle": StateWaiting, "restarting": StateSwitching, "confirming": StateConfirming,
	"updated": StateSwitched, "rolled_back": StateRolledBack, "failed": StateFailed,
}

// deployStates maps a node's deploy phase (devices/deploy.go, deploy_legacy.go) onto the state closed set.
var deployStates = map[string]assistantwire.SwitchState{
	"transferring": StatePreparing, "waiting_idle": StateWaiting, "switching": StateSwitching,
}

// HubInput is the hub's own update, as NewHubInput makes it.
type HubInput struct {
	state    string
	from, to assistantwire.SwitchVersion
	busy     []assistantwire.SwitchRef
	degraded []string
}

// NewHubInput is the hub's own update: its state (hub/selfupdate.go's), the versions it moves between, the
// conversations the restart would interrupt (busy) and the §9 paths this update took (degraded).
func NewHubInput(state string, from, to assistantwire.SwitchVersion, busy []assistantwire.SwitchRef, degraded []string) HubInput {
	return HubInput{state: state, from: from, to: to, busy: busy, degraded: degraded}
}

// ManagerInput is one manager on the roster, as NewManagerInput makes it.
type ManagerInput struct {
	id, name string
	online   bool
	sw       *assistantwire.SwitchStatus
}

// NewManagerInput is one manager on the roster. sw is nil when the manager sent no switch object (an older build).
func NewManagerInput(id, name string, online bool, sw *assistantwire.SwitchStatus) ManagerInput {
	return ManagerInput{id: id, name: name, online: online, sw: sw}
}

// NodeInput is one computer's deploy state, as NewNodeInput makes it.
type NodeInput struct {
	id, name      string
	deployPhase   string
	legacyRunners int
}

// NewNodeInput is one computer's deploy state (proto.Machine.DeployPhase, LegacyRunners).
func NewNodeInput(id, name, deployPhase string, legacyRunners int) NodeInput {
	return NodeInput{id: id, name: name, deployPhase: deployPhase, legacyRunners: legacyRunners}
}

// Build merges the three layers into one status. epoch and revision are the hub's; the caller keeps them and bumps
// the revision when Equal says the status changed. Items come in layer order: the hub, managers by id, nodes by id.
func Build(now time.Time, epoch string, revision int, target assistantwire.SwitchVersion, hub HubInput, managers []ManagerInput, nodes []NodeInput) assistantwire.UpdateLayers {
	items := []assistantwire.UpdateLayer{hubItem(hub)}
	ms := slices.Clone(managers)
	slices.SortFunc(ms, func(a, b ManagerInput) int { return compareIDs(a.id, b.id) })
	for _, m := range ms {
		items = append(items, managerItem(m))
	}
	ns := slices.Clone(nodes)
	slices.SortFunc(ns, func(a, b NodeInput) int { return compareIDs(a.id, b.id) })
	for _, n := range ns {
		items = append(items, nodeItem(n))
	}
	return assistantwire.UpdateLayers{Epoch: epoch, Revision: revision, GeneratedAt: now, Target: target, Overall: overall(items), Items: items}
}

func compareIDs(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func hubItem(in HubInput) assistantwire.UpdateLayer {
	it := assistantwire.UpdateLayer{Layer: LayerHub, ID: HubID, Name: HubID, State: StateNotNeeded, From: in.from, To: in.to,
		Degraded: knownDegradations(in.degraded)}
	if s, ok := hubStates[in.state]; ok {
		it.State = s
	} else {
		it.State = StateBlocked
		it.Blockers = append(it.Blockers, assistantwire.SwitchBlock{Code: blockerOther, Count: 1})
	}
	if n := len(in.busy); n > 0 {
		it.Blockers = append(it.Blockers, assistantwire.SwitchBlock{Code: "conversation_turn", Count: n, Refs: capRefs(in.busy)})
	}
	return it
}

func managerItem(in ManagerInput) assistantwire.UpdateLayer {
	it := assistantwire.UpdateLayer{Layer: LayerManager, ID: assistantwire.UpdateLayerID(in.id), Name: in.name}
	switch {
	case !in.online:
		it.State = StateBlocked
		it.Blockers = []assistantwire.SwitchBlock{{Code: blockerOther, Count: 1}}
		it.Error = &assistantwire.UpdateLayerError{Code: "offline", Message: "the manager is not connected to the hub"}
	case in.sw == nil:
		it.State = StateNotNeeded
		it.Error = &assistantwire.UpdateLayerError{Code: "no_switch_report", Message: "the manager sent no switch object (an older build)"}
	default:
		s := in.sw
		it.State = switchState(s.State)
		it.Since = s.Since
		it.Deadline = s.Deadline
		it.To = s.Target
		it.Degraded = knownDegradations(s.Degraded)
		for _, b := range s.Blockers {
			it.Blockers = append(it.Blockers, assistantwire.SwitchBlock{Code: blockerCode(b.Code), Count: b.Count, Refs: capRefs(b.Refs)})
		}
		if it.State == StateBlocked && len(it.Blockers) == 0 {
			// An unknown state is blocked, and says so with an other blocker rather than no reason at all.
			it.Blockers = []assistantwire.SwitchBlock{{Code: blockerOther, Count: 1}}
		}
	}
	return it
}

func nodeItem(in NodeInput) assistantwire.UpdateLayer {
	it := assistantwire.UpdateLayer{Layer: LayerNode, ID: assistantwire.UpdateLayerID(in.id), Name: in.name, State: StateNotNeeded}
	if in.deployPhase != "" {
		if s, ok := deployStates[in.deployPhase]; ok {
			it.State = s
		} else {
			it.State = StateBlocked
			it.Blockers = append(it.Blockers, assistantwire.SwitchBlock{Code: blockerOther, Count: 1})
		}
	}
	if in.legacyRunners > 0 {
		it.Blockers = append(it.Blockers, assistantwire.SwitchBlock{Code: "legacy_runners", Count: in.legacyRunners})
	}
	return it
}

// switchState maps a manager's reported state; one outside the closed set is blocked, not guessed at.
func switchState(s assistantwire.SwitchState) assistantwire.SwitchState {
	if overallRank[s] > 0 || s == StateNotNeeded {
		return s
	}
	return StateBlocked
}

func blockerCode(c string) string {
	if blockerCodes[c] {
		return c
	}
	return blockerOther
}

func knownDegradations(codes []string) []string {
	var out []string
	for _, c := range codes {
		if degradationCodes[c] && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func capRefs(refs []assistantwire.SwitchRef) []assistantwire.SwitchRef {
	if len(refs) > maxRefs {
		refs = refs[:maxRefs]
	}
	return slices.Clone(refs)
}

func overall(items []assistantwire.UpdateLayer) assistantwire.SwitchState {
	out := StateNotNeeded
	for _, it := range items {
		if overallRank[it.State] > overallRank[out] {
			out = it.State
		}
	}
	return out
}

// Redact is the wire projection: codes and counts only, no titles, refs or messages.
func Redact(l assistantwire.UpdateLayers) assistantwire.RedactedUpdateLayers {
	out := assistantwire.RedactedUpdateLayers{Epoch: l.Epoch, Revision: l.Revision, GeneratedAt: l.GeneratedAt, Target: l.Target,
		Overall: l.Overall, Items: make([]assistantwire.RedactedUpdateLayer, 0, len(l.Items))}
	for _, it := range l.Items {
		r := assistantwire.RedactedUpdateLayer{Layer: it.Layer, ID: it.ID, Name: it.Name, State: it.State, From: it.From, To: it.To,
			Since: it.Since, Deadline: it.Deadline, Degraded: slices.Clone(it.Degraded)}
		for _, b := range it.Blockers {
			r.Blockers = append(r.Blockers, assistantwire.RedactedSwitchBlock{Code: b.Code, Count: b.Count})
		}
		if it.Error != nil {
			r.Error = &assistantwire.RedactedUpdateLayerError{Code: it.Error.Code}
		}
		out.Items = append(out.Items, r)
	}
	return out
}

// Find returns the item with id, with its titles and refs: the authorized detail.
func Find(l assistantwire.UpdateLayers, id string) (assistantwire.UpdateLayer, bool) {
	for _, it := range l.Items {
		if string(it.ID) == id {
			return it, true
		}
	}
	return assistantwire.UpdateLayer{}, false
}

// Equal says whether two snapshots say the same, ignoring when they were generated and their revision. The caller
// bumps the revision when they differ.
func Equal(a, b assistantwire.UpdateLayers) bool {
	a.GeneratedAt, b.GeneratedAt = time.Time{}, time.Time{}
	a.Revision, b.Revision = 0, 0
	return reflect.DeepEqual(a, b)
}

// Since keeps when each item entered its current state, for items whose source does not say (the hub's, a node's).
// Stamp fills Since on every item that has none: the time the item took its present state.
type Since struct {
	at map[string]sinceEntry
}

type sinceEntry struct {
	state assistantwire.SwitchState
	since time.Time
}

// Stamp sets Since on each item lacking one, keeping the time an item has been in its state.
func (s *Since) Stamp(items []assistantwire.UpdateLayer, now time.Time) {
	if s.at == nil {
		s.at = map[string]sinceEntry{}
	}
	seen := map[string]bool{}
	for i := range items {
		it := &items[i]
		key := it.Layer + "/" + string(it.ID)
		seen[key] = true
		prev, ok := s.at[key]
		if !ok || prev.state != it.State {
			prev = sinceEntry{state: it.State, since: now}
			s.at[key] = prev
		}
		if it.Since.IsZero() {
			it.Since = prev.since
		}
	}
	for key := range s.at {
		if !seen[key] {
			delete(s.at, key)
		}
	}
}

// RedactSwitch projects a manager's switch object onto the wire: its state, its degradations and its blockers' codes
// and counts. Titles and refs never leave through it.
func RedactSwitch(s assistantwire.SwitchStatus) assistantwire.RedactedSwitchStatus {
	out := assistantwire.RedactedSwitchStatus{State: switchState(s.State), Since: s.Since, Deadline: s.Deadline,
		Target: s.Target, Degraded: knownDegradations(s.Degraded)}
	for _, b := range s.Blockers {
		out.Blockers = append(out.Blockers, assistantwire.RedactedSwitchBlock{Code: blockerCode(b.Code), Count: b.Count})
	}
	return out
}

// Summarize lists each item's result, as a history record keeps it.
func Summarize(l assistantwire.UpdateLayers) []assistantwire.UpdateLayerSummary {
	out := make([]assistantwire.UpdateLayerSummary, 0, len(l.Items))
	for _, it := range l.Items {
		out = append(out, assistantwire.UpdateLayerSummary{Layer: it.Layer, ID: it.ID, State: it.State, Degraded: slices.Clone(it.Degraded)})
	}
	return out
}
