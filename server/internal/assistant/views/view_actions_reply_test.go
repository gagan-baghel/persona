package views

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestViewReplyValidatedByServer(t *testing.T) {
	raw := []byte(`{"fallback":"Form","sections":[{"items":[{"type":"field","name":"priority","label":"优先级","kind":"choice","choices":[{"value":"normal"},{"value":"high"}]},{"type":"field","name":"notify","label":"通知","kind":"toggle"},{"type":"button","title":"Submit","action":{"id":"submit","reply":"Server reply","submit":true,"confirm":"Confirm?"}}]}]}`)
	v, err := wire.ParseAssistantView(raw)
	if err != nil {
		t.Fatal(err)
	}
	base := ViewActionInput{Action: "submit", Values: map[string]string{"priority": "high", "notify": "true"}, ClientMsgID: "client", Confirmed: true, ExpectedVersion: 1}
	text, values, err := ViewReplyMessage(v, `item#0/1<"`, base)
	if err != nil || !strings.HasPrefix(text, "Server reply") || !strings.Contains(text, "优先级：high") || !strings.Contains(text, `&lt;&#34;`) || !json.Valid(values) {
		t.Fatalf("%s %s %v", text, values, err)
	}
	for _, change := range []func(*ViewActionInput){
		func(in *ViewActionInput) { in.Confirmed = false },
		func(in *ViewActionInput) { in.ExpectedVersion = 0 }, // confirm binds the version the user saw
		func(in *ViewActionInput) { in.Action = "unknown" },
		func(in *ViewActionInput) { in.Values = map[string]string{"priority": "urgent", "notify": "true"} },
		func(in *ViewActionInput) { in.Values = map[string]string{"priority": "normal", "notify": "yes"} },
		func(in *ViewActionInput) {
			in.Values = map[string]string{"priority": "normal", "notify": "true", "password": "secret"}
		},
		func(in *ViewActionInput) { in.Values = map[string]string{"priority": "normal"} },
	} {
		in := base
		change(&in)
		if _, _, err := ViewReplyMessage(v, "key", in); err == nil {
			t.Fatal("invalid form accepted")
		}
	}
}

func TestViewReplyIdempotentResponse(t *testing.T) {
	a := db.AssistantViewActionRow{Key: "key", Action: "yes", ClientMsgID: "client", Values: json.RawMessage(`{"a":"b"}`), Status: "sent", At: time.Now()}
	for _, tc := range []struct {
		in     ViewActionInput
		status int
	}{
		{ViewActionInput{Action: "yes", ClientMsgID: "client", Values: map[string]string{"a": "b"}}, 200},
		{ViewActionInput{Action: "yes", ClientMsgID: "other", Values: map[string]string{"a": "b"}}, 409},
		{ViewActionInput{Action: "no", ClientMsgID: "client", Values: map[string]string{"a": "b"}}, 409},
		{ViewActionInput{Action: "yes", ClientMsgID: "client", Values: map[string]string{"a": "changed"}}, 409},
		{ViewActionInput{Action: "yes", ClientMsgID: "client", Values: map[string]string{"a": "b"}, ExpectedVersion: 3}, 200}, // stored before versions
	} {
		w := httptest.NewRecorder()
		writeViewAction(w, a, tc.in)
		if w.Code != tc.status {
			t.Fatalf("status %d, wanted %d: %s", w.Code, tc.status, w.Body.String())
		}
	}
}
