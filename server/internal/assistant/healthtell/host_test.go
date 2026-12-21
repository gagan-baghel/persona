package healthtell

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is Tell Health's Host in its tests: the platform's fake (its store is a tellStore), the assistant's
// computer, which conversations are still open in Health, and what the delivery sent, started and told.
type fakeHost struct {
	*platformtest.FakeBase
	mu        sync.Mutex
	machine   string
	open      map[string]bool // machine/session -> still there and the Health space's
	claude    bool
	startErr  error
	sendErr   error
	sent      []string // machine/session text clientMsgID
	starts    []assistantwire.StartParams
	spoke     []assistantwire.SessionRef
	reported  []string
	unconfirm int
}

var _ Host = (*fakeHost)(nil)

func newFake(t *testing.T) (*Component, *fakeHost, *tellStore) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t), machine: "mac", open: map[string]bool{}}
	st := &tellStore{MemStore: &platformtest.MemStore{}}
	h.SetStore(st)
	h.SetDevices(assistantwire.Device{ID: "mac", Online: true})
	return New(h), h, st
}

func (h *fakeHost) AnswerOnly(r *http.Request) bool {
	return r.Header.Get(assistantwire.RoleHeader) == "answer"
}

func (h *fakeHost) ClaudeHealthStart(context.Context, string) bool { return h.claude }

func (h *fakeHost) MachineID(context.Context) string { return h.machine }

func (h *fakeHost) NoteReportTurn(session string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reported = append(h.reported, session)
}

func (h *fakeHost) SendText(_ context.Context, ref assistantwire.SessionRef, text, clientMsgID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, ref.MachineID+"/"+ref.SessionID+" "+text+" "+clientMsgID)
	return h.sendErr
}

func (h *fakeHost) SendUnknown(err error) bool { return errors.Is(err, context.DeadlineExceeded) }

func (h *fakeHost) StartUserSignedIn(_ context.Context, p assistantwire.StartParams) (proto.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starts = append(h.starts, p)
	if h.startErr != nil {
		return proto.Session{}, h.startErr
	}
	return proto.Session{MachineID: p.MachineID, SessionID: p.NewSessionID}, nil
}

func (h *fakeHost) TellUnconfirmed(context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unconfirm++
}

func (h *fakeHost) TrainingChatOpen(_ context.Context, machine, session string, _ bool) bool {
	return h.open[machine+"/"+session]
}

func (h *fakeHost) UserSpoke(_ context.Context, ref assistantwire.SessionRef) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.spoke = append(h.spoke, ref)
}

// tellStore keeps the sentences as the database does: one row per client id, pending in receipt order.
type tellStore struct {
	*platformtest.MemStore
	mu   sync.Mutex
	rows []db.HealthTell
}

func (st *tellStore) InsertHealthTell(_ context.Context, r db.HealthTell) (db.HealthTell, bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, old := range st.rows {
		if old.ClientID == r.ClientID {
			return old, false, nil
		}
	}
	r.CreatedAt, r.UpdatedAt, r.Status = time.Now(), time.Now(), assistantwire.HealthTellReceived
	st.rows = append(st.rows, r)
	return r, true, nil
}

