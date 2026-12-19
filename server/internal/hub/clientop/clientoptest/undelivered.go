package clientoptest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// OpenRefusal connects the Hub's real send handler and manager bus to a node that returns the given refusal.
type OpenRefusal func(*testing.T, error) (send func(string) *httptest.ResponseRecorder, keeps func() []assistantwire.KeepUndeliveredParams)

// A connection that drops before the send's result is known is kept too, with the original attempt's start time: the
// manager must look for it in the transcript before trying again, not resend blindly and not leave it only "unknown".
func CheckSendWithUnknownOutcomeIsKeptForLandedCheck(t *testing.T, open OpenRefusal) {
	send, keeps := open(t, &rpc.Error{Code: assistantwire.CodeDeliveryUnknown, Message: "connection lost", Data: json.RawMessage(`{"delivered":"unknown"}`)})
	started := time.Now()
	w := send(`{"text":"check whether this landed","client_msg_id":"keep-unknown"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"delivered":"later"`) {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	kept := keeps()
	if len(kept) != 1 || kept[0].Code != assistantwire.CodeDeliveryUnknown {
		t.Fatalf("kept %+v, want one delivery_unknown", kept)
	}
	if kept[0].TriedAt.IsZero() || kept[0].TriedAt.Before(started) || time.Since(kept[0].TriedAt) > time.Minute {
		t.Fatalf("first attempt started at %s, want a recent start not before %s", kept[0].TriedAt, started)
	}
}

// Another 409 refusal (here a launcher of another kind) is not a wait: the owner still gets it, and nothing is kept.
func CheckSendRefusedForAnotherReasonIsNotKept(t *testing.T, open OpenRefusal) {
	send, keeps := open(t, &rpc.Error{Code: assistantwire.CodeLauncherOtherKind, Message: "another kind", Data: json.RawMessage(`{"delivered":"none"}`)})
	if w := send(`{"text":"hi","client_msg_id":"keep-other"}`); w.Code != http.StatusConflict {
		t.Fatalf("answer: %d %s, want 409", w.Code, w.Body)
	}
	if kept := keeps(); len(kept) != 0 {
		t.Fatalf("kept %+v", kept)
	}
}

// A conversation whose runtime can no longer read it (404 not_found, reason session_unreadable) fails immediately
// instead of being kept and retried for a day (#17176).
func CheckSendToUnreadableConversationIsNotKept(t *testing.T, open OpenRefusal) {
	const raw = "Failed to read session s1; retry, or load it with session/load"
	send, keeps := open(t, &rpc.Error{
		Code:    proto.CodeNotFound,
		Message: raw,
		Data:    json.RawMessage(`{"delivered":"none","reason":"session_unreadable"}`),
	})
	w := send(`{"text":"hi","client_msg_id":"keep-unreadable"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("answer: %d %s, want 404", w.Code, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["code"] != proto.CodeNotFound || out["reason"] != proto.NotFoundSessionUnreadable || out["delivered"] != "none" || out["detail"] != raw {
		t.Fatalf("unexpected body: %v", out)
	}
	if kept := keeps(); len(kept) != 0 {
		t.Fatalf("kept %+v", kept)
	}
}

// When the node refuses a send only because background tasks remain running (CodeConversationBusy with
// reason="background_tasks"), the hub forwards the blocker and task details to assistant.keep_undelivered
// and returns the kept message carrying the blocker reason.
func CheckSendRefusedBackgroundTasksForwardsBlockerAndTasksToKept(t *testing.T, open OpenRefusal) {
	started := time.Now().UTC().Add(-12 * time.Minute).Truncate(time.Second)
	rawData, err := json.Marshal(map[string]any{
		"delivered":              "none",
		"reason":                 assistantwire.BusyReasonBackgroundTasks,
		"background_tasks_count": 1,
		"background_tasks": []proto.BlockingBackgroundTask{
			{Description: "sleep 4200", StartedAt: started},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	send, keeps := open(t, &rpc.Error{
		Code:    assistantwire.CodeConversationBusy,
		Message: "This conversation's information categories changed, and 1 background task is still running (sleep 4200).",
		Data:    rawData,
	})
	w := send(`{"text":"ping","client_msg_id":"keep-bg"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"delivered":"later"`) {
		t.Fatalf("answer: %d %s, want 202 delivered:later", w.Code, w.Body)
	}
	kept := keeps()
	if len(kept) != 1 {
		t.Fatalf("kept %d messages, want 1", len(kept))
	}
	if kept[0].Code != assistantwire.CodeConversationBusy ||
		kept[0].Blocker != proto.UndeliveredBlockerBackgroundTasks ||
		kept[0].BackgroundTasksCount != 1 ||
		len(kept[0].BackgroundTasks) != 1 ||
		kept[0].BackgroundTasks[0].Description != "sleep 4200" ||
		!kept[0].BackgroundTasks[0].StartedAt.Equal(started) {
		t.Fatalf("kept[0] = %+v, want background_tasks blocker and task metadata", kept[0])
	}
}

// CheckLegacyFirstOwnerAuthSend exercises the first send and a replay of its ID across a rolling upgrade.
// An explicit unknown outcome takes priority over the sign-in refusal.
func CheckLegacyFirstOwnerAuthSend(t *testing.T, open OpenRefusal) {
	for _, tc := range []struct{ name, data, wantCode string }{
		{"legacy without delivery metadata", `{"launcher":"agy@work","secret":"private-value"}`, "auth_required"},
		{"none", `{"delivered":"none","launcher":"agy@work","secret":"private-value"}`, "auth_required"},
		{"unknown", `{"delivered":"unknown","launcher":"agy@work","secret":"private-value"}`, assistantwire.CodeDeliveryUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			send, keeps := open(t, &rpc.Error{
				Code: "auth_required", Message: "private-value",
				Data: json.RawMessage(tc.data),
			})
			for range 2 {
				w := send(`{"text":"recover this","client_msg_id":"legacy-id"}`)
				if w.Code != http.StatusAccepted || strings.Contains(w.Body.String(), "private-value") {
					t.Fatalf("answer: %d %s", w.Code, w.Body)
				}
			}
			kept := keeps()
			if len(kept) != 1 || kept[0].Code != tc.wantCode || kept[0].Launcher != "agy@work" ||
				kept[0].Params["text"] != "recover this" || kept[0].Params["client_msg_id"] != "legacy-id" ||
				kept[0].TriedAt.IsZero() == (tc.wantCode == assistantwire.CodeDeliveryUnknown) || strings.Contains(kept[0].Error, "private-value") {
				t.Fatalf("expected one sanitized keep request with code %q, got %+v", tc.wantCode, kept)
			}
		})
	}
}
