package reviews

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/appointments"
	"github.com/nwverse/persona/server/internal/assistant/integrationcatalog"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestWeeklyCompatUnavailableSettings(test *testing.T) {
	bridge := NewWeeklyCompat(nil)
	if _, err := bridge.Setting(test.Context()); !errors.Is(err, storage.ErrUnavailable) {
		test.Fatal(err)
	}
	if _, err := bridge.PrepareSetting(test.Context(), nil); !errors.Is(err, storage.ErrUnavailable) {
		test.Fatal(err)
	}
}

type meetingHost struct {
	*cutoverHost
	cards atomic.Int32
}

func (host *meetingHost) Insert(ctx context.Context, row db.TodoRow) error {
	return host.phone.database.CreateTodo(ctx, row)
}

func (host *meetingHost) Change(ctx context.Context, row db.TodoAppointment, edit *db.TodoEdit) error {
	ctx = db.WithAppointmentGuard(ctx, row)
	if edit == nil {
		return host.phone.database.DeleteTodo(ctx, row.TodoID)
	}
	_, err := host.phone.database.EditTodo(ctx, row.TodoID, *edit, time.Now().UTC())
	return err
}

func (host *meetingHost) Ask(context.Context, string, json.RawMessage) (string, error) {
	host.cards.Add(1)
	return appointments.CardPrefix + rand.Text(), nil
}

func (host *meetingHost) request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if !strings.HasPrefix(method, "appointments.") {
		return nil, errors.New("unavailable")
	}
	value, err := appointments.Request(ctx, method, params, host, host.phone.database, "", host.zone, i18n.En)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func TestWeeklyOwnerBookingAndCall(test *testing.T) {
	database := reviewDatabase(test)
	putLegacy(test, database, "weekly_review.review.2026-W40", assistantwire.WeeklyReview{
		ID: "2026-W40", State: "ready", Title: "Planning", Version: 1, To: "2026-10-05T00:00:00Z",
	})
	putLegacy(test, database, "assistant", json.RawMessage(`{"weekly_review":`+custom+`}`))
	host := &meetingHost{cutoverHost: &cutoverHost{phone: &cutoverPhone{replayPhone: replayPhone{database: database}}, zone: time.UTC}}
	client := startWeeklyWith(test, database, time.UTC, host.request)
	client.exerciseOwnerMeeting(test, host)
	var refs, tombstones int
	checkWeekly(test, database.QueryRow(test.Context(), `SELECT count(DISTINCT external_ref), count(*) FILTER (WHERE todo_id IS NULL)
		FROM todo_appointments WHERE installation=$1 AND external_ref <> '2026-W40'`, WeeklyID).Scan(&refs, &tombstones))
	if refs != 3 || tombstones != 2 {
		test.Fatalf("references=%d tombstones=%d", refs, tombstones)
	}
}

