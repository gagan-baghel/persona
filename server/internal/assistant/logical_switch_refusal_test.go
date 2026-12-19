//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// switchRace is how a logical store's epoch lock loses to a switch: races times, the switch activates (the epoch
// moves on) between a send's read and its lock; busy, the switch holds the lock for every send.
type switchRace struct {
	races int
	busy  bool
	locks int
}

func switchRaceFixture(t *testing.T, op *db.ConversationSwitch) (*Service, *fakeHub, *switchRace) {
	t.Helper()
	seg := placeholderSegment("seg-1", 1, "server", "switch-chat", "codex", "active")
	seg.Launcher, seg.SourceHistory = "fake-source", "h-switch-1"
	st := newLogicalHistoryMemStore(db.LogicalConversation{
		MachineID: "server", SessionID: "switch-chat", Epoch: 1, History: "logical-switch", Revision: 1,
		Segments: []logwire.Segment{seg}, Switch: op,
	})
	race := &switchRace{}
	st.epochRace = func() error {
		st.lmu.Lock()
		defer st.lmu.Unlock()
		race.locks++
		if race.busy {
			return db.ErrConversationSwitchBusy
		}
		if race.races > 0 {
			race.races--
			st.logical[0].Epoch++
			return db.ErrConversationEpoch
		}
		return nil
	}
	s, f := newQuietServiceOn(t, st)
	f.mu.Lock()
	f.known["switch-chat"] = true
	f.mu.Unlock()
	f.setSessions("server", proto.Session{SessionID: "switch-chat", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Rev: 1})
	f.answerNode("assistant.segment.restore", func(string, json.RawMessage) (any, error) { return map[string]bool{"ok": true}, nil })
	return s, f, race
}

func switchRaceSend(t *testing.T, s *Service) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"session_id": "switch-chat", "text": "fake owner message", "client_msg_id": "fake-client-1"})
	out, handled, err := s.logicalCall(context.Background(), "server", DeviceAssistantSend, raw)
	if !handled {
		t.Fatal("the logical conversation did not take the send")
	}
	return out, err
}

// A switch that activates between a send's read and its lock does not refuse the owner's message (the 409 a switch
// used to cause): it goes once more at the conversation's new epoch.
func TestLogicalSendRetriesOnceWhenASwitchActivatesUnderIt(t *testing.T) {
	s, f, st := switchRaceFixture(t, nil)
	st.races = 1
	if _, err := switchRaceSend(t, s); err != nil {
		t.Fatalf("a send that met an activation was refused: %v", err)
	}
	if st.locks != 2 {
		t.Fatalf("locks = %d, want the first and one retry", st.locks)
	}
	sent := false
	f.mu.Lock()
	calls := append([]DeviceCall(nil), f.calls...)
	f.mu.Unlock()
	for _, call := range calls {
		sent = sent || call.Method == DeviceAssistantSend && strings.Contains(string(call.Params), "fake owner message")
	}
	if !sent {
		t.Fatal("the retried send never reached the conversation")
	}
	// It retries once only: an epoch that keeps moving is refused, as before.
	st.races = 2
	if _, err := switchRaceSend(t, s); err == nil {
		t.Fatal("a send whose epoch kept moving went through")
	}
}

