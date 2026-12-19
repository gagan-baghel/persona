// The reader that shipped before the linkwire split (93b5182f91) is the wire oracle.
package linkwire_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/link"
)

type legacyStatus struct {
	Attention *legacyAttention `json:"attention,omitempty"`
}

type legacyAttention struct {
	Rev      string       `json:"rev"`
	NeedsYou int          `json:"needs_you"`
	More     int          `json:"more"`
	WebURL   string       `json:"web_url,omitempty"`
	Items    []legacyItem `json:"items"`
}

type legacyItem struct {
	MachineID     string `json:"machine_id"`
	SessionID     string `json:"session_id"`
	Title         string `json:"title"`
	Place         string `json:"place"`
	Kind          string `json:"kind"`
	Detail        string `json:"detail"`
	Muted         bool   `json:"muted"`
	Notify        bool   `json:"notify"`
	InteractionID string `json:"interaction_id,omitempty"`
	Since         string `json:"since,omitempty"`
	Route         string `json:"route"`
}

// TestAttentionContract checks both upgrade directions, including the status consumed by Link clients.
func TestAttentionContract(t *testing.T) {
	t.Run("CONTRACT-LINKWIRE", func(t *testing.T) {
		const seed = 0x9dc41402bfe122f0
		r := rand.New(rand.NewPCG(seed, seed))
		path := filepath.Join(t.TempDir(), "link.json")
		check := func(wire map[string]any) error { return attentionMismatch(path, wire) }
		for i := range 256 {
			wire := attentionMessage(r, i)
			if err := check(wire); err != nil {
				minimal := shrinkAttention(wire, check)
				b, _ := json.Marshal(minimal)
				t.Fatalf("seed=%#x case=%d message=%s: %v", uint64(seed), i, b, check(minimal))
			}
		}
	})
}

func attentionMessage(r *rand.Rand, i int) map[string]any {
	msg := map[string]any{"type": "attention"}
	if i%16 == 0 {
		return msg
	}
	if i%16 == 1 {
		msg["attention"] = nil
		return msg
	}
	a := map[string]any{"rev": strconv.Itoa(i), "future": true}
	msg["attention"] = a
	optional := func(fields map[string]any, key, value string) {
		switch r.IntN(3) {
		case 1:
			fields[key] = ""
		case 2:
			fields[key] = value
		}
	}
	optional(a, "web_url", "https://hub.example/app")
	var listed int
	switch i % 4 {
	case 1:
		a["items"] = nil
	case 2:
		a["items"] = []map[string]any{}
	case 3:
		listed = 1 + r.IntN(link.AttentionMaxItems)
		items := make([]map[string]any, listed)
		for j := range items {
			id := strconv.Itoa(j + 1)
			it := map[string]any{"machine_id": "m", "session_id": id, "title": "Review " + id, "place": "Desk",
				"kind": "question", "detail": "Card " + id, "route": "/s/m/" + id,
				"muted": r.IntN(2) == 0, "notify": r.IntN(2) == 0, "future": j}
			optional(it, "interaction_id", "current-"+id)
			optional(it, "since", "2026-01-01T00:00:00Z")
			items[j] = it
		}
		a["items"] = items
	}
	more := r.IntN(32)
	if i%5 != 0 {
		a["needs_you"] = listed + more
	}
	if i%7 != 0 {
		a["more"] = more
	}
	return msg
}

func roundTripJSON(from, to any) error {
	b, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, to)
}

func attentionMismatch(path string, wire map[string]any) error {
	var old, client legacyStatus
	var message link.Message
	if err := roundTripJSON(wire, &old); err != nil {
		return err
	}
	if err := roundTripJSON(wire, &message); err != nil {
		return err
	}

	// Exercise the current status writer and compare what the baseline client would display.
	if err := link.WriteStatus(path, link.SavedStatus{Status: link.Status{Attention: message.Attention}}); err != nil {
		return err
	}
	currentJSON, err := os.ReadFile(link.StatusPath(path))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(currentJSON, &client); err != nil {
		return err
	}
	if !reflect.DeepEqual(client, old) {
		return fmt.Errorf("legacy status projection: got %+v, want %+v", client.Attention, old.Attention)
	}

	// Read the old client's bytes through the current public status reader.
	oldJSON, err := json.Marshal(old)
	if err != nil {
		return err
	}
	if err := os.WriteFile(link.StatusPath(path), oldJSON, 0600); err != nil {
		return err
	}
	fromOld, err := link.ReadStatus(path)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(fromOld.Attention, message.Attention) {
		return fmt.Errorf("current status projection: got %+v, want %+v", fromOld.Attention, message.Attention)
	}

	// The emitted objects also distinguish canonical nulls from omitted optional fields.
	var newFields, oldFields map[string]any
	if err := json.Unmarshal(currentJSON, &newFields); err != nil {
		return err
	}
	if err := json.Unmarshal(oldJSON, &oldFields); err != nil {
		return err
	}
	got, present := newFields["attention"]
	want, listed := oldFields["attention"]
	if present != listed || !reflect.DeepEqual(got, want) {
		return fmt.Errorf("wire fields: got %v, want %v", got, want)
	}
	return nil
}

// Shrinking keeps only deletions that still reproduce the failure, in stable key and item order.
func shrinkAttention(wire map[string]any, check func(map[string]any) error) map[string]any {
	msg := maps.Clone(wire)
	dropFields := func(fields map[string]any) {
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			value := fields[key]
			delete(fields, key)
			if check(msg) == nil {
				fields[key] = value
			}
		}
	}
	if fields, ok := msg["attention"].(map[string]any); ok {
		a := maps.Clone(fields)
		msg["attention"] = a
		if original, ok := a["items"].([]map[string]any); ok {
			items := slices.Clone(original)
			for i := len(items) - 1; i >= 0; i-- {
				trial := slices.Delete(slices.Clone(items), i, i+1)
				a["items"] = trial
				if check(msg) != nil {
					items = trial
				}
			}
			a["items"] = items
			for i, it := range items {
				items[i] = maps.Clone(it)
				dropFields(items[i])
			}
		}
		dropFields(a)
	}
	dropFields(msg)
	return msg
}
