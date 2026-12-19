package readiness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is the component's Host in its tests: the platform's fake, no main conversation, no fleet and no models
// behind it. A test that needs one of those answers gives this struct the field that says it.
type fakeHost struct {
	*platformtest.FakeBase
}

func (fakeHost) HistoryTimeout() time.Duration { return time.Second }

func (fakeHost) LatestTurnError(proto.Session) (text, kind string) { return "", "" }

func (fakeHost) MainChat(context.Context) (machine, conversation string, replaced bool) {
	return "", "", false
}

func (fakeHost) MainLauncherNow(context.Context) string { return "claude" }

func (fakeHost) MainSession(context.Context, string, string) (proto.Session, bool) {
	return proto.Session{}, false
}

func (fakeHost) Models() *models.Component { return nil }

func (fakeHost) NodeAnnounced(string, string) bool { return false }

func (fakeHost) PendingAssistantMachine(context.Context) (assistantwire.Device, bool) {
	return assistantwire.Device{}, false
}

func (fakeHost) SendModel(context.Context, string, string, map[string]any, i18n.Lang) error {
	return nil
}

func (fakeHost) SessionTurnErrorCode(proto.Session) string { return "" }

func (fakeHost) TurnErrorCode(string) string { return "" }

var _ Host = fakeHost{}

// The component is made from a Host alone, serves its two routes on it, and keeps the user's "Later" in the Host's
// store: a dismiss without a body dismisses, one that says false takes it back.
func TestNewTakesNoService(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(fakeHost{base})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	c.Routes()
	want := []string{"GET /api/v1/assistant/readiness", "POST /api/v1/assistant/readiness/dismiss"}
	if got := base.Patterns(); !slices.Equal(got, want) {
		t.Fatalf("routes %v, want %v", got, want)
	}
	dismiss := base.Route("POST /api/v1/assistant/readiness/dismiss")
	for _, tc := range []struct {
		body string
		want bool
	}{{"", true}, {`{"dismissed":false}`, false}, {`{"dismissed":true}`, true}} {
		w := httptest.NewRecorder()
		dismiss(w, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/readiness/dismiss", strings.NewReader(tc.body)))
		if w.Code != http.StatusOK {
			t.Fatalf("dismiss %q: %d %s", tc.body, w.Code, w.Body)
		}
		rec := New(fakeHost{base}).RecordNow(context.Background()) // read again from the store, not the component's copy
		if rec.Dismissed != tc.want || (rec.DismissedAt != nil) != tc.want {
			t.Fatalf("dismiss %q: kept %+v", tc.body, rec)
		}
	}
}
