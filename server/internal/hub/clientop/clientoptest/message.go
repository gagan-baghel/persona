// Package clientoptest exercises real Hub handlers across retries and lost
// responses. Only the Hub test package constructs its private stores and bus.
//
//persona:layer testkit
package clientoptest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func CheckMessage(t *testing.T, wrap func(http.HandlerFunc) http.HandlerFunc, read <-chan struct{}) {
	const id = "00000000-0000-4000-8000-000000000001"
	const body = "{ \"ok\": true }\n"
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	handler := wrap(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var params map[string]any
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil || params["client_msg_id"] != id {
			t.Error("message id was not forwarded")
		}
		close(started)
		<-release
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(body))
	})
	request := func(ctx context.Context, params string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/sessions/m/s/messages", strings.NewReader(params)).WithContext(ctx)
		r.Header.Set("X-Persona-Op-Id", id)
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- request(ctx, `{"text":"hello","options":{"b":2,"a":1}}`) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("handler did not start")
	}
	duplicate := make(chan *httptest.ResponseRecorder, 1)
	go func() { duplicate <- request(ctx, ` { "options": {"a":1,"b":2}, "text":"hello" } `) }()
	select {
	case <-read:
	case <-ctx.Done():
		t.Fatal("duplicate did not wait on the persisted operation")
	}
	select {
	case <-duplicate:
		t.Fatal("pending operation returned before completion")
	default:
	}
	close(release)
	for _, ch := range []chan *httptest.ResponseRecorder{first, duplicate} {
		select {
		case w := <-ch:
			if w.Code != http.StatusCreated || w.Body.String() != body {
				t.Fatalf("replay = %d %q", w.Code, w.Body.String())
			}
		case <-ctx.Done():
			t.Fatal("operation did not complete")
		}
	}
	// A new hub shares the receipt, without sharing any in-memory execution state.
	replayed := wrap(func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	r := httptest.NewRequest("POST", "/api/v1/sessions/m/s/messages", strings.NewReader(`{"text":"hello","options":{"a":1,"b":2},"client_msg_id":"`+id+`"}`))
	r.Header.Set("X-Persona-Op-Id", id) // receipts are only for clients that send the header
	w := httptest.NewRecorder()
	replayed(w, r)
	if w.Code != http.StatusCreated || w.Body.String() != body || calls.Load() != 1 {
		t.Fatalf("persisted replay = %d %q, executions = %d", w.Code, w.Body.String(), calls.Load())
	}
	w = request(ctx, `{"text":"changed"}`)
	if w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != `{"code":"op_id_reused"}` || calls.Load() != 1 {
		t.Fatalf("different digest = %d %s, executions = %d", w.Code, w.Body.String(), calls.Load())
	}
}