func (client *weeklyClient) exerciseOwnerMeeting(test *testing.T, host *meetingHost) *assistantwire.WeeklyReviewMeeting {
	test.Helper()
	ctx, database := test.Context(), host.phone.database
	read := func(body string) *assistantwire.WeeklyReviewMeeting {
		test.Helper()
		method, path := "POST", meeting
		if body == "" {
			method, path = "GET", detail
		}
		var review assistantwire.WeeklyReview
		raw := client.send(test, method, path, body, "full", 200)
		if bytes.Contains(raw, []byte(`"appointment_ref"`)) || bytes.Contains(raw, []byte(`"approval_id"`)) {
			test.Fatal("private authorization or reference escaped the bridge")
		}
		checkWeekly(test, json.Unmarshal(raw, &review))
		if review.ID != "2026-W40" || review.Meeting == nil || host.cards.Load() != 0 {
			test.Fatalf("review=%+v cards=%d", review, host.cards.Load())
		}
		return review.Meeting
	}
	book := func() *assistantwire.WeeklyReviewMeeting {
		test.Helper()
		offer := read("")
		if len(offer.Slots) == 0 {
			test.Fatal("missing slots")
		}
		picked := read(`{"choice":"slot","at":"` + offer.Slots[0] + `"}`)
		if picked.At != offer.Slots[0] || picked.TodoID == "" || read("").TodoID != picked.TodoID {
			test.Fatalf("booking: %+v", picked)
		}
		return picked
	}
	for _, headers := range []http.Header{nil, {assistantwire.RoleHeader: {"full", "full"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"sample"}},
		{assistantwire.RoleHeader: {"full"}, extwire.HeaderPaired: {"1"}}} {
		req := httptest.NewRequest("POST", meeting, strings.NewReader(`{"choice":"call"}`))
		for name, values := range headers {
			for _, value := range values {
				req.Header.Add(name, value)
			}
		}
		reply := httptest.NewRecorder()
		client.mux.ServeHTTP(reply, req)
		if reply.Code != http.StatusForbidden {
			test.Fatalf("unsafe meeting mutation: %d", reply.Code)
		}
	}
	for _, field := range []string{`"preview":true`, `"approval_id":"intent_forged"`, `"appointment_ref":"foreign"`} {
		client.send(test, "POST", meeting, `{"choice":"call",`+field+`}`, "full", 400)
	}
	first := book()
	if raw := client.send(test, "GET", detail, "", "answer", 200); bytes.Contains(raw, []byte(first.TodoID)) {
		test.Fatal("read-only request exposed an owner to-do identifier")
	}
	if repeated := read(`{"choice":"slot","at":"` + first.At + `"}`); repeated.TodoID != first.TodoID {
		test.Fatal("retry replaced the existing booking")
	}
	if moved := book(); moved.TodoID != first.TodoID || moved.At == first.At {
		test.Fatalf("move: %+v", moved)
	}
	checkWeekly(test, database.DeleteTodo(ctx, string(first.TodoID)))
	second := book()
	if second.TodoID == first.TodoID {
		test.Fatal("reused deleted to-do")
	}
	read(`{"choice":"skip"}`)
	third := book()
	if third.TodoID == second.TodoID {
		test.Fatal("reused cancelled to-do")
	}
	slot, err := client.host.BuiltinInstallation(ctx, WeeklyID)
	checkWeekly(test, err)
	autonomous := httptest.NewRequest("POST", meeting, strings.NewReader(`{"choice":"call"}`))
	autonomous.Header.Set(assistantwire.RoleHeader, "full")
	pending := httptest.NewRecorder()
	checkWeekly(test, slot.Dispatch(pending, autonomous, meeting))
	if pending.Code != http.StatusConflict || host.cards.Load() != 1 || host.phone.rings.Load() != 0 {
		test.Fatalf("unapproved call: status=%d cards=%d rings=%d", pending.Code, host.cards.Load(), host.phone.rings.Load())
	}
	host.cards.Store(0)
	if called := read(`{"choice":"call"}`); called.TodoID != third.TodoID || called.Call != "ringing" || host.phone.rings.Load() != 1 {
		test.Fatalf("manual call: %+v, rings=%d", called, host.phone.rings.Load())
	}
	var why, matter string
	checkWeekly(test, database.QueryRow(ctx, `SELECT why, matter FROM urgent_calls`).Scan(&why, &matter))
	if why != "review" || matter != "appointment:review:2026-W40" {
		test.Fatalf("wrong review destination: %q %q", why, matter)
	}
	return third
}

const (
	collection = "/api/v1/weekly-reviews"
	detail     = collection + "/2026-W40"
	meeting    = detail + "/meeting"
	custom     = `{"enabled":false,"time":"14:30","weekday":2,"sources":{"knowledge":false},"call":"notify"}`
)

type weeklyClient struct {
	WeeklyCompat
	mux         *http.ServeMux
	unavailable atomic.Bool
}

func startWeekly(test *testing.T, database *db.DB) *weeklyClient {
	return startWeeklyWith(test, database, time.UTC, nil)
}

func startWeeklyWith(test *testing.T, database *db.DB, zone *time.Location, assistant func(context.Context, string, json.RawMessage) (json.RawMessage, error)) *weeklyClient {
	test.Helper()
	return startWeeklyAt(test, database, zone, assistant, weeklyHome(test), "")
}

