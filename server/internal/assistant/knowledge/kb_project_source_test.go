package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A project's freshness and its reference-only policy over HTTP and RPC, moved from the root package's
// TestKBProjectFreshnessHTTPRPCAndTools (#22701). What the root's kb tools say of them is its
// TestKBProjectFreshnessTools; a reference-only project with a cancelled to-do is its
// TestKBProjectPolicyAndSourceClosureLeaveCancelledTaskClosed.

type projectSourceModel struct{}

func (projectSourceModel) JSONMax(_ context.Context, _, _ string, _ int, out any) error {
	return json.Unmarshal([]byte(`{"summary":"Original project summary","one_line":"Original one line"}`), out)
}

func TestKBProjectFreshnessHTTPAndRPC(t *testing.T) {
	ctx := context.Background()
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	e.Model, e.ModelFor = projectSourceModel{}, nil
	update := func(raw string) {
		t.Helper()
		if _, handled, err := s.Request(ctx, assistantwire.MethodKBUpdate, json.RawMessage(raw)); !handled || err != nil {
			t.Fatalf("kb.update %s: %v", raw, err)
		}
	}
	update(`{"kind":"projects","id":"garden","log":"Original evidence"}`)
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("refresh = %d", n)
	}
	update(`{"kind":"projects","id":"garden","summary":"Owner summary","log":"Newer evidence"}`)
	do := func(method, path, payload, role string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		r.Header.Set(assistantwire.RoleHeader, role)
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	listPath := "/api/v1/kb/projects"
	itemPath := listPath + "/garden"
	var list assistantwire.KBListResult
	var detail assistantwire.KBGetResult
	for _, read := range []struct {
		path string
		into any
	}{{listPath, &list}, {itemPath, &detail}} {
		w := do(http.MethodGet, read.path, "", "")
		if err := json.Unmarshal(w.Body.Bytes(), read.into); w.Code != http.StatusOK || err != nil {
			t.Fatalf("GET %s: %d %s (%v)", read.path, w.Code, w.Body, err)
		}
	}
	if len(list.Items) != 1 || detail.Detail == nil || detail.Detail.Freshness == nil || !detail.Detail.Freshness.NeedsReview ||
		!reflect.DeepEqual(list.Items[0].Freshness, detail.Detail.Freshness) || detail.Detail.Summary != "Owner summary\n" {
		t.Fatalf("HTTP list/detail disagree: %+v / %+v", list, detail)
	}
	getRPC := func(method, raw string) any {
		t.Helper()
		out, handled, err := s.Request(ctx, method, json.RawMessage(raw))
		if !handled || err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return out
	}
	rpcList := getRPC(assistantwire.MethodKBList, `{"kind":"projects"}`).(assistantwire.KBListResult)
	rpcDetail := getRPC(assistantwire.MethodKBGet, `{"kind":"projects","id":"garden"}`).(assistantwire.KBGetResult)
	for _, view := range []*kbwire.ProjectFreshness{rpcList.Items[0].Freshness, rpcDetail.Detail.Freshness} {
		if !reflect.DeepEqual(view, detail.Detail.Freshness) {
			t.Fatalf("HTTP and RPC disagree: %+v / %+v", view, detail.Detail.Freshness)
		}
	}
	if w := do(http.MethodPut, itemPath, `{"one_line":"fake"}`, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "one_line") {
		t.Fatalf("HTTP let an unsupported field through: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodPut, itemPath, `{"project_mode":"reference-only"}`, roleExtension); w.Code != http.StatusForbidden {
		t.Fatalf("legacy extension could change the policy: %d %s", w.Code, w.Body)
	}

	if w := do(http.MethodPut, itemPath, `{"project_mode":"reference-only","source_urls":["https://example.org/garden"],"aliases":["Garden notes"]}`, ""); w.Code != http.StatusOK {
		t.Fatalf("could not set reference-only: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodPut, itemPath, `{"log":"Forbidden detail","summary":"Forbidden summary"}`, ""); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "log, summary") {
		t.Fatalf("HTTP did not refuse both fields: %d %s", w.Code, w.Body)
	}
	if _, _, err := s.Request(ctx, assistantwire.MethodKBUpdate, json.RawMessage(`{"kind":"projects","id":"Garden notes","summary":"Forbidden summary"}`)); err == nil || !strings.Contains(err.Error(), "reference-only") {
		t.Fatalf("kb.update bypassed the boundary: %v", err)
	}
	for _, attempt := range []struct{ arg, reason string }{
		{`"log":"Forbidden detail"`, "reference-only"},
		{`"project_mode":"full"`, "unknown field"},
	} {
		wrapped, err := json.Marshal(assistantwire.KBExtensionUpdate{Extension: "example", Params: json.RawMessage(`{"kind":"projects","id":"garden",` + attempt.arg + `}`)})
		if err != nil {
			t.Fatal(err)
		}
		_, handled, err := s.Request(ctx, assistantwire.MethodKBExtensionUpdate, wrapped)
		var rpcErr *rpc.Error
		if !handled || !errors.As(err, &rpcErr) || rpcErr.Code != "invalid_params" || !strings.Contains(rpcErr.Message, attempt.reason) {
			t.Fatalf("extension RPC bypassed the boundary: %v", err)
		}
	}
	w := do(http.MethodGet, itemPath, "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"project_mode":"reference-only"`) ||
		!strings.Contains(w.Body.String(), "https://example.org/garden") || !strings.Contains(w.Body.String(), "Owner summary") ||
		strings.Contains(w.Body.String(), "Forbidden") {
		t.Fatalf("policy or historical data lost: %d %s", w.Code, w.Body)
	}
}
