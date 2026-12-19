package modruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestStoredQuestionRemainsAvailableWithoutBriefing(t *testing.T) {
	var r Runtime
	pending := true
	r.Bind("POST /api/v1/later/{id}/handled", schedule.LaterHandledHandler(func(_ context.Context, id string, _ time.Time) (bool, error) {
		if id != "held-question" || !pending {
			return false, nil
		}
		pending = false
		return true, nil
	}), true)
	info := testInfo("other-hot")
	info.HotReload = true
	r.Load([]modapi.Module{testModule{info, func(modapi.Host) error { return nil }}}, nil,
		modapi.Ports{}, nil, identity, t.Logf)
	if err := r.Publish(settings.ModuleSwitch{Disabled: []string{"other-hot"}}, func(bool) {}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		roles []string
		id    string
		code  int
	}{
		{[]string{"", "answer"}, "held-question", http.StatusForbidden},
		{[]string{"full", "answer"}, "held-question", http.StatusForbidden},
		{[]string{"full"}, "%20", http.StatusConflict},
		{[]string{"full"}, "held-question", http.StatusOK},
		{[]string{"full"}, "held-question", http.StatusConflict},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/later/"+test.id+"/handled", nil)
		for _, role := range test.roles {
			req.Header.Add(assistantwire.RoleHeader, role)
		}
		out := httptest.NewRecorder()
		r.ServeHTTP(out, req)
		if out.Code != test.code {
			t.Errorf("handle stored question as %v: %d %s, want %d", test.roles, out.Code, out.Body, test.code)
		}
	}
}