func weeklyHome(test *testing.T) string {
	test.Helper()
	dir, err := os.MkdirTemp("", "wr-")
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func startWeeklyAt(test *testing.T, database *db.DB, zone *time.Location, assistant func(context.Context, string, json.RawMessage) (json.RawMessage, error), dir, caFile string) *weeklyClient {
	test.Helper()
	client := &weeklyClient{mux: http.NewServeMux()}
	config := &extmgr.Config{Listen: ":18660", Token: rand.Text(), PublicURL: "http://hub.example:18660"}
	config.ExtensionMarket.CAFile = caFile
	host := extmgr.New(extmgr.Options{
		Dir: dir, Store: database, Config: config,
		BuiltinBootstraps:    map[string]extension.BuiltinBootstrap{WeeklyID: WeeklyBootstrap(zone)},
		BuiltinModuleAliases: []string{WeeklyID}, Timezone: zone.String, Lang: func() i18n.Lang { return i18n.En },
		Assistant: func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			if assistant != nil {
				return assistant(ctx, method, params)
			}
			if client.unavailable.Load() || method != assistantwire.MethodAppointmentsAvailability && method != assistantwire.MethodAppointmentsStatus {
				return nil, errors.New("unavailable")
			}
			value, err := appointments.Request(ctx, method, params, nil, database, "", time.UTC, i18n.En)
			if err != nil {
				return nil, err
			}
			return json.Marshal(value)
		},
	})
	ctx, cancel := context.WithCancel(test.Context())
	done := make(chan error, 1)
	go func() { done <- host.Run(ctx) }()
	test.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				test.Error(err)
			}
		case <-time.After(15 * time.Second):
			test.Error("manager did not stop")
		}
	})
	select {
	case <-host.Started():
	case <-time.After(15 * time.Second):
		test.Fatal("manager did not start")
	}
	client.WeeklyCompat = NewWeeklyCompat(host)
	BindWeekly(func() WeeklyCompat { return client.WeeklyCompat }, func(pattern string, handler http.HandlerFunc) { client.mux.HandleFunc(pattern, handler) }, func() platform.Store { return database })
	return client
}

