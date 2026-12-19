package convtags

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The host only records calls. The real service tests own the effects of a successful or refused mutation.
type hostCall struct {
	op, id, group, color, from, to string
	expected, next                 []group
	tags                           []string
	moves                          []assistantwire.ConversationGroupPlacement
}

type fakeHost struct {
	checked []string
	calls   []hostCall
	changed bool
	err     error
}

func (h *fakeHost) ValidConversationID(id string) bool {
	h.checked = append(h.checked, id)
	return id != "bad id"
}

func (h *fakeHost) record(call hostCall) (bool, error) {
	h.calls = append(h.calls, call)
	return h.changed, h.err
}

func (h *fakeHost) ReplaceGroups(_ context.Context, expected, next []group, moves []assistantwire.ConversationGroupPlacement) (bool, error) {
	return h.record(hostCall{op: "replace", expected: expected, next: next, moves: moves})
}

func (h *fakeHost) MoveConversationToGroup(_ context.Context, id, group, color string, expected []assistantwire.ConversationGroup) (bool, error) {
	return h.record(hostCall{op: "move", id: id, group: group, color: color, expected: expected})
}

func (h *fakeHost) RenameGroup(_ context.Context, from, to string, expected []group) (bool, error) {
	return h.record(hostCall{op: "rename", from: from, to: to, expected: expected})
}

func (h *fakeHost) SetConversationTags(_ context.Context, id string, tags []string) (bool, error) {
	return h.record(hostCall{op: "tags", id: id, tags: tags})
}

type testRoute struct{ method, path, body string }

var (
	replaceRoute = testRoute{http.MethodPut, "/api/v1/assistant/conversation-groups", `{"conversation_groups":[],"expected_conversation_groups":[]}`}
	moveRoute    = testRoute{http.MethodPut, "/api/v1/assistant/conversations/c1/group", `{"group":"trip","expected_conversation_groups":[]}`}
	renameRoute  = testRoute{http.MethodPost, "/api/v1/assistant/conversation-groups/rename", `{"from":"old","to":"new","expected_conversation_groups":[]}`}
	tagsRoute    = testRoute{http.MethodPut, "/api/v1/assistant/conversations/c1/tags", `{"tags":[]}`}
	applyRoute   = testRoute{http.MethodPost, "/api/v1/assistant/conversation-groups/apply", `{"conversation_groups":[],"expected_conversation_groups":[],"moves":[]}`}
)

