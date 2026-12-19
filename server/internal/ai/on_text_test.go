package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// onTextChat asks a server of api that answers with body, and returns the reply and the pieces Request.OnText was told.
func onTextChat(t *testing.T, api, body string) (Reply, []string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(strings.TrimSpace(body), "{") {
			w.Header().Set("content-type", "text/event-stream")
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	var told []string
	reply, err := New(Config{API: api, BaseURL: srv.URL, APIKey: "k", Model: "m"}).Chat(context.Background(),
		Request{Messages: []Message{{RoleUser, "a"}}, MaxTokens: 64, OnText: func(s string) { told = append(told, s) }})
	return reply, told, err
}

// Each API's text arrives piece by piece, in order, and the pieces make the reply's text; thinking, refusal parts
// and empty deltas are never told.
func TestOnTextTellsEachPieceOfTheAnswer(t *testing.T) {
	cases := map[string]struct {
		api, body string
		want      []string
	}{
		"messages": {"", sse(evStart, evBlock(0, "thinking"),
			`content_block_delta {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
			evBlock(1, "text"),
			`content_block_delta {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hel"}}`,
			`content_block_delta {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":""}}`,
			`content_block_delta {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"lo"}}`,
			`message_delta {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`, evStop),
			[]string{"Hel", "lo"}},
		"responses": {"responses", `data: {"type":"response.output_text.delta","delta":"Hel"}` + "\n\n" +
			`data: {"type":"response.output_text.delta","delta":"lo"}` + "\n\n" +
			`data: {"type":"response.completed","response":{"model":"m"}}` + "\n\n",
			[]string{"Hel", "lo"}},
		"chat": {"chat", `data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}` + "\n\n" +
			`data: {"choices":[{"index":1,"delta":{"content":"other choice"}}]}` + "\n\n" +
			`data: {"choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}` + "\n\n" + "data: [DONE]\n\n",
			[]string{"Hel", "lo"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			reply, told, err := onTextChat(t, c.api, c.body)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(told, c.want) || reply.Text != strings.Join(c.want, "") {
				t.Fatalf("told %q, reply %q; want %q", told, reply.Text, c.want)
			}
		})
	}
}

// A server that ignores "stream" and answers one JSON message tells nothing: the caller reads the reply whole.
func TestOnTextQuietForAWholeAnswer(t *testing.T) {
	reply, told, err := onTextChat(t, "", `{"type":"message","model":"m","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn"}`)
	if err != nil || reply.Text != "Hello" || len(told) != 0 {
		t.Fatalf("reply %q, told %q, err %v; want Hello, nothing told", reply.Text, told, err)
	}
}