func (client *weeklyClient) send(test *testing.T, method, path, body, role string, status int) []byte {
	test.Helper()
	req := httptest.NewRequestWithContext(test.Context(), method, path, strings.NewReader(body))
	req.Header.Set(assistantwire.RoleHeader, role)
	reply := httptest.NewRecorder()
	client.mux.ServeHTTP(reply, req)
	if reply.Code != status {
		test.Fatalf("%s %s: %d want %d: %.200s", method, path, reply.Code, status, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func (client *weeklyClient) checkAlias(test *testing.T, enabled bool) {
	test.Helper()
	view := assistantwire.ModuleSwitchView{Disabled: []string{WeeklyID}, Loaded: []string{"other"}}
	features, err := client.Project(test.Context(), &view, []string{"module." + WeeklyID, "module.other"})
	if err != nil || !slices.Contains(view.HotReload, WeeklyID) || slices.Contains(view.Disabled, WeeklyID) == enabled ||
		slices.Contains(view.Loaded, WeeklyID) != enabled || slices.Contains(features, "module."+WeeklyID) != enabled || !slices.Contains(features, "module.other") {
		test.Fatalf("alias: %+v %v %v", view, features, err)
	}
	input := integrationcatalog.NewInput(integrationcatalog.Read(client.host.CapabilityExtensions(test.Context())), integrationcatalog.Source[channel.View]{},
		integrationcatalog.Source[assistantwire.IntegrationConnectorRead]{}, integrationcatalog.Source[assistantwire.IntegrationSubscriptionRead]{}, nil)
	catalog := integrationcatalog.NewCapabilities("assistant", input, nil, []string{WeeklyID}, i18n.En).Catalog()
	for _, item := range catalog.Items {
		if item.Ref.ID != WeeklyID {
			continue
		}
		state := item.ModuleLifecycle
		if state == nil || state.ModuleID != WeeklyID || state.Compiled || !state.HotReload || state.RestartRequired || state.Loaded != enabled || state.Enabled != enabled {
			test.Fatalf("incorrect alias lifecycle: %+v", state)
		}
		return
	}
	test.Fatal("missing catalog provider")
}

func TestWeeklyCompatArchiveAndRoutes(test *testing.T) {
	database := reviewDatabase(test)
	ctx := test.Context()
	putLegacy(test, database, "modules", db.ModuleSwitch{Disabled: []string{WeeklyID}})
	putLegacy(test, database, "assistant", json.RawMessage(`{"weekly_review":`+custom+`,"other":true}`))
	putLegacy(test, database, "weekly_review.index", json.RawMessage(`{"reviews":[{"id":"2026-W39"}]}`))
	putLegacy(test, database, "weekly_review.review.2026-W39", json.RawMessage(`null`))
	putLegacy(test, database, "weekly_review.review.2025-W53", json.RawMessage(`{}`))
	putLegacy(test, database, "weekly_review.digest.2026-10-02", json.RawMessage(`{"date":"2026-10-02"}`))
	putLegacy(test, database, "weekly_review.digest.2026-02-30", json.RawMessage(`{}`))
	for _, key := range []string{"pushed", "schedule"} {
		putLegacy(test, database, "weekly_review."+key, json.RawMessage(`{"week":"2026-W40"}`))
	}
	lead := strings.Repeat("一日", 32<<10)
	history := assistantwire.WeeklyReview{ID: "2026-W40", State: "ready", Version: 2, Title: "Original", Pages: []assistantwire.WeeklyReviewPage{{Kind: "summary", Lead: lead}}, Meeting: &assistantwire.WeeklyReviewMeeting{State: "offered", Minutes: 15}}
	putLegacy(test, database, "weekly_review.review.2026-W40", history)
	var original []byte
	checkWeekly(test, database.QueryRow(ctx, `SELECT value::text FROM settings WHERE key='weekly_review.review.2026-W40'`).Scan(&original))
	client := startWeekly(test, database)
	state := savedState(test, database)
	if len(state.Entries) != 6 || len(state.Blobs) != 1 {
		test.Fatalf("entries %d, blobs %d", len(state.Entries), len(state.Blobs))
	}
	for _, key := range []string{"index", "review.2026-W40", "digest.2026-10-02", "pushed", "schedule", "settings"} {
		if state.Entries[key].Revision == "" {
			test.Fatalf("missing %s", key)
		}
	}
	dormant, err := client.host.BuiltinInstallation(ctx, WeeklyID)
	if err != nil {
		test.Fatal(err)
	}
	raw, err := dormant.Archive(ctx, "review.2026-W40", readBlobReference)
	if err != nil || !bytes.Equal(original, raw) {
		test.Fatalf("archive did not preserve %d bytes: %d, %v", len(original), len(raw), err)
	}
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`null`))
	putLegacy(test, database, "assistant", json.RawMessage(`{}`))
	checkHistory := func(active bool) {
		test.Helper()
		var list assistantwire.WeeklyReviewList
		if err := json.Unmarshal(client.send(test, "GET", collection, "", "answer", 200), &list); err != nil || len(list.Reviews) != 1 || list.Reviews[0].ID != history.ID || list.Reviews[0].Title != history.Title {
			test.Fatalf("index: %+v, %v", list, err)
		}
		var review assistantwire.WeeklyReview
		if err := json.Unmarshal(client.send(test, "GET", detail, "", "answer", 200), &review); err != nil || review.ID != history.ID || review.Version != 2 || len(review.Pages) != 1 || review.Pages[0].Lead != lead || (review.Meeting != nil) != active {
			test.Fatalf("history: %v, meeting=%+v", err, review.Meeting)
		}
		client.send(test, "GET", collection+"/2025-W53", "", "full", 404)
		client.send(test, "GET", collection+"/2026-W39", "", "full", 404)
	}
	client.checkAlias(test, false)
	checkHistory(false)
	client.send(test, "POST", collection, "", "full", 405)
	client.send(test, "POST", meeting, `{}`, "full", 404)
	client.send(test, "GET", weeklySettingsPath, "", "full", 404)
	client.send(test, "PUT", weeklySettingsPath, custom, "full", 404)
	var runtime string
	if err := database.QueryRow(ctx, `SELECT runtime FROM extension_storage_spaces WHERE plugin=$1`, WeeklyID).Scan(&runtime); err != nil || runtime != "" {
		test.Fatalf("archive started runtime: %q %v", runtime, err)
	}
	if err := client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"); err != nil {
		test.Fatal(err)
	}
	client.checkAlias(test, true)
	checkHistory(true)
	if _, err := dormant.Archive(ctx, "index", nil); err == nil {
		test.Fatal("stale dormant archive still accessible")
	}
	for _, roles := range [][]string{{"full", "answer"}, nil} {
		req := httptest.NewRequest("POST", collection, nil)
		for _, role := range roles {
			req.Header.Add(assistantwire.RoleHeader, role)
		}
		if roles == nil {
			req.Header.Set(assistantwire.ExtensionHeader, "caller")
		}
		reply := httptest.NewRecorder()
		client.mux.ServeHTTP(reply, req)
		if reply.Code != http.StatusForbidden {
			test.Fatalf("unsafe mutation: %d", reply.Code)
		}
	}
	for _, role := range []string{"answer", "extension", ""} {
		client.send(test, "POST", collection, "", role, 403)
		client.send(test, "PUT", weeklySettingsPath, custom, role, 403)
		client.send(test, "POST", meeting, `{}`, role, 403)
	}
	client.send(test, "PUT", weeklySettingsPath, strings.Repeat(" ", 8193), "full", 413)
	client.send(test, "POST", meeting, strings.Repeat(" ", 1025), "full", 413)
	client.send(test, "POST", collection+"/2025-W53/meeting", `{}`, "full", 404)
	client.send(test, "POST", meeting, `{"choice":"slot"}`, "full", 400)
	client.send(test, "POST", meeting, `{"choice":"call"}`, "full", 409)
	client.unavailable.Store(true)
	client.send(test, "POST", meeting, `{"choice":"skip"}`, "full", 503)
	client.unavailable.Store(false)
	client.send(test, "POST", meeting, `{"choice":"skip"}`, "full", 200)
	client.send(test, "PUT", weeklySettingsPath, `{}`, "full", 400)
	var effective assistantwire.WeeklyReviewSettings
	for _, body := range [][]byte{client.send(test, "GET", weeklySettingsPath, "", "answer", 200), client.send(test, "PUT", weeklySettingsPath, `{"enabled":false,"time":"14:30","weekday":2,"sources":{}}`, "full", 200)} {
		if err := json.Unmarshal(body, &effective); err != nil || effective.Time != "14:30" || effective.Call != "notify" || effective.Sources.Knowledge || !effective.Sources.Todos {
			test.Fatalf("settings: %+v %v", effective, err)
		}
	}
	slot, err := client.host.BuiltinInstallation(ctx, WeeklyID)
	if err != nil {
		test.Fatal(err)
	}
	if err := client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "disabled"}, "test"); err != nil {
		test.Fatal(err)
	}
	client.checkAlias(test, false)
	checkHistory(false)
	if err := slot.SetEnabled(ctx, true, "test"); err == nil {
		test.Fatal("stale alias re-enabled a newer installation state")
	}
	if err := client.Switch(ctx, assistantwire.ModuleSwitchUpdate{Module: WeeklyID, State: "enabled"}, "test"); err != nil {
		test.Fatal(err)
	}
	req := httptest.NewRequest("GET", collection, nil)
	req.Header.Set(assistantwire.RoleHeader, "full")
	if err := slot.Dispatch(httptest.NewRecorder(), req, collection); !errors.Is(err, storage.ErrStale) {
		test.Fatalf("stale installation dispatch: %v", err)
	}
	var started assistantwire.WeeklyReview
	if err := json.Unmarshal(client.send(test, "POST", collection, "", "full", 202), &started); err != nil || started.State != assistantwire.WeeklyReviewStatePreparing {
		test.Fatalf("manual preparation: %v %v", started.State, err)
	}
}

