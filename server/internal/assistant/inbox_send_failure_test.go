//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// What a source's failure may say: a CLI's stderr with a token, a path, the reply itself (#9125). The manager's own
// answer never carries them (internal/extmgr's TestInboxReplyFailuresAreCoded); here a message that did must still
// not reach the response or the log.
const sendFailureLeak = "stderr: t-EXAMPLE-SECRET-TOKEN at /home/example/.lark-cli: 好的"

var sendFailureSecrets = []string{"t-EXAMPLE-SECRET-TOKEN", "/home/example", "stderr"}

// codedReplier is the Feishu plugin's connector whose Reply fails with err, as the extension manager answers it.
type codedReplier struct {
	extensionLark
	err error
}

func (c *codedReplier) Reply(context.Context, connector.InboxReply) error { return c.err }

// sendFailureCall posts body to the item's route and returns the status, the raw body and the Retry-After header.
func sendFailureCall(t *testing.T, h *inboxHub, path, body string) (int, string, string) {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("X-Client-Request-Id", "0123abcd")
	w := httptest.NewRecorder()
	h.routes().ServeHTTP(w, req)
	raw, _ := io.ReadAll(w.Body)
	return w.Code, string(raw), w.Header().Get("Retry-After")
}

// keepLogs records the service's log lines.
func keepLogs(h *inboxHub) func() string {
	var mu sync.Mutex
	var lines []string
	prev := h.Service.logf
	h.Service.logf = func(format string, args ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(format, args...))
		mu.Unlock()
		prev(format, args...)
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(lines, "\n")
	}
}

func noSendSecrets(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range sendFailureSecrets {
		if strings.Contains(text, s) {
			t.Fatalf("%s carries %q: %s", what, s, text)
		}
	}
}

// Confirming a reply suggestion whose send failed says why, with a status and a code per reason, delivered none and
// whether sending again can work; the sentence is ours, and neither the answer nor the log holds the source's words
// (#9125).
func TestInboxSuggestionSendFailureReasons(t *testing.T) {
	cases := []struct {
		code      string
		status    int
		retryable bool
		data      string
	}{
		{assistantwire.CodeInboxCannotReply, http.StatusConflict, false, ""},
		{assistantwire.CodeInboxSourceUnavailable, http.StatusServiceUnavailable, false, ""},
		{assistantwire.CodeInboxSourceSignedOut, http.StatusServiceUnavailable, false, ""},
		{assistantwire.CodeInboxSendDenied, http.StatusBadGateway, false, ""},
		{assistantwire.CodeInboxSendRateLimited, http.StatusTooManyRequests, true, `{"retry_after":30}`},
		{assistantwire.CodeInboxSendFailed, http.StatusBadGateway, true, ""},
		{assistantwire.CodeInboxSendUnrecorded, http.StatusServiceUnavailable, true, ""},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			h, _, it := handledHub(t)
			logs := keepLogs(h)
			h.in.mu.Lock()
			h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: c.code, Message: sendFailureLeak, Data: json.RawMessage(c.data)}}}
			h.in.mu.Unlock()
			if _, err := suggestTool(t, h, `{"kind":"reply","text":"好的"}`); err != nil {
				t.Fatal(err)
			}
			status, raw, retryAfter := sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/suggestion", `{"version":1,"action":"confirm"}`)
			var out map[string]any
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				t.Fatal(err)
			}
			if status != c.status || out["code"] != c.code || out["delivered"] != "none" || out["retryable"] != c.retryable ||
				out["error"] != i18n.T("", inboxSendFailures[c.code].Key()) || out["detail"] != nil {
				t.Fatalf("%d %s", status, raw)
			}
			if c.data != "" && (out["retry_after"] != float64(30) || retryAfter != "30") {
				t.Fatalf("rate limit: %s, Retry-After %q", raw, retryAfter)
			}
			noSendSecrets(t, "the response", raw)
			noSendSecrets(t, "the log", logs())
			// The event keeps its failed send (Needs you), as before.
			h.Service.inbox.mu.Lock()
			state := it.Handling.State
			h.Service.inbox.mu.Unlock()
			if state != HandlingFailed {
				t.Fatalf("handling %q", state)
			}
		})
	}
}

