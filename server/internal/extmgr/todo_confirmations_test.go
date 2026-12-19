package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/wireids"
)

func confirmationPost(t *testing.T, w *botWorld, key string) todoConfirmationReply {
	t.Helper()
	body, _ := json.Marshal(todoConfirmationRequest{SourceTodoRequest: assistantwire.SourceTodoRequest{Source: "connector-A", SourceKey: key, Title: "Follow up"}})
	req := httptest.NewRequest("POST", "/api/v1/bots/feishu/todo-confirmations", strings.NewReader(string(body)))
	req.Header.Set(assistantwire.RoleHeader, "extension")
	req.Header.Set(assistantwire.ExtensionHeader, "extension-A")
	out := httptest.NewRecorder()
	w.h.postTodoConfirmation(out, req)
	if out.Code != 200 {
		t.Fatalf("confirmation: %d %s", out.Code, out.Body.String())
	}
	var rec todoConfirmationReply
	if err := json.Unmarshal(out.Body.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func confirmationPress(id, choice, operator, chat string) *botcard.CardAction {
	raw, _ := json.Marshal(map[string]any{"operator": map[string]string{"open_id": operator}, "action": map[string]any{"value": map[string]string{"a": "todo_confirm", "id": id, "choice": choice}}, "context": map[string]string{"open_chat_id": chat, "open_message_id": "om_confirmation"}})
	var a botcard.CardAction
	_ = json.Unmarshal(raw, &a)
	return &a
}

func TestTodoConfirmationZeroPrecreationAndConcurrentOwnerAcceptance(t *testing.T) {
	w := newBotWorld(t)
	w.pair(t)
	var mu sync.Mutex
	todos := map[string]string{}
	w.a.on(assistantwire.MethodHTTP, func(raw json.RawMessage) (any, error) {
		var req assistantwire.HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.Method != "POST" || req.Path != "/api/v1/todos/from-source" || req.Header[assistantwire.ExtensionHeader][0] != "extension-A" {
			return nil, fmt.Errorf("wrong source create route or scope: %+v", req)
		}
		var in assistantwire.SourceTodoRequest
		if err := json.Unmarshal(req.Body, &in); err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		key := in.Source + "/" + in.SourceKey
		id, exists := todos[key]
		if !exists {
			id = "todo_" + in.SourceKey
			todos[key] = id
		}
		body, _ := json.Marshal(assistantwire.SourceTodoReply{TodoID: wireids.TodoID(id), Created: !exists})
		return assistantwire.HTTPResponse{Status: 200, Body: body}, nil
	})
	accepted := confirmationPost(t, w, "message-42")
	if again := confirmationPost(t, w, "message-42"); again.ID != accepted.ID {
		t.Fatal("request retry changed id")
	}
	rejected := confirmationPost(t, w, "reject")
	ignored := confirmationPost(t, w, "ignore")
	expired := confirmationPost(t, w, "expire")
	if len(todos) != 0 || len(w.a.got(assistantwire.MethodHTTP)) != 0 {
		t.Fatal("sending or retrying confirmation created a to-do")
	}
	api, set := w.h.botAPI()
	ctx := botcard.WithOfficialConnection(context.Background())
	_, err := w.st.UpdateSetting(ctx, todoConfirmationPrefix+expired.ID, func(raw json.RawMessage) (json.RawMessage, error) {
		var rec todoConfirmation
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, err
		}
		rec.ExpiresAt = time.Unix(1, 0)
		return json.Marshal(rec)
	})
	if err != nil {
		t.Fatal(err)
	}
	w.h.todoConfirmationAction(ctx, api, set, api.AppID(), set.Owner.ChatID, confirmationPress(rejected.ID, "reject", set.Owner.OpenID, set.Owner.ChatID))
	w.h.todoConfirmationAction(ctx, api, set, api.AppID(), set.Owner.ChatID, confirmationPress(rejected.ID, "accept", set.Owner.OpenID, set.Owner.ChatID))
	w.h.todoConfirmationAction(ctx, api, set, api.AppID(), set.Owner.ChatID, confirmationPress(expired.ID, "accept", set.Owner.OpenID, set.Owner.ChatID))
	var ignoredRecord todoConfirmation
	if _, err := w.st.Setting(ctx, todoConfirmationPrefix+ignored.ID, &ignoredRecord); err != nil {
		t.Fatal(err)
	}
	if ignoredRecord.State != "pending" || len(todos) != 0 || len(w.a.got(assistantwire.MethodHTTP)) != 0 {
		t.Fatal("ignored, rejected or expired request created a to-do")
	}
	for _, tc := range []struct {
		owner, chat, app string
		official         bool
	}{
		{"ou_other", set.Owner.ChatID, api.AppID(), true},
		{set.Owner.OpenID, "oc_group", api.AppID(), true},
		{set.Owner.OpenID, "", api.AppID(), true},
		{set.Owner.OpenID, set.Owner.ChatID, "other_app", true},
		{set.Owner.OpenID, set.Owner.ChatID, api.AppID(), false},
	} {
		pressCtx := context.Background()
		if tc.official {
			pressCtx = botcard.WithOfficialConnection(pressCtx)
		}
		response := w.h.todoConfirmationAction(pressCtx, api, set, tc.app, tc.chat, confirmationPress(accepted.ID, "accept", tc.owner, tc.chat))
		encoded, _ := json.Marshal(response)
		if !strings.Contains(string(encoded), "error") {
			t.Fatalf("unauthorized press not explicitly refused: %s", encoded)
		}
	}
	if len(w.a.got(assistantwire.MethodHTTP)) != 0 {
		t.Fatal("unauthorized callback reached create")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.h.todoConfirmationAction(ctx, api, set, api.AppID(), set.Owner.ChatID, confirmationPress(accepted.ID, "accept", set.Owner.OpenID, set.Owner.ChatID))
		}()
	}
	wg.Wait()
	w.h.todoConfirmationAction(ctx, api, set, api.AppID(), set.Owner.ChatID, confirmationPress(accepted.ID, "accept", set.Owner.OpenID, set.Owner.ChatID))
	if len(todos) != 1 {
		t.Fatalf("created %d to-dos", len(todos))
	}
	var stored todoConfirmation
	if _, err := w.st.Setting(ctx, todoConfirmationPrefix+accepted.ID, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.State != "accepted" || stored.TodoID != "todo_message-42" {
		t.Fatalf("accepted receipt: %+v", stored)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("id", accepted.ID)
	req.Header.Set(assistantwire.RoleHeader, "extension")
	req.Header.Set(assistantwire.ExtensionHeader, "extension-B")
	out := httptest.NewRecorder()
	w.h.getTodoConfirmation(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("other extension read request: %d", out.Code)
	}
}

func TestTodoConfirmationExpiryAndPairingFence(t *testing.T) {
	st := newBotStore()
	ctx := context.Background()
	at := time.Unix(1700000000, 0)
	seed := func(key string) todoConfirmation {
		rec := todoConfirmation{ID: key, Scope: "owner", AppID: "bot", Owner: "owner", Chat: "private", ExpiresAt: at.Add(time.Minute), State: "pending"}
		if err := st.PutSetting(ctx, todoConfirmationPrefix+key, rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	seed("expiry")
	rec, err := claimTodoConfirmation(ctx, st, "expiry", "bot", "owner", "private", "accept", at.Add(time.Minute))
	if err != nil || rec.State != "expired" {
		t.Fatalf("exact expiry: %+v %v", rec, err)
	}
	seed("pairing")
	if _, err := claimTodoConfirmation(ctx, st, "pairing", "bot", "other", "private", "accept", at); err == nil {
		t.Fatal("other paired owner accepted")
	}
	seed("accepted")
	rec, err = claimTodoConfirmation(ctx, st, "accepted", "bot", "owner", "private", "accept", at)
	if err != nil || rec.State != "accepting" {
		t.Fatalf("accept: %+v %v", rec, err)
	}
	rec, err = claimTodoConfirmation(ctx, st, "accepted", "bot", "owner", "private", "accept", at.Add(time.Hour))
	if err != nil || rec.State != "accepting" {
		t.Fatalf("accepted retry lost durable acceptance: %+v %v", rec, err)
	}
}
