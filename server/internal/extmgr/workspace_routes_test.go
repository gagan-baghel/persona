package extmgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const workspaceURL = "/api/v1/extensions/example-lists/-/ui/lists/conversation/"
const workspaceResolve = `{"intent":` + listIntent + `}`

func workspaceSend(operation string) string {
	return `{"intent":` + listIntent + `,"operation_id":"` + operation + `","text":"Review"}`
}

func workspaceReplace(operation string, revision int64) string {
	return fmt.Sprintf(`{"revision":%d,`, revision) + workspaceSend(operation)[1:]
}

func TestWorkspaceHTTPFirstTurn(t *testing.T) {
	manager, _, _, store := workspaceTurnFixture(t)
	server := httptest.NewServer(manager.routes())
	t.Cleanup(server.Close)
	type reply struct {
		status int
		body   map[string]any
	}
	post := func(token, action, body string) reply {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+workspaceURL+action, strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return reply{}
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := server.Client().Do(request)
		if err != nil {
			t.Error(err)
			return reply{}
		}
		defer response.Body.Close()
		result := reply{status: response.StatusCode}
		if err := json.NewDecoder(response.Body).Decode(&result.body); err != nil {
			t.Error(err)
		}
		return result
	}
	initial := post(manager.cfg.Token, "resolve", workspaceResolve)
	if initial.status != 200 || !reflect.DeepEqual(initial.body, map[string]any{"status": "unbound", "revision": float64(0), "start_available": true}) {
		t.Fatalf("preflight: %+v", initial)
	}
	checkWorkspaceRows(t, store, 0)
	results := make(chan reply, 2)
	start := make(chan struct{})
	for _, operation := range []string{firstWorkspaceOp, otherWorkspaceOp} {
		token := deviceToken(operation, roleFull)
		go func() {
			<-start
			results <- post(token, "send", workspaceSend(operation))
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.status != 200 {
		winner, loser = loser, winner
	}
	operation, _ := winner.body["turn_id"].(string)
	if winner.status != 200 || loser.status != 409 || operation != firstWorkspaceOp && operation != otherWorkspaceOp {
		t.Fatalf("competing sends: %+v, %+v", winner, loser)
	}
	if replay := post(manager.cfg.Token, "send", workspaceSend(operation)); !reflect.DeepEqual(replay, winner) {
		t.Fatalf("replay: %+v vs %+v", replay, winner)
	}
	delete(winner.body, "turn_id")
	if !reflect.DeepEqual(winner.body, loser.body) || loser.body["status"] != "active" || loser.body["revision"].(float64) <= 0 {
		t.Fatalf("conflict: %+v vs %+v", loser, winner)
	}
	root := winner.body["conversation"].(map[string]any)
	if len(root) != 2 || root["mid"] != "machine" || !strings.HasPrefix(root["sid"].(string), "root-") {
		t.Fatalf("unexpected target: %v", root)
	}
	winner.body["start_available"] = true
	if resolved := post(manager.cfg.Token, "resolve", workspaceResolve); !reflect.DeepEqual(resolved, winner) {
		t.Fatalf("second visit: %+v", resolved)
	}
	changed := post(manager.cfg.Token, "send", strings.Replace(workspaceSend(operation), "Review", "Changed", 1))
	if changed.status != 409 || changed.body["code"] != "operation_reused" {
		t.Fatalf("changed draft: %+v", changed)
	}
	checkWorkspaceRows(t, store, 1)
}

func TestWorkspaceHTTPAuthority(t *testing.T) {
	manager, _, _, store := workspaceTurnFixture(t)
	handler := manager.routes()
	paired := deviceToken("paired", roleFull)
	testDevices.Store(paired, principal{ID: "paired", Role: roleFull, Paired: true})
	issued := manager.extTokens.issue("example-lists", "Lists", nil)
	request := httptest.NewRequest("POST", workspaceURL+"resolve", strings.NewReader(workspaceResolve))
	request.Header.Set(extwire.HeaderRole, roleFull)
	request.Header.Set(extwire.HeaderOwner, "1")
	response := httptest.NewRecorder()
	manager.ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("missing hub identity: %d", response.Code)
	}
	for _, token := range []string{deviceToken("", roleFull), deviceToken("reader", "answer"), paired, issued} {
		for action, payload := range map[string]string{"resolve": workspaceResolve, "send": workspaceSend(firstWorkspaceOp), "replace": workspaceReplace(firstWorkspaceOp, 1)} {
			if code, body := call(t, handler, "POST", workspaceURL+action, token, payload); code != 403 || body["conversation"] != nil {
				t.Fatalf("unauthorized %s: %d %v", action, code, body)
			}
		}
	}
	bad := func(action, payload string) {
		t.Helper()
		if code, body := call(t, handler, "POST", workspaceURL+action, manager.cfg.Token, payload); code != 400 || body["conversation"] != nil {
			t.Fatalf("invalid %s: %d %v", action, code, body)
		}
	}
	for _, field := range []string{"owner", "installation", "session_id", "machine_id", "system_prompt", "tools", "send_now"} {
		extra := `"` + field + `":"injected",`
		bad("send", `{`+extra+workspaceSend(firstWorkspaceOp)[1:])
		bad("resolve", `{"intent":{`+extra+listIntent[1:]+`}`)
	}
	bad("resolve", strings.Replace(workspaceResolve, "checklist", "unknown", 1))
	bad("resolve", `{"intent":{},`+workspaceResolve[1:])
	bad("resolve", workspaceResolve+`{}`)
	bad("resolve", workspaceSend(firstWorkspaceOp))
	bad("send", workspaceReplace(firstWorkspaceOp, 1))
	bad("send", workspaceSend("invalid"))
	bad("send", strings.Replace(workspaceSend(firstWorkspaceOp), "Review", " ", 1))
	bad("replace", workspaceSend(firstWorkspaceOp))
	bad("replace", workspaceReplace(firstWorkspaceOp, 0))
	bad("send", strings.Replace(workspaceSend(firstWorkspaceOp), "Review", strings.Repeat("x", 100<<10), 1))
	if code, _ := call(t, handler, "POST", strings.Replace(workspaceURL, "/lists/", "/other/", 1)+"resolve", manager.cfg.Token, workspaceResolve); code != 400 {
		t.Fatalf("undeclared page: %d", code)
	}
	manager.opts.WorkspaceTurns = workspaceTurnHost(store, proto.Launcher{Name: "other", Agent: "other"})
	if code, body := call(t, handler, "POST", workspaceURL+"resolve", manager.cfg.Token, workspaceResolve); code != 200 || body["start_available"] != false {
		t.Fatalf("unsupported launcher: %d %v", code, body)
	}
	if code, body := call(t, handler, "POST", workspaceURL+"send", manager.cfg.Token, workspaceSend(firstWorkspaceOp)); code != 503 || body["code"] != "start_unavailable" {
		t.Fatalf("unsupported send: %d %v", code, body)
	}
	checkWorkspaceRows(t, store, 0)
}

func TestWorkspaceHTTPLifecycle(t *testing.T) {
	manager, ctx, target, store := workspaceTurnFixture(t)
	handler := manager.routes()
	post := func(action, payload string, want int, state string) map[string]any {
		t.Helper()
		code, body := call(t, handler, "POST", workspaceURL+action, manager.cfg.Token, payload)
		if code != want || body["status"] != state || (body["conversation"] != nil) != (state == "active" || state == "archived") {
			t.Fatalf("%s: %d %v, want %d %s", action, code, body, want, state)
		}
		return body
	}
	first := post("send", workspaceSend(firstWorkspaceOp), 200, "active")
	revision := int64(first["revision"].(float64))
	session := first["conversation"].(map[string]any)["sid"].(string)
	if err := store.PutSetting(ctx, "assistant.archived", map[string]time.Time{session: time.Now()}); err != nil {
		t.Fatal(err)
	}
	post("resolve", workspaceResolve, 200, "archived")
	post("send", workspaceSend(otherWorkspaceOp), 409, "archived")
	post("replace", workspaceReplace(otherWorkspaceOp, revision+1), 409, "archived")
	next := post("replace", workspaceReplace(otherWorkspaceOp, revision), 200, "active")
	if reflect.DeepEqual(next["conversation"], first["conversation"]) || !reflect.DeepEqual(next, post("replace", workspaceReplace(otherWorkspaceOp, revision), 200, "active")) {
		t.Fatal("replacement did not reserve exactly one new root")
	}
	if stale := post("send", workspaceSend(firstWorkspaceOp), 409, "active"); stale["turn_id"] != nil || !reflect.DeepEqual(stale["conversation"], next["conversation"]) {
		t.Fatalf("old receipt attributed to replacement: %v", stale)
	}
	if err := manager.WorkspaceObjectDeleted(ctx, target, int64(next["revision"].(float64))); err != nil {
		t.Fatal(err)
	}
	invalid := post("resolve", workspaceResolve, 200, "invalidated")
	const third = "07156a76-321a-46a6-87ac-d85d25f67022"
	post("send", workspaceSend(third), 409, "invalidated")
	fresh := post("replace", workspaceReplace(third, int64(invalid["revision"].(float64))), 200, "active")
	if err := manager.UnbindWorkspaceConversation(ctx, target, int64(fresh["revision"].(float64))); err != nil {
		t.Fatal(err)
	}
	post("resolve", workspaceResolve, 200, "unbound")
	post("send", workspaceSend("924d8bf5-68cf-42d7-a3c2-0c59460bf672"), 200, "active")
	if err := manager.extensions.reg.SetEnabled(ctx, target.installed.Record.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if code, body := call(t, handler, "POST", workspaceURL+"resolve", manager.cfg.Token, workspaceResolve); code != 404 || body["conversation"] != nil {
		t.Fatalf("disabled installation: %d %v", code, body)
	}
}

func TestWorkspaceHTTPApprovedRefresh(t *testing.T) {
	fixture := writableWorkspace(t)
	manager := fixture.manager
	manager.extensions.h = manager
	runtime := &hubExtension{}
	manager.extensions.byID[fixture.target.installed.Record.ID] = runtime
	t.Cleanup(runtime.invalid.retire)
	if !slices.Contains(manager.report().Features, "extension_ui_conversation_v1") {
		t.Fatal("manager report omitted conversation support")
	}
	code, body := call(t, manager.routes(), "POST", workspaceURL+"resolve", manager.cfg.Token, workspaceResolve)
	if code != 200 || !reflect.DeepEqual(body["conversation"], map[string]any{"mid": fixture.root.MachineID, "sid": fixture.root.SessionID}) {
		t.Fatalf("tool binding differs from preflight: %d %v", code, body)
	}
	if result := fixture.call(fixture.ctx, workspaceRead, `{}`); result.IsError || result.Content[0].Text != exampleProjection {
		t.Fatalf("bound projection: %+v", result)
	}
	agents, only := manager.AgentTools(connector.WithWorkspaceDiscovery(fixture.ctx, fixture.root.MachineID, "ordinary"), true)
	for _, tool := range append(agents, only...) {
		if tool.Name == workspaceRead || tool.Name == workspaceApply || tool.Name == "sample_private" {
			t.Fatalf("ordinary Assistant acquired %s", tool.Name)
		}
	}
	durable := fixture.pendingChange(t)
	flush := func() []map[string]any {
		manager.extensions.tellInvalid(runtime, fixture.target.installed)
		return hubOf(manager).broadcastsOf("extension_ui")
	}
	if got := flush(); len(got) != 0 {
		t.Fatalf("refresh before approval: %v", got)
	}
	for range 2 {
		if _, err := manager.ExecuteDurableApproval(foreignResolutionCtx(), durable, workspaceAnswer(true)); err != nil {
			t.Fatal(err)
		}
		if got := flush(); len(got) != 1 || !reflect.DeepEqual(got[0], map[string]any{"type": "extension_ui", "extension": "example-lists", "id": "lists", "invalidate": true}) {
			t.Fatalf("expected one page-only refresh: %v", got)
		}
	}
	if fixture.provider.applied.Load() != 1 {
		t.Fatal("approval replay ran the connector twice")
	}
}
