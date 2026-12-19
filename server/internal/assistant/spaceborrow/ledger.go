package spaceborrow

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// openTag and closeTag delimit a borrow's result (prompts' assistant/space_borrow_result.md).
const (
	openTag  = "<persona-ephemeral-borrow "
	closeTag = "</persona-ephemeral-borrow>"
)

// maxRecords is how many borrows the ledger keeps per conversation, newest last.
const maxRecords = 64

// A record is one borrow: its id, the conversation that borrowed (and its computer), the space, the sequence number of
// the owner's message that started the turn it happened in, where the owner's next message was seen (0 while none
// has been) and when it happened.
type record struct {
	id, session, machine, space string
	start, end                  int
	at                          time.Time
}

// ledger is the server's own record of the borrows, by conversation: the turns memory dreaming and chat search skip
// even when their envelope is gone, and the turn the knowledge base refuses writes in. It lives in the manager's
// memory: across a restart the envelope in the transcript carries the mark alone.
type ledger struct {
	mu sync.Mutex
	m  map[string][]record
}

// book is the manager's ledger: one per process, shared by every caller of the package, as one manager serves one
// owner's main conversation.
var book = &ledger{m: map[string][]record{}}

func (l *ledger) add(r record) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rs := append(l.m[r.session], r)
	if len(rs) > maxRecords {
		rs = rs[len(rs)-maxRecords:]
	}
	l.m[r.session] = rs
}

// records are a copy of session's records.
func (l *ledger) records(session string) []record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]record(nil), l.m[session]...)
}

// has is whether session has a record.
func (l *ledger) has(session string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m[session]) > 0
}

// open is session's latest borrow while no owner's message after it has been seen.
func (l *ledger) open(session string) (record, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rs := l.m[session]
	if len(rs) == 0 || rs[len(rs)-1].end != 0 {
		return record{}, false
	}
	return rs[len(rs)-1], true
}

// closeAt notes an owner's message at seq in session: it ends every open borrow turn that started before it.
func (l *ledger) closeAt(session string, seq int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, r := range l.m[session] {
		if r.end == 0 && r.start < seq {
			l.m[session][i].end = seq
		}
	}
}

// Without is items of conversation session without the turns that hold a borrow. A turn runs from the owner's message
// that starts it to the owner's next one, the scheduled or injected turns in between included; it holds a borrow when
// any of its items carries the envelope, or when the ledger recorded a borrow in it. Items before the first owner's
// message of the page belong to a turn that started before it: they are skipped while the ledger holds a borrow turn
// that started before them and had not ended by them. When nothing is skipped, items itself comes back.
func Without(session string, items []proto.Item) []proto.Item {
	// With no borrow recorded there is no turn to close and, without an envelope, none to skip: the owner's messages
	// need not be found.
	if !book.has(session) && !anyEnvelope(items) {
		return items
	}
	var bounds []int
	for i, it := range items {
		if OwnerInput(it) {
			bounds = append(bounds, i)
			book.closeAt(session, it.Seq)
		}
	}
	recs := book.records(session)
	skip := make([]bool, len(items))
	skipped := false
	mark := func(lo, hi int) {
		for i := lo; i < hi; i++ {
			skip[i] = true
		}
		skipped = skipped || hi > lo
	}
	edges := append([]int{0}, bounds...)
	edges = append(edges, len(items))
	for g := 0; g+1 < len(edges); g++ {
		lo, hi := edges[g], edges[g+1]
		if lo == hi {
			continue
		}
		held := anyEnvelope(items[lo:hi])
		for _, r := range recs {
			if g > 0 { // a turn that starts at an owner's message on this page
				held = held || r.start == items[lo].Seq
			} else { // the page starts inside a turn
				held = held || r.start <= items[lo].Seq && (r.end == 0 || r.end > items[lo].Seq)
			}
		}
		if held {
			mark(lo, hi)
		}
	}
	if !skipped {
		return items
	}
	out := make([]proto.Item, 0, len(items))
	for i, it := range items {
		if !skip[i] {
			out = append(out, it)
		}
	}
	return out
}

func anyEnvelope(items []proto.Item) bool {
	for _, it := range items {
		if strings.Contains(it.Text, openTag) {
			return true
		}
	}
	return false
}

// withArgs is tools with the borrow_space argument added to conversation_read when on; tools itself when off or when
// the argument is there already.
func withArgs(tools []proto.Tool, on bool) []proto.Tool {
	if !on {
		return tools
	}
	var extra map[string]json.RawMessage
	if json.Unmarshal([]byte(prompts.RenderSpaceBorrowProperties()), &extra) != nil {
		return tools
	}
	for i, t := range tools {
		if t.Name != tool {
			continue
		}
		var schema map[string]json.RawMessage
		if json.Unmarshal(t.InputSchema, &schema) != nil || schema == nil {
			continue
		}
		props := map[string]json.RawMessage{}
		if raw := schema["properties"]; len(raw) > 0 && json.Unmarshal(raw, &props) != nil {
			continue
		}
		if _, ok := props[Arg]; ok {
			continue
		}
		props[Arg] = extra[Arg]
		rawProps, err := json.Marshal(props)
		if err != nil {
			continue
		}
		schema["properties"] = rawProps
		out, err := json.Marshal(schema)
		if err != nil {
			continue
		}
		tools = append([]proto.Tool(nil), tools...)
		tools[i].InputSchema = out
	}
	return tools
}

// spaceOf is the space of an assistant conversation: its own Space when the hub set it, else its directory's (the
// root's health.go).
func spaceOf(c proto.Session) string {
	if c.Space != "" {
		return c.Space
	}
	return identity.SpaceOf(c.Cwd)
}