func (route testRoute) serve(h Host, role, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	Routes(func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, fn) }, h)
	r := httptest.NewRequest(route.method, route.path, strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestRoutesDelegateOneMutation(t *testing.T) {
	// The expected list is what the client saw: do not trim, recolor or reorder it like the proposed list.
	const snapshot = `[{"tag":" second ","color":"teal"},{"tag":"first","color":"gray"}]`
	expected := []group{{Tag: " second ", Color: "teal"}, {Tag: "first", Color: "gray"}}
	for _, tc := range []struct {
		name    string
		route   testRoute
		body    string
		want    hostCall
		changed bool
	}{
		{"replace", replaceRoute, `{"conversation_groups":[{"tag":" trip "}],"expected_conversation_groups":` + snapshot + `}`,
			hostCall{op: "replace", expected: expected, next: []group{{Tag: "trip", Color: "blue"}}}, false},
		{"replace empty", replaceRoute, replaceRoute.body, hostCall{op: "replace", expected: []group{}, next: []group{}}, true},
		{"move", moveRoute, `{"group":" trip ","color":"pink","expected_conversation_groups":` + snapshot + `}`,
			hostCall{op: "move", id: "c1", group: "trip", color: "pink", expected: expected}, true},
		{"leave group", moveRoute, `{"group":"","expected_conversation_groups":[]}`, hostCall{op: "move", id: "c1", expected: []group{}}, false},
		{"rename", renameRoute, `{"from":" old ","to":" new ","expected_conversation_groups":` + snapshot + `}`,
			hostCall{op: "rename", from: "old", to: "new", expected: expected}, true},
		{"rename empty snapshot", renameRoute, renameRoute.body, hostCall{op: "rename", from: "old", to: "new", expected: []group{}}, false},
		{"set tags", tagsRoute, `{"tags":[" planning ","trip","planning"]}`, hostCall{op: "tags", id: "c1", tags: []string{" planning ", "trip", "planning"}}, true},
		{"clear tags", tagsRoute, tagsRoute.body, hostCall{op: "tags", id: "c1", tags: []string{}}, false},
		{"apply a plan", applyRoute, `{"conversation_groups":[{"tag":" trip "}],"expected_conversation_groups":` + snapshot + `,"moves":[{"conversation_id":"c1","group":"trip"},{"conversation_id":"c2","group":""}]}`,
			hostCall{op: "replace", expected: expected, next: []group{{Tag: "trip", Color: "blue"}}, moves: []assistantwire.ConversationGroupPlacement{{ConversationID: "c1", Group: "trip"}, {ConversationID: "c2"}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{changed: tc.changed}
			w := tc.route.serve(h, "full", tc.body)
			if w.Code != http.StatusOK || !reflect.DeepEqual(h.calls, []hostCall{tc.want}) {
				t.Fatalf("status %d, body %s, host calls %#v; want one %#v", w.Code, w.Body, h.calls, tc.want)
			}
			var answer map[string]bool
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || !reflect.DeepEqual(answer, map[string]bool{"ok": true, "changed": tc.changed}) {
				t.Fatalf("answer %s; want ok and host's changed=%t", w.Body, tc.changed)
			}
		})
	}
}

func TestGroupRoutesRejectInvalidSnapshots(t *testing.T) {
	for _, tc := range []struct {
		route        testRoute
		field, other string
	}{
		{moveRoute, "expected_conversation_groups", `"group":"trip"`},
		{renameRoute, "expected_conversation_groups", `"from":"old","to":"new"`},
		{replaceRoute, "expected_conversation_groups", `"conversation_groups":[]`},
		{replaceRoute, "conversation_groups", `"expected_conversation_groups":[]`},
		{applyRoute, "expected_conversation_groups", `"conversation_groups":[],"moves":[]`},
		{applyRoute, "conversation_groups", `"expected_conversation_groups":[],"moves":[]`},
	} {
		key := `,"` + tc.field + `":`
		alias := strings.ToUpper(key)
		for _, bad := range []struct{ name, member string }{
			{"missing", ""}, {"null", key + "null"}, {"not an array", key + "{}"}, {"wrong case", alias + "[]"},
			{"alias cannot replace null", key + "null" + alias + "[]"},
		} {
			if bad.name == "missing" && tc.route.path != replaceRoute.path && tc.route.path != applyRoute.path {
				continue // Only the original Web commands can omit a snapshot.
			}
			t.Run(tc.route.path+"/"+tc.field+"/"+bad.name, func(t *testing.T) {
				body := "{" + tc.other + bad.member + "}"
				h := &fakeHost{}
				if w := tc.route.serve(h, "full", body); w.Code != http.StatusBadRequest || len(h.calls) != 0 {
					t.Fatalf("%s: %d %s, host calls %v", body, w.Code, w.Body, h.calls)
				}
			})
		}
	}
}

func TestRoutesRejectBeforeMutation(t *testing.T) {
	for _, route := range []testRoute{replaceRoute, moveRoute, renameRoute, tagsRoute, applyRoute} {
		h := &fakeHost{}
		if w := route.serve(h, "answer", `{`); w.Code != http.StatusForbidden || len(h.checked) != 0 || len(h.calls) != 0 {
			t.Errorf("%s: answer-only device got %d, checked %v, calls %v", route.path, w.Code, h.checked, h.calls)
		}
		if w := route.serve(h, "", `{`); w.Code != http.StatusBadRequest || len(h.calls) != 0 {
			t.Errorf("%s: malformed body got %d, calls %v", route.path, w.Code, h.calls)
		}
	}
	for _, route := range []testRoute{moveRoute, tagsRoute} {
		route.path = strings.Replace(route.path, "/c1/", "/bad%20id/", 1)
		h := &fakeHost{}
		if w := route.serve(h, "full", route.body); w.Code != http.StatusBadRequest || !reflect.DeepEqual(h.checked, []string{"bad id"}) || len(h.calls) != 0 {
			t.Errorf("%s: invalid ID got %d, checked %v, calls %v", route.path, w.Code, h.checked, h.calls)
		}
	}
	h := &fakeHost{}
	if w := replaceRoute.serve(h, "full", `{"conversation_groups":[{"tag":"trip","color":"red"}],"expected_conversation_groups":[]}`); w.Code != http.StatusBadRequest || len(h.calls) != 0 {
		t.Errorf("invalid proposed list got %d, calls %v", w.Code, h.calls)
	}
}

// A plan's chats are checked before the host sees it: valid ids, each moved once, no more than movesMax.
func TestApplyRouteRefusesBadMoves(t *testing.T) {
	many := make([]string, movesMax+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"conversation_id":"c%d","group":""}`, i)
	}
	for name, moves := range map[string]string{
		"invalid id":  `[{"conversation_id":"bad id","group":"trip"}]`,
		"moved twice": `[{"conversation_id":"c1","group":"trip"},{"conversation_id":"c1","group":""}]`,
		"too many":    "[" + strings.Join(many, ",") + "]",
	} {
		h := &fakeHost{}
		body := `{"conversation_groups":[{"tag":"trip"}],"expected_conversation_groups":[],"moves":` + moves + `}`
		if w := applyRoute.serve(h, "full", body); w.Code != http.StatusBadRequest || len(h.calls) != 0 {
			t.Errorf("%s: got %d %s, host calls %v", name, w.Code, w.Body, h.calls)
		}
	}
}

func TestRoutesMapHostErrors(t *testing.T) {
	for _, tc := range []struct {
		route  testRoute
		err    error
		status int
		code   string
	}{
		{tagsRoute, ErrTagTooLong, http.StatusBadRequest, "bad_request"},
		{tagsRoute, ErrTagTooMany, http.StatusBadRequest, "bad_request"},
		{moveRoute, errGroupsTooMany, http.StatusBadRequest, "bad_request"},
		{moveRoute, errGroupColor, http.StatusBadRequest, "bad_request"},
		{renameRoute, errGroupName, http.StatusBadRequest, "bad_request"},
		{renameRoute, ErrNoGroup, http.StatusNotFound, "not_found"},
		{renameRoute, ErrGroupExists, http.StatusConflict, "conflict"},
		{replaceRoute, ErrGroupsChanged, http.StatusConflict, "conflict"},
		{moveRoute, &rpc.Error{Code: "conversation_deleted", Message: "deleted"}, http.StatusGone, "conversation_deleted"},
		{moveRoute, errors.New("storage failure"), http.StatusInternalServerError, "internal"},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			h := &fakeHost{err: fmt.Errorf("write: %w", tc.err)}
			w := tc.route.serve(h, "full", tc.route.body)
			var answer struct{ Code string }
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != tc.status || answer.Code != tc.code || len(h.calls) != 1 {
				t.Fatalf("got %d %s (%d calls); want %d %q after one call", w.Code, w.Body, len(h.calls), tc.status, tc.code)
			}
		})
	}
}