func TestWeeklyCompatFailedImportIsIsolated(test *testing.T) {
	database := reviewDatabase(test)
	putLegacy(test, database, "weekly_review.review.2026-W40", json.RawMessage(`{"id":"2026-W41","state":"ready"}`))
	client := startWeekly(test, database)
	client.send(test, "GET", collection, "", "answer", 503)
	client.send(test, "POST", collection, "", "full", 503)
	if _, err := client.host.CapabilityExtensions(test.Context()); err != nil {
		test.Fatalf("unrelated manager reads blocked: %v", err)
	}
}

func TestWeeklySettingCardLanguages(test *testing.T) {
	client := startWeekly(test, reviewDatabase(test))
	proposal, err := client.PrepareSetting(test.Context(), json.RawMessage(`{"enabled":true,"weekday":1,"time":"09:30","sources":{"todos":true,"assistant":false,"conversations":false,"agents":true,"chats":false,"knowledge":false}}`))
	if err != nil {
		test.Fatal(err)
	}
	const english = "Weekly review: off, Friday 17:00, sources todos+assistant+conversations+agents+chats+knowledge, meeting ring → on, Monday 09:30, sources todos+agents, meeting ring"
	const chinese = "每周回顾：已关闭，周五 17:00，来源 待办+助手+对话+Agent+聊天+知识库，会议 打电话 → 已开启，周一 09:30，来源 待办+Agent，会议 打电话"
	if proposal.CardText(i18n.En) != english || proposal.CardText(i18n.ZhHans) != chinese {
		test.Errorf("unexpected cards: %s / %s", proposal.CardText(i18n.En), proposal.CardText(i18n.ZhHans))
	}
	if japanese := proposal.CardText(i18n.Ja); japanese == english || japanese == chinese || japanese == "" {
		test.Errorf("missing Japanese card: %s", japanese)
	}
}

