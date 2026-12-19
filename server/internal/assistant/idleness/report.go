// Package idleness collects runtime activity diagnostics used before restarting the manager.
//
//persona:layer library
package idleness

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
)

// Code names one reason a manager is not idle. The set is closed (docs/assistant/manager-handover.md, "Blocker
// codes"): a new code is added there first, and a client shows an unknown one as "other".
type Code struct{ value string }

// String returns the stable diagnostic code.
func (c Code) String() string { return c.value }

// The manager-layer codes that idle reports today.
var (
	ConversationTurn       = Code{value: "conversation_turn"}
	ConversationCompaction = Code{value: "conversation_compaction"}
	MachineUnreachable     = Code{value: "machine_unreachable"}
	HubRequest             = Code{value: "hub_request"}
	NodeRequest            = Code{value: "node_request"}
	HubEventBacklog        = Code{value: "hub_event_backlog"}
	ExtensionRequest       = Code{value: "extension_request"}
	ExtensionBusy          = Code{value: "extension_busy"}
	TaskStarting           = Code{value: "task_starting"}
	ScheduleSending        = Code{value: "schedule_sending"}
	ChannelAnswer          = Code{value: "channel_answer"}
	WorkTriage             = Code{value: "work_triage"}
)

// MaxRefs caps the refs one blocker carries: Count is the whole number, refs are examples.
const MaxRefs = 5

// Ref points at one thing that holds the manager back: a conversation, for example.
type Ref struct {
	kind  string
	id    string
	title string
}

// Blocker is one reason the manager is not idle, with how many things hold it there.
type Blocker struct {
	code  Code
	count int
	refs  []Ref // at most MaxRefs
	// Message is the human sentence for logs. Clients never read it: they use Code.
	message string
}

// Report lists every blocker that holds the manager back, in the order they are checked. An empty report is idle.
type Report struct {
	blockers []Blocker
}

// Idle says whether the manager has no blocker.
func (r Report) Idle() bool { return len(r.blockers) == 0 }

// Reason is the first blocker's sentence (or "" when idle). It keeps the single-reason form callers had before.
func (r Report) Reason() string {
	if r.Idle() {
		return ""
	}
	return r.blockers[0].message
}

// Add records a blocker when count is positive; refs beyond MaxRefs are dropped.
func (r *Report) Add(code Code, count int, message string, refs ...Ref) {
	if count <= 0 {
		return
	}
	if len(refs) > MaxRefs {
		refs = refs[:MaxRefs]
	}
	r.blockers = append(r.blockers, Blocker{code: code, count: count, refs: refs, message: message})
}

// Merge appends the blockers of o after r's.
func (r *Report) Merge(o Report) Report {
	r.blockers = append(r.blockers, o.blockers...)
	return *r
}

// Blockers returns the reported reasons in their sampling order.
func (r Report) Blockers() []Blocker { return r.blockers }

// Code identifies this blocker.
func (b Blocker) Code() Code { return b.code }

// Count includes every holder, not just the example refs.
func (b Blocker) Count() int { return b.count }

// Refs returns the bounded examples of this blocker.
func (b Blocker) Refs() []Ref { return b.refs }

// ID identifies the referenced conversation.
func (r Ref) ID() string { return r.id }

// Title is the referenced conversation's display name.
func (r Ref) Title() string { return r.title }

// Kind names the kind of referenced activity.
func (r Ref) Kind() string { return r.kind }

// ExtensionActivity is what the extensions serve now (extmgr.Manager): requests and streams relayed to them, and the
// sessions they say they serve through host.busy (docs/extensions/extensions.md, "Process extension protocol").
type ExtensionActivity interface {
	Serving() int64
	BusySessions() int64
}

// Extensions reports ext's requests or streams being served (a voice call, a live view) and the sessions the
// extensions say they serve (host.busy: restarting the manager ends their processes too). Each counter is read once,
// so a count and its sentence agree.
func Extensions(ext ExtensionActivity) Report {
	var r Report
	n, busy := ext.Serving(), ext.BusySessions()
	r.Add(ExtensionRequest, int(n),
		fmt.Sprintf("%d request(s) or stream(s) of the extensions' open (a voice call, a live view)", n))
	r.Add(ExtensionBusy, int(busy), fmt.Sprintf("%d session(s) the extensions say they serve (host.busy)", busy))
	return r
}

// Conversations reports active assistant turns and compactions independently.
func Conversations(all []proto.Session) Report {
	var r Report
	// A conversation can be on a turn and compacting at once (a node reports both for an explicit compaction), so the
	// two checks are independent: it is counted under each code it holds.
	var turns, compacting []Ref
	var nTurns, nCompacting int
	for _, c := range all {
		if !c.Assistant {
			continue
		}
		ref := Ref{kind: "conversation", id: c.SessionID, title: c.Title}
		if c.Status == proto.StatusWorking || c.Starting {
			nTurns++
			if len(turns) < MaxRefs {
				turns = append(turns, ref)
			}
		}
		if c.Compaction != nil && c.Compaction.State == proto.CompactionRunning {
			nCompacting++
			if len(compacting) < MaxRefs {
				compacting = append(compacting, ref)
			}
		}
	}
	if nTurns > 0 {
		r.Add(ConversationTurn, nTurns, fmt.Sprintf("its conversation %s is on a turn", turns[0].id), turns...)
	}
	if nCompacting > 0 {
		r.Add(ConversationCompaction, nCompacting,
			fmt.Sprintf("its conversation %s is compacting", compacting[0].id), compacting...)
	}
	return r
}
