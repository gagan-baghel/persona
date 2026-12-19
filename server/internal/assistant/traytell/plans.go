package traytell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetlive"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// planKept is one plan's JSON as last encoded, and the row it was encoded from.
type planKept struct {
	conversation, state  string
	createdAt, updatedAt time.Time
	tasks                [sha256.Size]byte
	raw                  []byte
}

// same says row is the row k was encoded from: the same columns, its times in the same location (their JSON writes
// the offset) and its tasks the same bytes.
func (k planKept) same(row db.TaskPlanRow) bool {
	return k.conversation == row.Conversation && k.state == row.State &&
		k.createdAt.Equal(row.CreatedAt) && k.createdAt.Location() == row.CreatedAt.Location() &&
		k.updatedAt.Equal(row.UpdatedAt) && k.updatedAt.Location() == row.UpdatedAt.Location() &&
		k.tasks == sha256.Sum256(row.Tasks)
}

// PlanJSON is what Round's plans loader answers from a store: the plans ids name, read by load, as one JSON object by
// id, null for an id the store lacks: the bytes json.Marshal of the plans decode makes, by id, writes ("null" when
// load fails). A row exactly as t's last read had it answers its last encoding, so decode runs only for a plan
// written since (#34657). t keeps the plans of its last read only, by id: a teller is one manager's.
func PlanJSON[P any](ctx context.Context, t *Teller, ids []string, load func(context.Context, []string) ([]db.TaskPlanRow, error), decode func(db.TaskPlanRow) P) []byte {
	rows, err := load(ctx, ids)
	t.planMu.Lock()
	defer t.planMu.Unlock()
	if err != nil {
		return []byte("null") // the plans unread: none, as before
	}
	kept := make(map[string]planKept, len(rows))
	for _, row := range rows {
		if k, ok := t.planRows[row.ID]; ok && k.same(row) {
			kept[row.ID] = k
			continue
		}
		raw, err := json.Marshal(decode(row))
		if err != nil {
			t.planRows = nil
			return nil // as the whole map's encoding failed before: no plans
		}
		kept[row.ID] = planKept{conversation: row.Conversation, state: row.State, createdAt: row.CreatedAt,
			updatedAt: row.UpdatedAt, tasks: sha256.Sum256(row.Tasks), raw: raw}
	}
	t.planRows = kept
	var b bytes.Buffer
	b.WriteByte('{')
	names := slices.Clone(ids)
	slices.Sort(names)
	for i, id := range slices.Compact(names) {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(id)
		b.Write(key)
		b.WriteByte(':')
		if k, ok := kept[id]; ok {
			b.Write(k.raw)
		} else {
			b.WriteString("null")
		}
	}
	b.WriteByte('}')
	return b.Bytes()
}

// Sessions are the round's agents' sessions, each list's in order: the sessions Round reads.
func Sessions(lists ...[]fleetlive.Input) []*proto.Session {
	var out []*proto.Session
	for _, list := range lists {
		for _, a := range list {
			out = append(out, a.Session)
		}
	}
	return out
}
