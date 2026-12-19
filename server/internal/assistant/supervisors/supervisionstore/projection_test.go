package supervisionstore_test

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/server/internal/extwire"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	a "github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
)

func TestLeadersScopeCompatibilityAndPrivacy(t *testing.T) {

	d := a.Open(nil, "main-1", "", nil).Shared(new(a.Cache), []string{"lead-dir-1"}, func(_ context.Context, add func(string, string, string)) {
		add("space-alpha", "lead-space-1", "Private title")
	}, nil)
	directions := func(context.Context) ([]map[string]any, error) {
		return []map[string]any{{"id": "lead-dir-1", "name": "Direction"}, {"id": "past-1", "ended": true}}, nil
	}
	read := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.Leaders(d, w, httptest.NewRequest("GET", "/leaders"+query, nil), directions, func(context.Context, string) bool { return true })
		return w
	}
	legacy := read("")
	if got := read("?scope=direction"); got.Code != 200 || got.Body.String() != legacy.Body.String() {
		t.Fatalf("legacy differs: %s / %s", legacy.Body, got.Body)
	}
	if strings.Contains(legacy.Body.String(), "space_slug") || strings.Contains(legacy.Body.String(), "lead-space-1") {
		t.Fatal(legacy.Body)
	}
	for query, want := range map[string]int{"?scope=space": 1, "?scope=all": 2} {
		w := read(query)
		var body struct {
			Leaders []map[string]any `json:"leaders"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Leaders) != want {
			t.Fatal(w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "Private title") || strings.Contains(w.Body.String(), "past-1") || strings.Contains(w.Body.String(), "lead-space-1") || strings.Contains(w.Body.String(), "space-alpha") {
			t.Fatal(w.Body)
		}
		for _, row := range body.Leaders {
			if _, ok := row["space_slug"]; !ok {
				t.Fatal(row)
			}
		}
	}
	if got := read("?scope=invalid"); got.Code != 400 || !strings.Contains(got.Body.String(), `"code":"bad_request"`) || !strings.Contains(got.Body.String(), `"error":"`) {
		t.Fatal(got.Code, got.Body)
	}
}

func TestSpaceTreePrivacyAndCounts(t *testing.T) {
	seat := []a.Record{{ID: "lead-space-1", Space: "space-alpha", Scope: "space", Name: "Alpha"}}
	counts := wire.SupervisorProjectionCounts{}
	for _, state := range []string{"working", "needs_you", "review", "stuck", "waiting", "planned"} {
		a.AddTreeCount(&counts, state)
	}
	groups := []wire.SpaceSupervisorProjection{{ID: "lead-space-1", Name: "Secret title", Counts: counts, Running: true, Tasks: []wire.SupervisorProjectionTask{{ID: "todo-1", Title: "Secret work", State: wire.SupervisorProjectionStateWorking, Agents: []wire.SupervisorProjectionAgent{{MachineID: "node-a", SessionID: "agent-1", Title: "Secret agent", State: "working"}}}}}}
	progress := func(string) *wire.SupervisorProjectionProgress {
		return &wire.SupervisorProjectionProgress{Doing: "Secret details", Links: []string{"https://example.com/review"}, At: time.Now().UTC()}
	}
	for _, hidden := range []bool{false, true} {
		got, err := a.SpaceTrees(t.Context(), seat, groups, func(context.Context, string) bool { return hidden }, progress)
		if err != nil || len(got) != 1 || got[0].Counts != counts || !got[0].Running || got[0].SpaceSlug != "space-alpha" {
			t.Fatal(got, err)
		}
		raw, _ := json.Marshal(got)
		if hidden && (strings.Contains(string(raw), "Secret") || len(got[0].Tasks) != 0 || got[0].Progress != nil || !got[0].Private) {
			t.Fatal(string(raw))
		}
		if !hidden && (len(got[0].Tasks) != 1 || got[0].Progress == nil || got[0].Progress.Doing != "Secret details") {
			t.Fatal(string(raw))
		}
		if err := wire.Validate("SpaceSupervisorProjection", got[0]); err != nil {
			t.Fatal(err)
		}
	}
	if groups[0].Name != "Secret title" || len(groups[0].Tasks) != 1 {
		t.Fatal("original tree was mutated")
	}
}

func TestLeadersSpaceScopeAuthorization(t *testing.T) {
	d := a.Open(nil, "main-1", "", nil).Shared(new(a.Cache), []string{"lead-dir-1"}, func(_ context.Context, add func(string, string, string)) { add("space-alpha", "lead-space-1", "Alpha") }, nil)
	directions := func(context.Context) ([]map[string]any, error) {
		return []map[string]any{{"id": "lead-dir-1", "name": "Direction"}}, nil
	}
	for _, scope := range []string{"", "direction", "space", "all"} {
		for _, test := range []struct {
			role, extension, grants string
			allowed                 bool
		}{
			{"extension", "example-extension", extwire.ScopeLeadersRead, false},
			{"extension", "example-extension", extwire.ScopeLeadersRead + "," + extwire.ScopeSpaces, true},
			{"extension", "", extwire.ScopeSpaces, false},
			{"full", "example-extension", "", false},
			{"answer", "", "", false}, {"full", "", "", true}, {"", "", "", true},
		} {
			req := httptest.NewRequest("GET", "/leaders?scope="+scope, nil)
			req.Header.Set(extwire.HeaderRole, test.role)
			req.Header.Set(extwire.HeaderExtension, test.extension)
			req.Header.Set(extwire.HeaderScopes, test.grants)
			w := httptest.NewRecorder()
			a.Leaders(d, w, req, directions)
			want := 200
			if (scope == "space" || scope == "all") && !test.allowed {
				want = 403
			}
			if w.Code != want {
				t.Fatalf("scope=%q role=%q grants=%q: %d %s", scope, test.role, test.grants, w.Code, w.Body)
			}
			if want == 403 && strings.Contains(w.Body.String(), "space-alpha") {
				t.Fatal(w.Body)
			}
		}
	}
}
