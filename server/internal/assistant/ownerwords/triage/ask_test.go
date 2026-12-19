package triage_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/i18n"
)

// askBody is what the triage sent in one call: its room and its thinking setting.
type askBody struct {
	MaxTokens int `json:"max_tokens"`
	Thinking  *struct {
		Type string `json:"type"`
	} `json:"thinking"`
}

// thinkingModel is a Messages API that spends the whole room of each of its first cutOff calls on thinking (stop_reason
// max_tokens, no text: what a thinking model behind a gateway did in 42 calls out of 42, #28731), then answers answer.
// It keeps what each call sent.
func thinkingModel(t *testing.T, cutOff int, answer string) (*ai.Client, func() []askBody) {
	t.Helper()
	var (
		mu   sync.Mutex
		sent []askBody
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		var b askBody
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Errorf("a call the fake cannot read: %v", err)
		}
		mu.Lock()
		sent = append(sent, b)
		n := len(sent)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n <= cutOff {
			fmt.Fprintf(w, `{"model":"fake-model","stop_reason":"max_tokens","usage":{"input_tokens":1000,"output_tokens":%d},"content":[{"type":"thinking","thinking":"Let me weigh each line against the open tasks…","signature":"x"}]}`, b.MaxTokens)
			return
		}
		text, _ := json.Marshal(answer)
		fmt.Fprintf(w, `{"model":"fake-model","stop_reason":"end_turn","usage":{"input_tokens":1000,"output_tokens":100},"content":[{"type":"text","text":%s}]}`, text)
	}))
	t.Cleanup(srv.Close)
	return ai.New(ai.Config{BaseURL: srv.URL, APIKey: "example-key", Model: "fake-model"}), func() []askBody {
		mu.Lock()
		defer mu.Unlock()
		return append([]askBody(nil), sent...)
	}
}

// A batch whose answer is cut off while the model is still thinking is asked once more with twice the room and
// thinking off, and that answer is the batch's; the first ask keeps the connection's effort (#28731).
func TestACutOffAnswerIsAskedAgainWithThinkingOff(t *testing.T) {
	answer := rows(`{"id":"m1","decision":"unsure","reason":"Too short to tell."}`,
		`{"id":"m2","decision":"not_task","reason":"A remark."}`,
		`{"id":"m3","decision":"not_task","reason":"A remark."}`,
		`{"id":"m4","decision":"not_task","reason":"Thanks."}`)
	client, sent := thinkingModel(t, 1, answer)
	var out bytes.Buffer
	if err := triage.DryRun(t.Context(), dryStore(), client, i18n.En, windowLines(), &out, false, 1); err != nil {
		t.Fatal(err)
	}
	calls := sent()
	if len(calls) != 2 {
		t.Fatalf("%d calls, want the cut-off one and one more", len(calls))
	}
	if calls[0].Thinking != nil || calls[0].MaxTokens != 4096 {
		t.Errorf("first call: max_tokens %d, thinking %+v; want 4096 and the connection's effort (none sent)", calls[0].MaxTokens, calls[0].Thinking)
	}
	if calls[1].Thinking == nil || calls[1].Thinking.Type != "disabled" || calls[1].MaxTokens != 8192 {
		t.Errorf("second call: max_tokens %d, thinking %+v; want 8192 and thinking disabled", calls[1].MaxTokens, calls[1].Thinking)
	}
	if want := "0         0       3           1         0                              0"; !strings.Contains(out.String(), want) {
		t.Errorf("the second answer is not the batch's (want %q):\n%s", want, out.String())
	}
}

// Cut off again, with thinking off, the batch's lines are not sure: there is no third ask.
func TestAnAnswerCutOffTwiceIsNotAskedAThirdTime(t *testing.T) {
	client, sent := thinkingModel(t, 2, rows(`{"id":"m1","decision":"unsure","reason":"Never sent."}`))
	var out bytes.Buffer
	if err := triage.DryRun(t.Context(), dryStore(), client, i18n.En, windowLines(), &out, false, 1); err != nil {
		t.Fatal(err)
	}
	if n := len(sent()); n != 2 {
		t.Fatalf("%d calls, want 2", n)
	}
	if want := "0         0       0           4         4                              0"; !strings.Contains(out.String(), want) {
		t.Errorf("the lines are not all not sure (want %q):\n%s", want, out.String())
	}
}
