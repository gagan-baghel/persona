//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/livecalls"
	"github.com/nwverse/persona/server/internal/assistant/urgentcall"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
)

// liveCallsTold is the live_calls messages h was handed.
func liveCallsTold(h *ringHub) []assistantwire.LiveCallsChanged {
	h.rmu.Lock()
	defer h.rmu.Unlock()
	return slices.Clone(h.live)
}

// newLiveTest is a manager whose hub names device dev_phone "iPhone" (a phone) and knows no other.
func newLiveTest(t *testing.T) (*callTest, *ringHub) {
	t.Helper()
	ct := newCallTest(t, true, nil)
	ct.f.answerApp(assistantwire.AppDevices, assistantwire.DevicesDescribeMethod, func(params json.RawMessage) (any, error) {
		var req assistantwire.DevicesDescribe
		_ = json.Unmarshal(params, &req)
		out := assistantwire.DevicesDescribed{Devices: []assistantwire.OwnerDevice{}}
		if slices.Contains(req.Ids, "dev_phone") {
			out.Devices = append(out.Devices, assistantwire.OwnerDevice{ID: "dev_phone", Name: "iPhone", Kind: assistantwire.OwnerDeviceKindPhone})
		}
		return out, nil
	})
	t.Cleanup(ct.s.calls.StopSweep)
	return ct, ct.hub
}

// liveRequest is a request as the hub relays it: headers by name (X-Persona-*).
func liveRequest(s *Service, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

var (
	phoneDevice = map[string]string{RoleHeader: roleFull, extwire.HeaderDevice: "dev_phone"}
	webDevice   = map[string]string{RoleHeader: roleFull, extwire.HeaderDevice: "dev_web"}
)

func liveList(t *testing.T, s *Service) []assistantwire.LiveCall {
	t.Helper()
	w := liveRequest(s, "GET", "/api/v1/assistant/live-calls", "", webDevice)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	var out assistantwire.LiveCalls
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Calls == nil {
		t.Fatalf("list: %v %s", err, w.Body)
	}
	return out.Calls
}

// TestLiveReviewCall: a review meeting's call is on the device that answered it until it ends (or for the call's
// longest and a minute), and an urgent call answered is not registered this way (its voice call is).
func TestLiveReviewCall(t *testing.T) {
	ct, h := newLiveTest(t)
	s := ct.s
	now := time.Now()
	for _, c := range []db.UrgentCall{
		{ID: "call_review", MachineID: "mac", Conversation: "review-conv", Matter: urgentcall.ReviewMatterPrefix + "2026-W49", Why: urgentcall.WhyReview,
			State: urgentcall.CallRinging, Attempt: 1, CreatedAt: now, RangAt: &now},
		{ID: "call_urgent", MachineID: "mac", Conversation: "conv", Matter: "card:x", Why: "rule", State: urgentcall.CallRinging, Attempt: 1, CreatedAt: now, RangAt: &now},
	} {
		if err := ct.st.InsertUrgentCall(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"call_review", "call_urgent"} {
		if w := liveRequest(s, "POST", "/api/v1/assistant/calls/"+id+"/state", `{"state":"answered"}`, phoneDevice); w.Code != http.StatusOK {
			t.Fatalf("answered %s: %d %s", id, w.Code, w.Body)
		}
	}
	calls := liveList(t, s)
	if len(calls) != 1 || calls[0].ID != "call_review" || calls[0].Kind != assistantwire.LiveCallKindReview || calls[0].SessionID != "review-conv" ||
		calls[0].Device.Name != "iPhone" {
		t.Fatalf("calls = %+v", calls)
	}
	if over := s.calls.NextOver(); over.Sub(calls[0].StartedAt) != livecalls.ReviewMost {
		t.Fatalf("a review call is over %v after it was answered", over.Sub(calls[0].StartedAt))
	}
	if w := liveRequest(s, "POST", "/api/v1/assistant/calls/call_review/state", `{"state":"ended","seconds":120}`, phoneDevice); w.Code != http.StatusOK {
		t.Fatalf("ended: %d %s", w.Code, w.Body)
	}
	if calls := liveList(t, s); len(calls) != 0 {
		t.Fatalf("calls after the end = %+v", calls)
	}
	if n := len(liveCallsTold(h)); n != 2 {
		t.Fatalf("live_calls told %d times, want 2 (answered, ended)", n)
	}
}

// TestLiveCallsMessageNamesTheEndedCalls: the root's Host sends the apps the live_calls message, naming the calls
// another device asked to end, so the device each is on hangs up (livecalls' own tests hold which ends it asks for).
func TestLiveCallsMessageNamesTheEndedCalls(t *testing.T) {
	ct, h := newLiveTest(t)
	livecallsHost{ct.s, ct.s, ct.s}.BroadcastLiveCalls(context.Background(), "voice-a1")
	if told := liveCallsTold(h); len(told) != 1 || !slices.Equal(told[0].End, []assistantwire.LiveCallID{"voice-a1"}) {
		t.Fatalf("live_calls told %+v, want one naming voice-a1", told)
	}
}