// A send refused because the conversation's switch held it is a busy refusal (409, kept by the hub), says that the
// conversation is switching, carries a reason and is retryable: never a bare refusal the sender cannot read.
func TestLogicalSendRefusedDuringASwitchSaysSo(t *testing.T) {
	s, _, st := switchRaceFixture(t, &db.ConversationSwitch{OperationID: "fake-op", ExpectedEpoch: 1, Phase: "preparing"})
	st.busy = true
	_, err := switchRaceSend(t, s)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != assistantwire.CodeConversationBusy {
		t.Fatalf("refusal = %v, want code busy", err)
	}
	var data map[string]any
	if json.Unmarshal(re.Data, &data) != nil || data["delivered"] != "none" || data["reason"] != logicalSwitchingReason || data["retryable"] != true {
		t.Fatalf("refusal data = %s", re.Data)
	}
	if re.Message != i18n.T(i18n.From(context.Background()), "assistant-conversation_segments.switching") || re.Message == "assistant-conversation_segments.switching" {
		t.Fatalf("refusal message = %q", re.Message)
	}
	w := httptest.NewRecorder()
	apierr.Call(w, err)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	var body map[string]any
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body["code"] != "busy" || body["reason"] != logicalSwitchingReason || body["retryable"] != true || body["delivered"] != "none" || body["error"] == "" {
		t.Fatalf("409 body = %s", w.Body.Bytes())
	}

	// The hub keeps such a refused owner message; its bubble says the conversation is switching.
	kept, err := s.keptMessages().KeepUndelivered(context.Background(), assistantwire.KeepUndeliveredParams{
		MachineID: "server", SessionID: "switch-chat", Code: assistantwire.CodeConversationBusy, Human: true,
		Params: map[string]any{"client_msg_id": "fake-client-1", "text": "fake owner message"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := i18n.T(s.appLang(context.Background(), ""), "assistant-undelivered.switch_pending"); kept.Error != want {
		t.Fatalf("kept message says %q, want %q", kept.Error, want)
	}

	// Without a switch, the same lock failure stays the ordinary busy refusal.
	s2, _, st2 := switchRaceFixture(t, nil)
	st2.busy = true
	_, err = switchRaceSend(t, s2)
	if !errors.As(err, &re) || re.Code != assistantwire.CodeConversationBusy || strings.Contains(string(re.Data), logicalSwitchingReason) {
		t.Fatalf("plain busy refusal = %v %s", err, re.Data)
	}
}

// The deterministic clock and fixed switch start shared by the progress-contract tests: the switch began one minute
// before the refusal, so its five-minute preparation deadline is four minutes away.
var (
	switchRefusalCreatedAt = time.Date(2026, 12, 2, 6, 31, 0, 0, time.UTC)
	switchRefusalNow       = switchRefusalCreatedAt.Add(time.Minute)
)

func pinSwitchRefusalClock(t *testing.T) {
	t.Helper()
	pinSwitchRefusalClockAt(t, switchRefusalNow)
}

func pinSwitchRefusalClockAt(t *testing.T, now time.Time) {
	t.Helper()
	old := logicalSwitchRefusalNow
	logicalSwitchRefusalNow = func() time.Time { return now }
	t.Cleanup(func() { logicalSwitchRefusalNow = old })
}

func switchRefusalConversation(sw *db.ConversationSwitch) *db.LogicalConversation {
	return &db.LogicalConversation{MachineID: "server", SessionID: "switch-chat", Epoch: 1, Switch: sw}
}

func assertSwitchingRefusalShape(t *testing.T, err error) *rpc.Error {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != assistantwire.CodeConversationBusy {
		t.Fatalf("refusal = %v, want code busy", err)
	}
	if want := i18n.T(i18n.From(context.Background()), "assistant-conversation_segments.switching"); re.Message != want || re.Message == "assistant-conversation_segments.switching" {
		t.Fatalf("refusal message = %q, want %q", re.Message, want)
	}
	return re
}

// 1. A preparing switch carries its operation id, phase, preparation deadline, remaining wait and the requested
// target. The whole data block is one exact JSON document, keys in the order json.Marshal writes them.
func TestLogicalSwitchRefusalCarriesOperationPhaseDeadline(t *testing.T) {
	pinSwitchRefusalClock(t)
	c := switchRefusalConversation(&db.ConversationSwitch{
		OperationID: "op-1", Phase: "preparing", CreatedAt: switchRefusalCreatedAt,
		Request: json.RawMessage(`{"launcher":"codex"}`),
	})
	re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
	want := `{"delivered":"none","expires_at":"2026-12-02T06:36:00Z","operation_id":"op-1","phase":"preparing",` +
		`"reason":"switching","retry_after_ms":240000,"retryable":true,"target":{"launcher":"codex"}}`
	if string(re.Data) != want {
		t.Fatalf("refusal data = %s, want %s", re.Data, want)
	}
}

// 2. A prepared switch gets the same deadline fields.
func TestLogicalSwitchRefusalPreparedPhase(t *testing.T) {
	pinSwitchRefusalClock(t)
	c := switchRefusalConversation(&db.ConversationSwitch{
		OperationID: "op-2", Phase: "prepared", CreatedAt: switchRefusalCreatedAt,
		Request: json.RawMessage(`{"launcher":"codex","model":"gpt-model","runtime":"rt","channel":"ch"}`),
	})
	re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
	var data map[string]any
	if err := json.Unmarshal(re.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["operation_id"] != "op-2" || data["phase"] != "prepared" ||
		data["expires_at"] != "2026-12-02T06:36:00Z" || data["retry_after_ms"] != float64(240000) {
		t.Fatalf("prepared refusal data = %s", re.Data)
	}
	target, ok := data["target"].(map[string]any)
	if !ok || target["launcher"] != "codex" || target["model"] != "gpt-model" || target["runtime"] != "rt" || target["channel"] != "ch" {
		t.Fatalf("target = %#v", data["target"])
	}
}

// 3. An in-doubt switch gets the deadline too: its preparation could not be confirmed, but the rollback limit is
// the same one.
func TestLogicalSwitchRefusalInDoubtPhase(t *testing.T) {
	pinSwitchRefusalClock(t)
	c := switchRefusalConversation(&db.ConversationSwitch{
		OperationID: "op-3", Phase: "in_doubt", CreatedAt: switchRefusalCreatedAt,
		Request: json.RawMessage(`{"launcher":"codex"}`),
	})
	re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
	var data map[string]any
	if err := json.Unmarshal(re.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["phase"] != "in_doubt" || data["expires_at"] != "2026-12-02T06:36:00Z" || data["retry_after_ms"] != float64(240000) {
		t.Fatalf("in-doubt refusal data = %s", re.Data)
	}
}

// 4. With no switch in flight the body is the historical minimum, even when a conversation row is supplied.
func TestLogicalSwitchRefusalWithoutSwitch(t *testing.T) {
	pinSwitchRefusalClock(t)
	for _, c := range []*db.LogicalConversation{nil, switchRefusalConversation(nil)} {
		re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
		want := `{"delivered":"none","reason":"switching","retryable":true}`
		if string(re.Data) != want {
			t.Fatalf("minimum refusal data = %s, want %s", re.Data, want)
		}
		var data map[string]any
		if err := json.Unmarshal(re.Data, &data); err != nil {
			t.Fatal(err)
		}
		if len(data) != 3 || data["delivered"] != "none" || data["reason"] != logicalSwitchingReason || data["retryable"] != true {
			t.Fatalf("minimum refusal fields = %#v", data)
		}
		if _, ok := data["operation_id"]; ok {
			t.Fatalf("minimum refusal carries an operation id: %s", re.Data)
		}
	}
}

// 5. A switch whose start time is unknown keeps operation id and phase but cannot promise a deadline.
func TestLogicalSwitchRefusalZeroCreatedAtOmitsDeadline(t *testing.T) {
	pinSwitchRefusalClock(t)
	c := switchRefusalConversation(&db.ConversationSwitch{
		OperationID: "op-5", Phase: "preparing",
		Request: json.RawMessage(`{"launcher":"codex"}`),
	})
	re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
	var data map[string]any
	if err := json.Unmarshal(re.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["operation_id"] != "op-5" || data["phase"] != "preparing" {
		t.Fatalf("refusal data = %s", re.Data)
	}
	if _, ok := data["expires_at"]; ok {
		t.Fatalf("zero CreatedAt still carries expires_at: %s", re.Data)
	}
	if _, ok := data["retry_after_ms"]; ok {
		t.Fatalf("zero CreatedAt still carries retry_after_ms: %s", re.Data)
	}
}

// 6. An unreadable request never breaks the refusal: its target is omitted and every other field is still there.
// A readable request that names no target field is omitted the same way.
func TestLogicalSwitchRefusalBadRequestJSONIsIgnored(t *testing.T) {
	pinSwitchRefusalClock(t)
	cases := []struct {
		name    string
		request json.RawMessage
	}{
		{name: "malformed", request: json.RawMessage(`{not json`)},
		{name: "empty", request: json.RawMessage(``)},
		{name: "null", request: json.RawMessage(`null`)},
		{name: "array", request: json.RawMessage(`[{"launcher":"codex"}]`)},
		{name: "launcher type", request: json.RawMessage(`{"launcher":42}`)},
		{name: "model type", request: json.RawMessage(`{"launcher":"codex","model":42}`)},
		{name: "runtime type", request: json.RawMessage(`{"runtime":false}`)},
		{name: "channel type", request: json.RawMessage(`{"channel":[]}`)},
		{name: "clear target type", request: json.RawMessage(`{"direction_clear":{"target":{"launcher":"codex","model":42}}}`)},
		{name: "no target", request: json.RawMessage(`{"operation_id":"op-6"}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := switchRefusalConversation(&db.ConversationSwitch{
				OperationID: "op-6", Phase: "preparing", CreatedAt: switchRefusalCreatedAt, Request: tc.request,
			})
			re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
			var data map[string]any
			if err := json.Unmarshal(re.Data, &data); err != nil {
				t.Fatal(err)
			}
			if _, ok := data["target"]; ok {
				t.Fatalf("target present for request %s: %s", tc.request, re.Data)
			}
			if data["operation_id"] != "op-6" || data["phase"] != "preparing" || data["expires_at"] != "2026-12-02T06:36:00Z" {
				t.Fatalf("refusal lost its progress fields for request %s: %s", tc.request, re.Data)
			}
		})
	}
}

// 7. logicalSwitchUnderWay keeps its original truth table after delegating to logicalSwitchInFlight: the three
// pre-activation phases are under way, an active switch and no switch are not, and neither is a deleted row.
func TestLogicalSwitchUnderWayUnchanged(t *testing.T) {
	machine, session := "server", "switch-chat"
	rows := []db.LogicalConversation{
		{MachineID: machine, SessionID: session, Epoch: 1, Switch: &db.ConversationSwitch{OperationID: "op-preparing", Phase: "preparing"}},
		{MachineID: machine, SessionID: session, Epoch: 1, Switch: &db.ConversationSwitch{OperationID: "op-prepared", Phase: "prepared"}},
		{MachineID: machine, SessionID: session, Epoch: 1, Switch: &db.ConversationSwitch{OperationID: "op-doubt", Phase: "in_doubt"}},
		{MachineID: machine, SessionID: session, Epoch: 1, Switch: &db.ConversationSwitch{OperationID: "op-active", Phase: "active"}},
		{MachineID: machine, SessionID: session, Epoch: 1},
		{MachineID: machine, SessionID: session, Epoch: 1, Deleted: true, Switch: &db.ConversationSwitch{OperationID: "op-deleted", Phase: "preparing"}},
	}
	st := newLogicalHistoryMemStore(rows...)
	s, _ := newQuietServiceOn(t, st)
	want := []bool{true, true, true, false, false, false}
	for i, row := range rows {
		got := s.logicalSwitchUnderWay(context.Background(), machine, session)
		if got != want[i] {
			t.Fatalf("logicalSwitchUnderWay for phase %q deleted=%v = %v, want %v", phaseOf(row.Switch), row.Deleted, got, want[i])
		}
		inFlight := s.logicalSwitchInFlight(context.Background(), machine, session)
		if (inFlight != nil) != want[i] {
			t.Fatalf("logicalSwitchInFlight for phase %q deleted=%v present=%v, want %v", phaseOf(row.Switch), row.Deleted, inFlight != nil, want[i])
		}
		// Each iteration looks up the same key; drop the front row so the next state is the one found.
		st.lmu.Lock()
		st.logical = st.logical[1:]
		st.lmu.Unlock()
	}
	if s.logicalSwitchUnderWay(context.Background(), "server", "missing-chat") {
		t.Fatal("a missing conversation is not a switch under way")
	}
}

func phaseOf(sw *db.ConversationSwitch) string {
	if sw == nil {
		return ""
	}
	return sw.Phase
}

// 8. The 409 keeps its exact code, localized message and delivered marker; the minimum body is byte-identical to
// the historical refusal, so old clients read precisely what they always did.
func TestLogicalSwitchRefusalMessageUnchanged(t *testing.T) {
	pinSwitchRefusalClock(t)
	re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), nil))
	want := `{"delivered":"none","reason":"switching","retryable":true}`
	if string(re.Data) != want {
		t.Fatalf("minimum body = %s, want %s", re.Data, want)
	}
	if !strings.Contains(string(re.Data), `"delivered":"none"`) {
		t.Fatalf("body lost its delivered marker: %s", re.Data)
	}
	w := httptest.NewRecorder()
	apierr.Call(w, logicalSwitchingRefusal(context.Background(), nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
}

// At the exact preparation deadline the remaining wait is zero; before it, the duration is truncated to whole
// milliseconds; after it, the value is clamped to zero rather than becoming negative.
func TestLogicalSwitchRefusalRetryAfterClampsToZero(t *testing.T) {
	expiresAt := switchRefusalCreatedAt.Add(logicalSwitchPrepareLimit)
	for _, tc := range []struct {
		name string
		now  time.Time
		want int64
	}{
		{name: "one millisecond before", now: expiresAt.Add(-time.Millisecond), want: 1},
		{name: "exact deadline", now: expiresAt, want: 0},
		{name: "past deadline", now: expiresAt.Add(time.Second), want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinSwitchRefusalClockAt(t, tc.now)
			c := switchRefusalConversation(&db.ConversationSwitch{
				OperationID: "op-late", Phase: "preparing", CreatedAt: switchRefusalCreatedAt,
				Request: json.RawMessage(`{"launcher":"codex"}`),
			})
			re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
			var data map[string]any
			if err := json.Unmarshal(re.Data, &data); err != nil {
				t.Fatal(err)
			}
			if data["retry_after_ms"] != float64(tc.want) {
				t.Fatalf("retry_after_ms = %v, want %d", data["retry_after_ms"], tc.want)
			}
			if data["expires_at"] != "2026-12-02T06:36:00Z" {
				t.Fatalf("expires_at = %v", data["expires_at"])
			}
		})
	}
}

// RFC3339Nano preserves the exact database deadline, including fractional seconds and a source row read in a non-UTC
// zone. The remaining wait is the same duration truncated to milliseconds, not a duration derived from display text.
func TestLogicalSwitchRefusalDeadlinePreservesExactInstant(t *testing.T) {
	plusEight := time.FixedZone("UTC+8", 8*60*60)
	for _, tc := range []struct {
		name        string
		createdAt   time.Time
		wantExpires string
	}{
		{
			name:        "fractional UTC second",
			createdAt:   time.Date(2026, 12, 2, 6, 31, 0, 900123456, time.UTC),
			wantExpires: "2026-12-02T06:36:00.900123456Z",
		},
		{
			name:        "fractional non-UTC second",
			createdAt:   time.Date(2026, 12, 2, 14, 31, 0, 900000000, plusEight),
			wantExpires: "2026-12-02T06:36:00.9Z",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := tc.createdAt.Add(time.Minute + 1234567*time.Nanosecond)
			pinSwitchRefusalClockAt(t, now)
			c := switchRefusalConversation(&db.ConversationSwitch{
				OperationID: "op-fractional", Phase: "preparing", CreatedAt: tc.createdAt,
				Request: json.RawMessage(`{"launcher":"codex"}`),
			})
			re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
			var data struct {
				ExpiresAt    string `json:"expires_at"`
				RetryAfterMS int64  `json:"retry_after_ms"`
			}
			if err := json.Unmarshal(re.Data, &data); err != nil {
				t.Fatal(err)
			}
			if data.ExpiresAt != tc.wantExpires {
				t.Fatalf("expires_at = %q, want %q", data.ExpiresAt, tc.wantExpires)
			}
			parsed, err := time.Parse(time.RFC3339Nano, data.ExpiresAt)
			if err != nil {
				t.Fatalf("expires_at does not parse as RFC3339: %v", err)
			}
			expiresAt := tc.createdAt.Add(logicalSwitchPrepareLimit)
			if !parsed.Equal(expiresAt) {
				t.Fatalf("parsed expires_at = %s, true deadline = %s", parsed, expiresAt)
			}
			remaining := expiresAt.Sub(now)
			if data.RetryAfterMS != remaining.Milliseconds() {
				t.Fatalf("retry_after_ms = %d, want %d", data.RetryAfterMS, remaining.Milliseconds())
			}
			if got := time.Duration(data.RetryAfterMS) * time.Millisecond; got != remaining.Truncate(time.Millisecond) {
				t.Fatalf("retry_after_ms duration = %s, truncated remaining = %s", got, remaining.Truncate(time.Millisecond))
			}
		})
	}
}

// Only the three phases with a preparation deadline carry expiry fields. Empty and unknown phases remain visible as
// far as their stored state allows, without inventing a deadline from CreatedAt alone.
func TestLogicalSwitchRefusalEmptyOrUnknownPhaseOmitsDeadline(t *testing.T) {
	pinSwitchRefusalClock(t)
	for _, phase := range []string{"", "future_phase"} {
		t.Run("phase="+phase, func(t *testing.T) {
			c := switchRefusalConversation(&db.ConversationSwitch{
				OperationID: "op-phase", Phase: phase, CreatedAt: switchRefusalCreatedAt,
				Request: json.RawMessage(`{"launcher":"codex"}`),
			})
			re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
			var data map[string]any
			if err := json.Unmarshal(re.Data, &data); err != nil {
				t.Fatal(err)
			}
			if data["operation_id"] != "op-phase" {
				t.Fatalf("operation_id = %v", data["operation_id"])
			}
			if phase == "" {
				if _, ok := data["phase"]; ok {
					t.Fatalf("empty phase was exposed: %s", re.Data)
				}
			} else if data["phase"] != phase {
				t.Fatalf("phase = %v, want %q", data["phase"], phase)
			}
			if _, ok := data["expires_at"]; ok {
				t.Fatalf("phase %q unexpectedly carries expires_at: %s", phase, re.Data)
			}
			if _, ok := data["retry_after_ms"]; ok {
				t.Fatalf("phase %q unexpectedly carries retry_after_ms: %s", phase, re.Data)
			}
		})
	}
}

// A target with just one useful field stays a one-field object. Other request fields, including private execution
// settings and free text, are not copied into either the target or the top-level refusal.
func TestLogicalSwitchRefusalTargetAllowsOnlySinglePublicField(t *testing.T) {
	pinSwitchRefusalClock(t)
	for _, tc := range []struct {
		name, request, key, value string
	}{
		{name: "launcher", request: `{"launcher":"codex"}`, key: "launcher", value: "codex"},
		{name: "model", request: `{"model":"model-x"}`, key: "model", value: "model-x"},
		{name: "runtime", request: `{"runtime":"runtime-x"}`, key: "runtime", value: "runtime-x"},
		{name: "channel", request: `{"channel":"channel-x"}`, key: "channel", value: "channel-x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := json.RawMessage(tc.request[:len(tc.request)-1] + `,"machine_id":"private-machine","config_dir":"private-config","permission_mode":"private-mode","effort":"private-effort","error":"private-error","text":"private-text"}`)
			c := switchRefusalConversation(&db.ConversationSwitch{OperationID: "op-target", Phase: "preparing", Request: request})
			re := assertSwitchingRefusalShape(t, logicalSwitchingRefusal(context.Background(), c))
			var data map[string]any
			if err := json.Unmarshal(re.Data, &data); err != nil {
				t.Fatal(err)
			}
			target, ok := data["target"].(map[string]any)
			if !ok || len(target) != 1 || target[tc.key] != tc.value {
				t.Fatalf("target = %#v, want only %s=%q", data["target"], tc.key, tc.value)
			}
			for _, key := range []string{"machine_id", "config_dir", "permission_mode", "effort", "error", "text", "request"} {
				if _, ok := data[key]; ok {
					t.Fatalf("private request field %q leaked: %s", key, re.Data)
				}
			}
			if strings.Contains(string(re.Data), "private-") {
				t.Fatalf("private request value leaked: %s", re.Data)
			}
		})
	}
}

// A direction-clear interrupt is refused from the lease-refreshed conversation, not from an earlier read or an
// anonymous minimum body. Its nested target gets the same four-field projection as an ordinary switch request.
func TestLogicalSwitchSessionInterruptRefusalCarriesDirectionClearProgress(t *testing.T) {
	pinSwitchRefusalClock(t)
	request, err := json.Marshal(directionClearOperation{Clear: &directionClearIntent{Target: logicalSwitchRequest{
		Launcher: "codex", Model: "model-x", Runtime: "runtime-x", Channel: "channel-x",
		MachineID: "private-machine", ConfigDir: "private-config", PermissionMode: "private-mode",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	s, f, _ := switchRaceFixture(t, &db.ConversationSwitch{
		OperationID: "clear-op", ExpectedEpoch: 1, Phase: "preparing", CreatedAt: switchRefusalCreatedAt,
		Request: request, Error: "private-error",
	})
	out, handled, err := s.logicalCall(context.Background(), "server", "session.interrupt", json.RawMessage(`{"session_id":"switch-chat"}`))
	if !handled {
		t.Fatal("the logical conversation did not take the interrupt")
	}
	if out != nil {
		t.Fatalf("interrupt output = %s, want none", out)
	}
	re := assertSwitchingRefusalShape(t, err)
	var data map[string]any
	if err := json.Unmarshal(re.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["operation_id"] != "clear-op" || data["phase"] != "preparing" ||
		data["expires_at"] != "2026-12-02T06:36:00Z" || data["retry_after_ms"] != float64(240000) {
		t.Fatalf("direction-clear refusal data = %s", re.Data)
	}
	target, ok := data["target"].(map[string]any)
	if !ok || len(target) != 4 || target["launcher"] != "codex" || target["model"] != "model-x" ||
		target["runtime"] != "runtime-x" || target["channel"] != "channel-x" {
		t.Fatalf("direction-clear target = %#v", data["target"])
	}
	if strings.Contains(string(re.Data), "private-") {
		t.Fatalf("private switch state leaked: %s", re.Data)
	}
	w := httptest.NewRecorder()
	apierr.Call(w, err)
	if w.Code != http.StatusConflict {
		t.Fatalf("interrupt status = %d, want 409", w.Code)
	}
	f.mu.Lock()
	calls := append([]DeviceCall(nil), f.calls...)
	f.mu.Unlock()
	for _, call := range calls {
		if call.Method == "session.interrupt" {
			t.Fatal("the refused interrupt reached the physical node")
		}
	}
}
