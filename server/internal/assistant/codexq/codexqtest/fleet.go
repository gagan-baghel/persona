// Package codexqtest exercises the manager's Codex question behavior through test adapters.
//
//persona:layer testkit
package codexqtest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/codexq"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Fleet is the manager surface used by the lifecycle test.
type Fleet struct {
	HTTP    http.Handler
	List    func(proto.CodexInteractions)
	Pending func(string) (proto.Interaction, bool)
	Cards   func() []proto.Interaction
}

// SkippedCall is the in-memory interaction store's counterpart to the durable skip lookup.
func SkippedCall(ix proto.Interaction, records []db.InteractionRecord) bool {
	for _, row := range records {
		other := row.Interaction
		if r := row.Resolution; row.Status == "cancelled" && r != nil && r.IsQuestionCancel() &&
			other.IsNativeCodexQuestion() && codexq.SameNativeCall(other, ix) {
			return true
		}
	}
	return false
}

// FinishError injects a store failure, or lets the fixture use its ordinary store method.
func FinishError(err error) func(context.Context, proto.Interaction, string, *proto.Resolution) (bool, bool, error) {
	if err == nil {
		return nil
	}
	return func(context.Context, proto.Interaction, string, *proto.Resolution) (bool, bool, error) {
		return false, false, err
	}
}

// CheckSkipLifecycle drives the real fleet HTTP handler and a restarted manager through a skip.
func CheckSkipLifecycle(t *testing.T, fleet, restarted Fleet, setWriteError func(error), outcome func(context.Context, string) (string, *proto.Resolution, error), answerCalls func() int) {
	t.Helper()
	ix := proto.Interaction{
		ID: "cxq_skip", SessionID: "s1", Kind: proto.IxQuestion, Agent: "codex", CanQueueAnswer: true,
		ToolName: "request_user_input_async", ToolUseID: "call_example", NativeQuestionIndices: []int{0, 1},
		Questions: []proto.Question{{Question: "Color?"}, {Question: "Size?"}}, CreatedAt: time.Now().UTC(),
	}
	list := func(service Fleet, item proto.Interaction, skippable bool) {
		t.Helper()
		sync := proto.CodexInteractions{Interactions: []proto.Interaction{item}, NativeEvidence: true}
		if skippable {
			sync.SkippableQuestions = []proto.CodexQuestionID{proto.CodexQuestionID(item.ID)}
		}
		service.List(sync)
	}
	list(fleet, ix, false)
	if pending, _ := fleet.Pending(ix.ID); pending.CanCancel {
		t.Fatal("an older node's card acquired Skip without a stable occurrence")
	}
	list(fleet, ix, true)
	if cards := fleet.Cards(); len(cards) != 1 || !cards[0].CanCancel {
		t.Fatalf("stable native question did not gain Skip: %+v", cards)
	}
	previous := ix
	previous.ID, previous.NativeQuestionIndices, previous.Questions = "cxq_previous", []int{0}, ix.Questions[:1]
	list(fleet, previous, true)
	list(fleet, ix, true)
	if _, ok := fleet.Pending(previous.ID); !ok {
		t.Fatal("fixture did not retain the older shape of the same call")
	}
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/interactions/"+ix.ID+"/resolve", strings.NewReader(body))
		req.Header.Set(assistantwire.InteractionCreatedAtHeader, ix.CreatedAt.Format(time.RFC3339Nano))
		result := httptest.NewRecorder()
		fleet.HTTP.ServeHTTP(result, req)
		return result
	}
	if got := post(`{"cancel":true,"answers":{"Color?":"Green"}}`); got.Code != http.StatusBadRequest {
		t.Fatalf("mixed cancellation: %d %s", got.Code, got.Body.String())
	}
	const cancel = `{"cancel":true}`
	setWriteError(errors.New("could not save skip"))
	if got := post(cancel); got.Code < http.StatusInternalServerError {
		t.Fatalf("failed cancellation: %d %s", got.Code, got.Body.String())
	}
	if _, ok := fleet.Pending(ix.ID); !ok {
		t.Fatal("a failed write removed the pending question")
	}
	setWriteError(nil)
	if got := post(cancel); got.Code != http.StatusOK {
		t.Fatalf("skip request: %d %s", got.Code, got.Body.String())
	}
	if got := post(cancel); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"already":true`) {
		t.Fatalf("retry: %d %s", got.Code, got.Body.String())
	}
	if calls := answerCalls(); calls != 0 {
		t.Fatalf("skip sent %d answers to the node", calls)
	}
	status, kept, err := outcome(t.Context(), ix.ID)
	if err != nil || status != "cancelled" || kept == nil || !kept.IsQuestionCancel() {
		t.Fatalf("stored skip = %s %+v %v", status, kept, err)
	}
	list(fleet, ix, true)
	if cards := fleet.Cards(); len(cards) != 0 {
		t.Fatalf("the skipped question or its older shape is still pending: %+v", cards)
	}
	list(restarted, ix, true)
	remaining := ix
	remaining.ID, remaining.NativeQuestionIndices, remaining.Questions = "cxq_remaining", []int{1}, ix.Questions[1:]
	list(restarted, remaining, false)
	if cards := restarted.Cards(); len(cards) != 0 {
		t.Fatalf("restarted manager republished the skipped call: %+v", cards)
	}
	remaining.CreatedAt = ix.CreatedAt.Add(time.Second)
	list(restarted, remaining, true)
	if cards := restarted.Cards(); len(cards) != 1 || cards[0].ID != remaining.ID {
		t.Fatalf("a new occurrence was suppressed: %+v", cards)
	}
}

// PostQueuedAnswer sends an answer through the fleet HTTP handler.
func PostQueuedAnswer(t *testing.T, h http.Handler, id, answer, action string, want int) string {
	t.Helper()
	raw, _ := json.Marshal(proto.Resolution{Action: action, Answers: map[string]string{"Color?": answer}})
	req := httptest.NewRequest("POST", "/api/v1/interactions/"+id+"/resolve", strings.NewReader(string(raw)))
	req.Header.Set("Prefer", "respond-async")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != want {
		t.Fatalf("%s %s: %d %s", action, answer, out.Code, out.Body.String())
	}
	return out.Body.String()
}

// CheckQueuedAnswers verifies recorded deliveries and counts the authorized interrupts.
func CheckQueuedAnswers(t *testing.T, answers []map[string]any, wantInterrupts int) {
	t.Helper()
	interrupts := 0
	for _, req := range answers {
		raw, _ := json.Marshal(req["resolution"])
		var r proto.Resolution
		if json.Unmarshal(raw, &r) != nil || r.Answers["Color?"] != "Green" || req["wait_until_idle"] != true || req["allow_native_question"] != true {
			t.Fatalf("changed queued answer: %v", req)
		}
		if r.Action == "interrupt_and_deliver" {
			interrupts++
		}
	}
	if interrupts != wantInterrupts {
		t.Fatalf("interrupts=%d want %d", interrupts, wantInterrupts)
	}
}