func TestWeeklyCompatSetting(test *testing.T) {
	database := reviewDatabase(test)
	client := startWeekly(test, database)
	ctx := test.Context()
	defaults, err := client.Setting(ctx)
	if err != nil || defaults.Time != "17:00" || defaults.Weekday != 5 || defaults.Call != "ring" {
		test.Fatalf("defaults: %+v %v", defaults, err)
	}
	cards := 0
	change := func(raw string, allow bool, concurrent func()) error {
		proposal, err := client.PrepareSetting(ctx, json.RawMessage(raw))
		if err != nil {
			return err
		}
		cards++
		if !strings.Contains(proposal.CardText(i18n.En), "14:30") {
			test.Fatalf("bad card: %s", proposal.CardText(i18n.En))
		}
		if concurrent != nil {
			concurrent()
		}
		if !allow {
			return nil
		}
		_, err = proposal.Apply(ctx)
		return err
	}
	if err := change(`{}`, true, nil); err == nil || cards != 0 {
		test.Fatal("invalid proposal reached approval")
	}
	if err := change(custom, false, nil); err != nil {
		test.Fatal(err)
	}
	if got, err := client.Setting(ctx); err != nil || got != defaults {
		test.Fatalf("denied: %+v %v", got, err)
	}
	if err := change(custom, true, nil); err != nil {
		test.Fatal(err)
	}
	if got, err := client.Setting(ctx); err != nil || got.Time != "14:30" || got.Call != "notify" {
		test.Fatalf("approved: %+v %v", got, err)
	}
	if err := change(`null`, true, func() {
		client.send(test, "PUT", weeklySettingsPath, strings.Replace(custom, "14:30", "15:30", 1), "full", 200)
		client.send(test, "PUT", weeklySettingsPath, custom, "full", 200)
	}); !errors.Is(err, approval.ErrStale) {
		test.Fatalf("accepted stale revision: %v", err)
	}
	if err := change(`null`, true, nil); err != nil {
		test.Fatal(err)
	}
	if got, err := client.Setting(ctx); err != nil || got != defaults || cards != 4 {
		test.Fatalf("reset: %+v %v cards=%d", got, err, cards)
	}
	var legacy struct {
		Review json.RawMessage `json:"weekly_review"`
	}
	if _, err := database.Setting(ctx, "assistant", &legacy); err != nil || legacy.Review != nil {
		test.Fatalf("settings dual-written to legacy store: %v", err)
	}
}