func (st *tellStore) HealthTellsPending(_ context.Context, limit int) ([]db.HealthTell, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.HealthTell
	for _, r := range st.rows {
		if r.Status == assistantwire.HealthTellReceived && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (st *tellStore) ReserveHealthTellTarget(_ context.Context, id, machine, session string) (db.HealthTell, error) {
	r := st.find(id)
	if r.MachineID == "" && r.SessionID == "" && r.NewSessionID == "" {
		r.MachineID, r.SessionID = machine, session
	}
	return *r, nil
}

func (st *tellStore) ReserveHealthTellSession(_ context.Context, id, sid string) (string, error) {
	r := st.find(id)
	if r.NewSessionID == "" {
		r.NewSessionID, r.MachineID, r.SessionID = sid, "", ""
	}
	return r.NewSessionID, nil
}

func (st *tellStore) SetHealthTellResult(_ context.Context, id, status, machine, session, errText string, tried bool) (bool, error) {
	r := st.find(id)
	if r.Status != assistantwire.HealthTellReceived {
		return false, nil
	}
	r.Status, r.Error, r.UpdatedAt = status, errText, time.Now()
	if tried {
		r.Attempts++
	}
	if status == assistantwire.HealthTellDelivered {
		r.MachineID, r.SessionID = machine, session
	}
	return true, nil
}

func (st *tellStore) find(id string) *db.HealthTell {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.rows {
		if st.rows[i].ID == id {
			return &st.rows[i]
		}
	}
	panic("no row " + id)
}

func (st *tellStore) only(t *testing.T) db.HealthTell {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.rows) != 1 {
		t.Fatalf("rows = %+v, want one", st.rows)
	}
	return st.rows[0]
}

func tell(h *fakeHost, role, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/health/tell", strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	h.Route("POST /api/v1/assistant/health/tell")(w, r)
	return w
}

func TestTellKeepsTheSentenceBeforeAnyDelivery(t *testing.T) {
	c, h, st := newFake(t)
	c.Routes()
	if w := tell(h, "extension", `{"client_id":"watch-client-1","text":"hello"}`); w.Code != http.StatusForbidden {
		t.Fatalf("extension role: %d %s", w.Code, w.Body)
	}
	if w := tell(h, "answer", `{"client_id":"watch-client-1","text":" squats \u0007done "}`); w.Code != http.StatusAccepted {
		t.Fatalf("answer role: %d %s", w.Code, w.Body)
	}
	select {
	case <-c.healthTells.wakeup():
	default:
		t.Fatal("a new sentence did not wake the delivery")
	}
	if w := tell(h, "full", `{"client_id":"watch-client-1","text":"again"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"duplicate":true`) {
		t.Fatalf("retry of the same client id: %d %s", w.Code, w.Body)
	}
	if w := tell(h, "full", `{"client_id":"short","text":"x"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("short client id: %d %s", w.Code, w.Body)
	}
	if r := st.only(t); r.Text != "squats done" || r.Source != "shortcut" || !strings.HasPrefix(r.ID, "tell_") || len(h.sent)+len(h.starts) != 0 {
		t.Fatalf("receipt %+v, sent %v, starts %v", r, h.sent, h.starts)
	}
}

func TestTellContinuesTheDaysTrainingChat(t *testing.T) {
	c, h, st := newFake(t)
	ctx := t.Context()
	r, _, _ := st.InsertHealthTell(ctx, db.HealthTell{ID: "tell_a", ClientID: "client-a", Text: "bench 60kg"})
	h.open["mac/train-1"] = true
	c.KeepTrainingChat(ctx, r.CreatedAt.UTC().Format("2006-01-02"), assistantwire.SessionRef{MachineID: "mac", SessionID: "train-1"}, true)
	c.healthTellRound(ctx, st)
	if got := st.only(t); got.Status != assistantwire.HealthTellDelivered || got.SessionID != "train-1" || got.MachineID != "mac" {
		t.Fatalf("row %+v", got)
	}
	if len(h.sent) != 1 || h.sent[0] != "mac/train-1 bench 60kg health-tell:"+r.ID || len(h.starts) != 0 {
		t.Fatalf("sent %v, starts %v", h.sent, h.starts)
	}
	if len(h.spoke) != 1 || len(h.reported) != 1 || h.reported[0] != "train-1" || h.unconfirm != 0 {
		t.Fatalf("spoke %v, reported %v, unconfirmed %d", h.spoke, h.reported, h.unconfirm)
	}
}

func TestTellStartsAHealthChatWhenTheTrainingChatIsGone(t *testing.T) {
	c, h, st := newFake(t)
	ctx := t.Context()
	r, _, _ := st.InsertHealthTell(ctx, db.HealthTell{ID: "tell_b", ClientID: "client-b", Text: "ran 5k"})
	day := r.CreatedAt.UTC().Format("2006-01-02")
	c.KeepTrainingChat(ctx, day, assistantwire.SessionRef{MachineID: "mac", SessionID: "deleted"}, true)
	if _, ok := c.TrainingChat(ctx, day); ok {
		t.Fatal("a chat that is no longer open is still the training chat")
	}
	c.healthTellRound(ctx, st)
	got := st.only(t)
	if len(h.starts) != 1 || h.starts[0].Space != identity.SpaceHealth || h.starts[0].MachineID != "mac" || h.starts[0].NewSessionID != got.NewSessionID || h.starts[0].Text != "ran 5k" {
		t.Fatalf("starts %+v, row %+v", h.starts, got)
	}
	if got.Status != assistantwire.HealthTellDelivered || got.SessionID != got.NewSessionID || len(h.sent) != 0 {
		t.Fatalf("row %+v, sent %v", got, h.sent)
	}
	h.open["mac/"+got.NewSessionID] = true
	if ref, ok := c.TrainingChat(ctx, day); !ok || ref.SessionID != got.NewSessionID {
		t.Fatalf("training chat after the start = %+v %v", ref, ok)
	}
}

func TestTellGivesUpAnUncertainStartOnlyOutsideClaude(t *testing.T) {
	for _, claude := range []bool{false, true} {
		c, h, st := newFake(t)
		ctx := t.Context()
		h.claude, h.startErr = claude, context.DeadlineExceeded
		st.InsertHealthTell(ctx, db.HealthTell{ID: "tell_c", ClientID: "client-c", Text: "rest day"})
		c.healthTellRound(ctx, st)
		got := st.only(t)
		want, unconfirmed := assistantwire.HealthTellFailed, 1
		if claude {
			want, unconfirmed = assistantwire.HealthTellReceived, 0
		}
		if got.Status != want || got.Attempts != 1 || h.unconfirm != unconfirmed {
			t.Fatalf("claude=%v: row %+v, unconfirmed %d", claude, got, h.unconfirm)
		}
	}
}

func TestTellWaitsWhileTheComputerIsOffline(t *testing.T) {
	c, h, st := newFake(t)
	ctx := t.Context()
	h.SetDevices(assistantwire.Device{ID: "mac"})
	st.InsertHealthTell(ctx, db.HealthTell{ID: "tell_d", ClientID: "client-d", Text: "stretch"})
	if c.healthTellRound(ctx, st) {
		t.Fatal("an offline round asked for another")
	}
	if got := st.only(t); got.Status != assistantwire.HealthTellReceived || got.Attempts != 0 || len(h.starts)+len(h.sent) != 0 {
		t.Fatalf("offline: row %+v, starts %v, sent %v", got, h.starts, h.sent)
	}
	// Listed as online, the computer may still answer the start as offline: that is no attempt either.
	h.SetDevices(assistantwire.Device{ID: "mac", Online: true})
	h.startErr = apierr.ErrOffline
	if c.healthTellRound(ctx, st) {
		t.Fatal("an offline start asked for another round")
	}
	if got := st.only(t); got.Status != assistantwire.HealthTellReceived || got.Attempts != 0 || len(h.starts) != 1 || h.unconfirm != 0 {
		t.Fatalf("offline start: row %+v, starts %v, unconfirmed %d", got, h.starts, h.unconfirm)
	}
}

func TestOngoingHealthRoutesTellAndWorkoutsAcrossDays(t *testing.T) {
	c, h, st := newFake(t)
	ctx := t.Context()
	setMode := func(on bool) {
		t.Helper()
		if err := st.PutSetting(ctx, settings.ProfileKey, map[string]bool{"health_main_chat": on}); err != nil {
			t.Fatal(err)
		}
	}
	setMode(true)
	create := func(id string, at time.Time) db.HealthTell {
		t.Helper()
		row, _, err := st.InsertHealthTell(ctx, db.HealthTell{ID: id, ClientID: id, Text: "A workout note"})
		if err != nil {
			t.Fatal(err)
		}
		row.CreatedAt = at
		if advance, failed := c.deliverHealthTell(ctx, st, row); !advance || failed {
			t.Fatalf("delivery did not finish: advance=%t failed=%t", advance, failed)
		}
		return row
	}
	midnight := time.Now().UTC().Truncate(24 * time.Hour)
	create("first-tell", midnight.Add(-time.Nanosecond))
	if len(h.starts) != 1 {
		t.Fatalf("starts = %v", h.starts)
	}
	sid := h.starts[0].NewSessionID
	h.open["mac/"+sid] = true
	create("second-tell", midnight)
	if len(h.starts) != 1 || len(h.sent) != 1 || !strings.HasPrefix(h.sent[0], "mac/"+sid+" ") {
		t.Fatalf("midnight split the conversation: starts=%v sends=%v", h.starts, h.sent)
	}
	for _, day := range []string{"", "2001-01-01", "2001-01-02"} {
		task, route, err := c.RouteWorkout(ctx, schedule.Task{Space: identity.SpaceHealth, WorkoutID: "report"}, day)
		route.Release()
		if err != nil || task.SessionID != sid || !route.UsesOngoingChat() {
			t.Fatalf("workout with training day %q targets %q: err=%v", day, task.SessionID, err)
		}
	}
	start := assistantwire.StartParams{Space: identity.SpaceHealth, Text: "another question"}
	c.KeepManualMainChat(ctx, start, proto.Session{MachineID: "mac", SessionID: "temporary"})
	if got := c.MainChat(ctx); got.SessionID != sid {
		t.Fatalf("temporary conversation replaced %s with %s", sid, got.SessionID)
	}
	delete(h.open, "mac/"+sid)
	create("third-tell", time.Now())
	if len(h.starts) != 2 || h.starts[1].NewSessionID == sid {
		t.Fatalf("unavailable chat was not replaced: %v", h.starts)
	}
	replacement := h.starts[1].NewSessionID
	h.open["mac/"+replacement] = true
	setMode(false)
	task, routing, err := c.RouteWorkout(ctx, schedule.Task{Space: identity.SpaceHealth, WorkoutID: "report"}, "")
	if err != nil || task.SessionID != "" || routing.UsesOngoingChat() || c.MainChat(ctx).SessionID != "" {
		t.Fatalf("off mode still uses ongoing routing: %q err=%v", task.SessionID, err)
	}
	setMode(true)
	if got := c.MainChat(ctx); got.SessionID != replacement {
		t.Fatalf("turning back on chose %s, want %s", got.SessionID, replacement)
	}
}

func TestOngoingHealthWorkoutAndManualStartShareOnePointer(t *testing.T) {
	c, h, st := newFake(t)
	ctx := t.Context()
	if err := st.PutSetting(ctx, settings.ProfileKey, map[string]bool{"health_main_chat": true}); err != nil {
		t.Fatal(err)
	}
	task := schedule.Task{Space: identity.SpaceHealth, WorkoutID: "report", SessionID: "older", RunSessionID: "earlier-run"}
	first, route, err := c.RouteWorkout(ctx, task, "")
	if err != nil || !route.UsesOngoingChat() || first.SessionID != "" || first.RunSessionID != "" {
		t.Fatalf("first report should start a chat: %+v err=%v", first, err)
	}
	var done sync.WaitGroup
	done.Go(func() {
		c.KeepManualMainChat(ctx, assistantwire.StartParams{Space: identity.SpaceHealth, Text: "Another question"}, proto.Session{MachineID: "mac", SessionID: "manual"})
		second, route, err := c.RouteWorkout(ctx, task, "")
		defer route.Release()
		if err != nil || second.SessionID != "first" {
			t.Errorf("second report selected %q err=%v", second.SessionID, err)
		}
	})
	h.open["mac/first"] = true
	route.Keep(assistantwire.SessionRef{MachineID: "mac", SessionID: "first"}, false)
	route.Release()
	done.Wait()
}
