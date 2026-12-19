package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/clientop"
)

// A slot switch behind the hub edge: this hub's start made a receipt unknown while the slot it took over from was still
// running the request. A retry here waits for that slot's outcome, and answers it once written, instead of answering
// unknown at once; a receipt recovered longer ago than clientop.LateFinish is unknown, as after any restart.
func TestClientOpRetryWaitsForTheSlotSwitchedAwayFrom(t *testing.T) {
	const id = "00000000-0000-4000-8000-0000000000b1"
	const body = "{\"ok\":true}\n"
	store := &clientOpsStore{ops: map[string]db.ClientOp{}, read: make(chan struct{}, 1)}
	h := &Hub{store: store}
	var runs int
	handler := h.withClientOp("message", func(w http.ResponseWriter, r *http.Request) {
		runs++
		w.WriteHeader(http.StatusCreated)
	})
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/sessions/m/s/messages", strings.NewReader(`{"text":"hello"}`))
		r.Header.Set("X-Persona-Op-Id", id)
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	// The first slot claimed it (the digest the request makes), then the next one's start recovered it.
	first := request()
	if first.Code != http.StatusCreated || runs != 1 {
		t.Fatalf("first run = %d, runs %d", first.Code, runs)
	}
	recovered := time.Now()
	store.mu.Lock()
	receipt := store.ops[id]
	receipt.State, receipt.Result, receipt.RecoveredAt = "unknown", nil, &recovered
	store.ops[id] = receipt
	store.mu.Unlock()

	retried := make(chan *httptest.ResponseRecorder, 1)
	go func() { retried <- request() }()
	select {
	case <-store.read:
	case <-time.After(5 * time.Second):
		t.Fatal("the retry did not read the receipt")
	}
	select {
	case w := <-retried:
		t.Fatalf("the retry answered %d %q before the old slot's outcome", w.Code, w.Body.String())
	case <-time.After(300 * time.Millisecond):
	}
	// The slot switched away from writes its outcome (db.FinishClientOp over the recovered receipt).
	result, _ := json.Marshal(clientOpResult{Status: http.StatusCreated, Body: []byte(body), ContentType: "application/json"})
	if err := store.FinishClientOp(context.Background(), id, "done", result); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-retried:
		if w.Code != http.StatusCreated || w.Body.String() != body || runs != 1 {
			t.Fatalf("retry = %d %q, runs %d: want the old slot's outcome, run once", w.Code, w.Body.String(), runs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the retry did not answer the old slot's outcome")
	}

	// Recovered long ago: unknown at once, and never run again.
	long := time.Now().Add(-clientop.LateFinish - time.Second)
	store.mu.Lock()
	receipt = store.ops[id]
	receipt.State, receipt.Result, receipt.RecoveredAt = "unknown", nil, &long
	store.ops[id] = receipt
	store.mu.Unlock()
	start := time.Now()
	w := request()
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"unknown"`) || runs != 1 || time.Since(start) > time.Second {
		t.Fatalf("long recovered = %d %q in %s, runs %d", w.Code, w.Body.String(), time.Since(start), runs)
	}
}