// A send that may have gone out stays in doubt on confirmation, as before: 502 assistant_in_doubt, delivered unknown,
// never retryable, with our sentence and not the error's words; the event's own conversation path (a hand-off) too.
func TestInboxSuggestionInDoubtIsNotRetryable(t *testing.T) {
	check := func(t *testing.T, h *inboxHub, it *InboxItem) {
		t.Helper()
		status, raw, _ := sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/suggestion", `{"version":1,"action":"confirm"}`)
		var out map[string]any
		_ = json.Unmarshal([]byte(raw), &out)
		if status != http.StatusBadGateway || out["code"] != assistantwire.CodeAssistantInDoubt || out["delivered"] != "unknown" ||
			out["retryable"] != false || out["error"] != i18n.T("", "rpc-errors.in_doubt") || out["detail"] != nil {
			t.Fatalf("%d %s", status, raw)
		}
		noSendSecrets(t, "the response", raw)
	}
	t.Run("cut off", func(t *testing.T) {
		h, lark, it := handledHub(t)
		if _, err := suggestTool(t, h, `{"kind":"reply","text":"好的"}`); err != nil {
			t.Fatal(err)
		}
		h.in.inDoubt = true // the answer is lost after it went out
		check(t, h, it)
		if len(lark.got) != 1 {
			t.Fatalf("sent %d", len(lark.got))
		}
	})
	t.Run("in doubt with the source's words", func(t *testing.T) {
		h, _, it := handledHub(t)
		h.in.mu.Lock()
		h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: assistantwire.CodeAssistantInDoubt, Message: sendFailureLeak}}}
		h.in.mu.Unlock()
		if _, err := suggestTool(t, h, `{"kind":"reply","text":"好的"}`); err != nil {
			t.Fatal(err)
		}
		check(t, h, it)
	})
	t.Run("handed off", func(t *testing.T) {
		h, _, it := handledHub(t)
		setSettings(t, h.Service, func(v *Settings) { v.Main = "m1" })
		h.f.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusWorking}, proto.Session{SessionID: "m1", Assistant: true})
		handOff(t, h, it)
		if _, err := mainSuggest(h, "m1", `{"item":"lark:f1:100","kind":"reply","text":"可以"}`); err != nil {
			t.Fatal(err)
		}
		h.in.mu.Lock()
		h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: assistantwire.CodeAssistantInDoubt, Message: sendFailureLeak}}}
		h.in.mu.Unlock()
		check(t, h, it)
	})
}

// A hand-off conversation's confirmed reply that the source refused gets the same coded answer (#9125's path).
func TestInboxHandedSuggestionSendFailure(t *testing.T) {
	h, _, it := handledHub(t)
	setSettings(t, h.Service, func(v *Settings) { v.Main = "m1" })
	h.f.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusWorking}, proto.Session{SessionID: "m1", Assistant: true})
	handOff(t, h, it)
	if _, err := mainSuggest(h, "m1", `{"item":"lark:f1:100","kind":"reply","text":"可以"}`); err != nil {
		t.Fatal(err)
	}
	h.in.mu.Lock()
	h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: assistantwire.CodeInboxSourceSignedOut, Message: sendFailureLeak}}}
	h.in.mu.Unlock()
	status, raw, _ := sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/suggestion", `{"version":1,"action":"confirm"}`)
	if status != http.StatusServiceUnavailable || !strings.Contains(raw, `"code":"`+assistantwire.CodeInboxSourceSignedOut+`"`) ||
		!strings.Contains(raw, `"delivered":"none"`) {
		t.Fatalf("%d %s", status, raw)
	}
	noSendSecrets(t, "the response", raw)
}

// The reply box's Send shares the reasons; an item with no way to answer it is inbox_cannot_reply (409) here.
func TestInboxReplySendFailureReasons(t *testing.T) {
	h := newInboxHub(t)
	if err := h.Service.inboxReady(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	it := &InboxItem{ID: "lark:example:1", Source: "lark", Kind: "review_requested", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &InboxConnector{Thread: "example-org/example-repo#12", CanReply: false}}
	h.Service.inbox.mu.Lock()
	h.Service.inbox.items[it.ID] = it
	h.Service.inbox.mu.Unlock()
	status, raw, _ := sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"好的"}`)
	if status != http.StatusConflict || !strings.Contains(raw, `"code":"`+assistantwire.CodeInboxCannotReply+`"`) || !strings.Contains(raw, `"retryable":false`) {
		t.Fatalf("an item that cannot be replied to: %d %s", status, raw)
	}
	h.Service.inbox.mu.Lock()
	it.Connector.CanReply = true
	h.Service.inbox.mu.Unlock()
	h.in.mu.Lock()
	h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: assistantwire.CodeInboxSendDenied, Message: sendFailureLeak}}}
	h.in.mu.Unlock()
	status, raw, _ = sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"好的"}`)
	if status != http.StatusBadGateway || !strings.Contains(raw, `"code":"`+assistantwire.CodeInboxSendDenied+`"`) {
		t.Fatalf("a refused reply: %d %s", status, raw)
	}
	noSendSecrets(t, "the response", raw)
}