// CheckSessionSendSteer exercises both routes against the same operation receipt.
func CheckSessionSendSteer(t *testing.T, open func(*testing.T, proto.Session, chan<- json.RawMessage) (http.Handler, string)) {
	const sendPath = "/api/v1/sessions/box/s1/messages"
	post := func(h http.Handler, token, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Persona-Client-Protocol", "2")
		req.Header.Set("X-Persona-Min-Hub-Protocol", "1")
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	const machinePath = "/api/v1/machines/box/sessions/s1/send"
	for _, tc := range []struct {
		name, path, fields string
		row                proto.Session
		want               any
	}{
		{"omitted", sendPath, "", proto.Session{}, nil},
		{"queue", machinePath, `,"steer":false`, proto.Session{}, false},
		{"steer", machinePath, `,"steer":true`, proto.Session{}, true},
		{"existing route", sendPath, `,"steer":true`, proto.Session{}, true},
		{"normalized key", sendPath, `,"Steer":true`, proto.Session{}, true},
		{"needs you", machinePath, `,"steer":true`, proto.Session{State: proto.StateNeedsYou}, false},
		{"approval", sendPath, `,"steer":true,"interject_background":true`, proto.Session{PendingInteractions: 1}, false},
		{"card with legacy send", sendPath, "", proto.Session{PendingInteractions: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.row.SessionID = "s1"
			sends := make(chan json.RawMessage, 2)
			mux, token := open(t, tc.row, sends)
			for _, path := range []string{tc.path, sendPath} {
				w := post(mux, token, path, `{"client_msg_id":"follow-up","text":"next"`+tc.fields+`}`)
				if w.Code != http.StatusOK {
					t.Fatalf("send: %d %s", w.Code, w.Body)
				}
			}
			if len(sends) != 1 {
				t.Fatalf("got %d sends for one message", len(sends))
			}
			var p map[string]any
			if err := json.Unmarshal(<-sends, &p); err != nil || p["session_id"] != "s1" || p["steer"] != tc.want || p["Steer"] != nil || p["interject_background"] != nil {
				t.Fatalf("session.send = %v, err = %v", p, err)
			}
		})
	}
	sends := make(chan json.RawMessage, 1)
	mux, token := open(t, proto.Session{SessionID: "s1"}, sends)
	if w := post(mux, token, machinePath, `{"text":"next","steer":"true"}`); w.Code != http.StatusBadRequest || len(sends) != 0 {
		t.Fatalf("invalid steer returned %d and sent %d messages", w.Code, len(sends))
	}
}

// CheckSendRefusals verifies that the manager never redelivers a rejected message.
func CheckSendRefusals(t *testing.T, send func(*testing.T, string, func() error) (*httptest.ResponseRecorder, int), codes ...string) {
	for _, code := range codes {
		t.Run(code, func(t *testing.T) {
			body := `{"text":"next","client_msg_id":"steer","steer":true}`
			data := `{"delivered":"none"}`
			if code == "dialog_open" {
				body = `{"text":"Carry on","client_msg_id":"assistant-dialog"}`
				data = `{"delivered":"none","dialog":"Choose a workspace"}`
			}
			var sends atomic.Int32
			w, held := send(t, body, func() error {
				sends.Add(1)
				return &rpc.Error{Code: code, Message: "refused", Data: json.RawMessage(data)}
			})
			var out map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusConflict || out["code"] != code || out["delivered"] != "none" || sends.Load() != 1 || held != 0 {
				t.Fatalf("status %d, response %v, sends %d, held %d", w.Code, out, sends.Load(), held)
			}
			if code == "dialog_open" && (out["dialog"] != "Choose a workspace" || out["machine_id"] != "box" || out["session_id"] != "s1") {
				t.Fatalf("missing terminal dialog: %v", out)
			}
		})
	}
}

// CheckCleanupRetention verifies client operation recovery and the 30-day UTC retention cutoff.
func CheckCleanupRetention(t *testing.T, start func(context.Context) error, recovered func() bool, cuts <-chan time.Time) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := time.Now().Add(-30 * 24 * time.Hour)
	if err := start(ctx); err != nil {
		t.Fatal(err)
	}
	if !recovered() {
		t.Fatal("pending operations were not recovered")
	}
	select {
	case cut := <-cuts:
		after := time.Now().Add(-30 * 24 * time.Hour)
		if cut.Location() != time.UTC {
			t.Errorf("cleanup cut location = %v, want UTC", cut.Location())
		}
		if cut.Before(before) || cut.After(after) {
			t.Errorf("cleanup cut = %v, want between %v and %v", cut, before, after)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client operations were not cleaned up at startup")
	}
}

// CheckFinishPersistFailure verifies a 503 after delivery carries code and delivered:"unknown" so clients do not replay.
func CheckFinishPersistFailure(t *testing.T, wrap func(http.HandlerFunc) http.HandlerFunc) {
	t.Helper()
	const id = "00000000-0000-4000-8000-000000000099"
	var calls atomic.Int32
	handler := wrap(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}` + "\n"))
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/m/s/messages", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("X-Persona-Op-Id", id)
	w := httptest.NewRecorder()
	handler(w, req)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, w.Body.String())
	}
	if w.Code != http.StatusServiceUnavailable || out["code"] != "receipt_persist_failed" || out["state"] != "unknown" || out["delivered"] != "unknown" || calls.Load() != 1 {
		t.Fatalf("FinishClientOp failure = %d %v (calls=%d), want 503 receipt_persist_failed state=unknown delivered=unknown", w.Code, out, calls.Load())
	}
}

// CheckClaimSendFailClosed verifies ClaimSend DB errors fail closed with 503 receipt_unavailable and delivered:"none" without delivering.
func CheckClaimSendFailClosed(t *testing.T, post func(body string) *httptest.ResponseRecorder, sends func() int32) {
	t.Helper()
	w := post(`{"text":"hello","client_msg_id":"claim-fail-1"}`)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, w.Body.String())
	}
	if w.Code != http.StatusServiceUnavailable || out["code"] != "receipt_unavailable" || out["delivered"] != "none" || sends() != 0 {
		t.Fatalf("ClaimSend error = %d %v (sends=%d), want 503 receipt_unavailable delivered=none sends=0", w.Code, out, sends())
	}
}

// CheckTimeoutRetainsDedupe verifies a timeout/unknown send retains its in-memory dedupe key and replays unknown without resending.
func CheckTimeoutRetainsDedupe(t *testing.T, post func(body string) *httptest.ResponseRecorder, sends func() int32) {
	t.Helper()
	for attempt := range 2 {
		w := post(`{"text":"hello","client_msg_id":"timeout-dedupe-1"}`)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("attempt %d: invalid json: %v (%s)", attempt+1, err, w.Body.String())
		}
		if w.Code < http.StatusInternalServerError || out["delivered"] != "unknown" || sends() != 1 {
			t.Fatalf("attempt %d: timeout send = %d %v (sends=%d), want 5xx delivered=unknown sends=1", attempt+1, w.Code, out, sends())
		}
	}
}

// CheckRetryRules verifies which responses release an operation receipt for retry vs keep it recorded.
func CheckRetryRules(t *testing.T, retry func(kind string, body []byte) bool, meetingJustMeOp, meetingFollowupOp, todoAnswerOp, todoRouteOp, todoCreateOp string) {
	t.Helper()
	const (
		offline      = `{"code":"assistant_offline","error":"the assistant is offline"}`
		inDoubt      = `{"code":"assistant_in_doubt","delivered":"unknown","retryable":false}`
		gotNothing   = `{"code":"node_unreachable","delivered":"none","retryable":true,"error":"machine is offline"}`
		reconnecting = `{"code":"node_reconnecting","delivered":"none","retryable":true,"error":"reconnecting"}`
		prepDeadline = `{"code":"deadline","delivered":"none","retryable":true,"stage":"preparation_timeout"}`
		bareDeadline = `{"code":"deadline","error":"deadline"}`
		canceledNone = `{"code":"deadline","delivered":"none","retryable":false}`
		askNothing   = `{"code":"bad_request","delivered":"none","retryable":true,"error":"machine is offline"}`
		itemDone     = `{"code":"inbox_item_done","delivered":"none","retryable":false}`
		busy         = `{"code":"conversation_busy","delivered":"none","retryable":false}`
		sourceFailed = `{"code":"inbox_send_failed","delivered":"none","retryable":true}`
		mayHave      = `{"code":"node_unreachable","delivered":"unknown","retryable":true}`
		typed        = `{"code":"send_in_doubt","delivered":"yes","retryable":true}`
		noDelivered  = `{"code":"search_changed","retryable":true}`
		noRetryable  = `{"code":"forbidden","delivered":"none"}`
		retryText    = `{"code":"node_unreachable","delivered":"none","retryable":"true"}`
		started      = `{"session":{"machine_id":"m1","session_id":"s1"}}`
		notJSON      = `node unreachable`
	)
	bodies := []string{offline, inDoubt, gotNothing, reconnecting, prepDeadline, bareDeadline, canceledNone, askNothing, itemDone, busy, sourceFailed, mayHave, typed, noDelivered,
		noRetryable, retryText, started, notJSON, ``}
	released := map[string][]string{
		"assistant_start":   {gotNothing, reconnecting, prepDeadline, askNothing, sourceFailed},
		"modes":             {offline, gotNothing, reconnecting, prepDeadline, askNothing, sourceFailed},
		"clarify":           {offline, inDoubt, gotNothing, reconnecting, prepDeadline, askNothing, sourceFailed},
		"inbox_handoff":     {offline, inDoubt, gotNothing, reconnecting, prepDeadline, askNothing, sourceFailed},
		"inbox_reply":       {offline, inDoubt},
		"choose":            {offline},
		meetingJustMeOp:     {offline},
		meetingFollowupOp:   {offline},
		todoAnswerOp:        {offline},
		todoRouteOp:         {offline},
		todoCreateOp:        {offline},
		"resolve":           nil,
		"message":           {offline},
		"start":             nil,
		"worktree_create":   nil,
		"lark_send":         nil,
		"lark_thread_reply": nil,
	}
	for kind, want := range released {
		for _, body := range bodies {
			if got, want := retry(kind, []byte(body)), slices.Contains(want, body); got != want {
				t.Errorf("%s: clientOpRetry(%s) = %v, want %v", kind, body, got, want)
			}
		}
	}
}
