package supervisorsadapt

import (
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisors"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Record is the stored seat: plain and tagged, owned by this adapter.
type Record struct {
	ID        string          `json:"id"`
	Scope     string          `json:"scope"`
	Space     string          `json:"space_slug,omitempty"`
	Name      string          `json:"name,omitempty"`
	MachineID string          `json:"machine_id,omitempty"`
	Outside   json.RawMessage `json:"outside,omitempty"`
	Projects  json.RawMessage `json:"projects,omitempty"`
	Notes     string          `json:"notes,omitempty"`
	EndedAt   *time.Time      `json:"ended_at,omitempty"`
	CreatedAt *time.Time      `json:"at,omitempty"`
}

// Kind decodes a stored scope, retaining the zero value for unknown words.
func (r Record) Kind() supervisors.Scope { return storedScope(r.Scope) }

// Restore is the stored seat r holds: a part that does not parse fails with supervisors's failure, and a stored word
// this adapter does not know goes in as the zero value, which supervisors refuses.
func Restore(r Record) (out outcome.Of[supervisors.Seat, fail.Fail]) {
	id, f := outcome.Unpack(supervisors.ParseSeatConversationID(r.ID))
	if f != nil {
		return out.Err(f)
	}
	space, invalid := outcome.Unpack(supervisors.ParsePlacement(r.Space, r.MachineID, len(r.Outside) > 0))
	if invalid != nil {
		return out.Err(invalid)
	}
	return outcome.Widen(supervisors.RestoreSeat(id, r.Kind(), space))
}

// Store is x as stored.
func Store(x supervisors.Seat) Record {
	var r recorder
	x.Accept(&r)
	return r.record
}

// recorder fills a Record from a seat. The visitors it reads closed sets with are fields, so the nested Accept calls do
// not allocate.
type recorder struct {
	record Record
	scope  scopeWord
}

func (r *recorder) VisitSeatConversationID(id supervisors.SeatConversationID) {
	r.record.ID = id.Wire()
}

func (r *recorder) VisitSpace(space supervisors.Space) { r.record.Space = space.Wire() }
func (r *recorder) VisitScope(x supervisors.Scope) {
	x.Accept(&r.scope)
	r.record.Scope = r.scope.word
}

// Log is x for a log line, and only for one: its identity.
func Log(x supervisors.Seat) string { return x.ID().Wire() }

// storedScope is a stored scope as supervisors knows it; a word this adapter does not know is the zero Scope, which
// supervisors refuses.
func storedScope(word string) supervisors.Scope {
	switch word {
	case "direction":
		return supervisors.ScopeDirection()
	case "space":
		return supervisors.ScopeSpace()
	}
	var unknown supervisors.Scope
	return unknown
}

// scopeWord is a scope as the store spells it.
type scopeWord struct{ word string }

func (x *scopeWord) VisitDirection() { x.word = "direction" }
func (x *scopeWord) VisitSpace()     { x.word = "space" }

type hops []Record

func (h *hops) VisitSeatConversationID(id supervisors.SeatConversationID) {
	*h = append(*h, Record{ID: id.Wire()})
}

// StoreChain lists the conversations in escalation order.
func StoreChain(chain supervisors.Chain) []Record {
	var h hops
	chain.Accept(&h)
	return h
}

// Conversation parses the session reference at the storage boundary.
func Conversation(raw string) outcome.Of[supervisors.SeatConversationID, supervisors.Fail] {
	return supervisors.ParseSeatConversationID(raw)
}

// Jurisdiction accepts the empty slug for the main space.
func Jurisdiction(raw string) outcome.Of[supervisors.Space, supervisors.Fail] {
	return supervisors.ParseSpace(raw)
}