// The response keeps safe source metadata and a localized reason, not the source's free-form text.
type inboxFailureLangWriter struct {
	*httptest.ResponseRecorder
	lang i18n.Lang
}

func (w inboxFailureLangWriter) Lang() i18n.Lang { return w.lang }

func TestInboxSendSourceDiagnostic(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		for _, tc := range []struct{ name, code, data, key, numeric string }{
			{"local text", assistantwire.CodeInboxSendFailed, `{"source_error":{"type":"validation","subtype":"invalid_argument","param":"--text","reason":"private body credential"}}`, "inbox-errors.source_text_invalid", ""},
			{"remote code", assistantwire.CodeInboxSendFailed, `{"source_error":{"code":"230001","type":"api","message":"private body credential"}}`, "inbox-errors.source_refused", "230001"},
			{"rate limit", assistantwire.CodeInboxSendRateLimited, `{"retry_after":30,"source_error":{"code":"999","type":"rate_limit","reason":"private body credential"}}`, "inbox-errors.send_rate_limited", "999"},
		} {
			t.Run(string(lang)+tc.name, func(t *testing.T) {
				s := &Service{logf: func(string, ...any) {}}
				w := inboxFailureLangWriter{httptest.NewRecorder(), lang}
				re := &rpc.Error{Code: tc.code, Message: "private body credential", Data: json.RawMessage(tc.data)}
				if !s.writeInboxSendError(w, httptest.NewRequest("POST", "/", nil), "reply", "example", re) {
					t.Fatal("not handled")
				}
				var out struct {
					Error       string `json:"error"`
					SourceError struct {
						Code   string `json:"code"`
						Reason string `json:"reason"`
						Param  string `json:"param"`
					} `json:"source_error"`
					RetryAfter int `json:"retry_after"`
				}
				raw := w.Body.String()
				t.Logf("HTTP %d: %s", w.Code, raw)
				if err := json.Unmarshal([]byte(raw), &out); err != nil {
					t.Fatal(err)
				}
				want := i18n.T(lang, tc.key)
				if tc.name == "local text" {
					localized := map[i18n.Lang]string{
						i18n.En:     "The source application rejected the reply text before sending.",
						i18n.ZhHans: "来源应用在发送前拒绝了回复文字，尚未发送。",
						i18n.Ja:     "送信元のアプリが送信前に返信の本文を拒否したため、送信されていません。",
					}
					if want != localized[lang] {
						t.Fatalf("missing source translation for %s: %s", lang, want)
					}
				}
				if out.SourceError.Reason != want || out.SourceError.Code != tc.numeric {
					t.Fatalf("lost source reason: %s", raw)
				}
				if tc.numeric != "" {
					want = i18n.T(lang, "inbox-errors.source_error_code", i18n.Args{"reason": want, "code": tc.numeric})
				}
				if out.Error != want || strings.Contains(raw, "private") || strings.Contains(raw, "credential") {
					t.Fatalf("unsafe or generic response: %s", raw)
				}
				if tc.name == "local text" && out.SourceError.Param != "--text" {
					t.Fatal(raw)
				}
				if tc.name == "rate limit" && (out.RetryAfter != 30 || w.Header().Get("Retry-After") != "30") {
					t.Fatal(raw)
				}
			})
		}
	}
}

func TestInboxSuggestionSourceDiagnosticReachesResponse(t *testing.T) {
	h, _, it := handledHub(t)
	h.in.mu.Lock()
	h.in.conns = []connector.Connector{&codedReplier{err: &rpc.Error{Code: assistantwire.CodeInboxSendFailed, Message: sendFailureLeak, Data: json.RawMessage(`{"source_error":{"type":"validation","subtype":"invalid_argument","param":"--text","reason":"private body credential"}}`)}}}
	h.in.mu.Unlock()
	if _, err := suggestTool(t, h, `{"kind":"reply","text":"Example reply"}`); err != nil {
		t.Fatal(err)
	}
	status, raw, _ := sendFailureCall(t, h, "/api/v1/inbox/"+it.ID+"/suggestion", `{"version":1,"action":"confirm"}`)
	if status != http.StatusBadGateway || !strings.Contains(raw, `"source_error"`) || !strings.Contains(raw, i18n.T("", "inbox-errors.source_text_invalid")) || strings.Contains(raw, "private body") {
		t.Fatalf("%d %s", status, raw)
	}
	noSendSecrets(t, "response", raw)
}
