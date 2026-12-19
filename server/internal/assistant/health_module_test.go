//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/healthtell"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/healthhost"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Health module (internal/modules/health) as the rest of the manager meets it: the core's space guard of its tool,
// the core's fitting of its intake page for older apps (extension.Fit), the push outbox its reminders go through, and
// what is left without it. The module's own tests run on a fake core in its package.

const intakeTestID = "00000000-0000-4000-8000-000000000001"

// archiveTestID fits the archive batch-id pattern ([A-Za-z0-9_-]{1,64}), so getArchiveBatch reaches the store check
// instead of rejecting the query. This store keeps no archive, so the module answers 503 here, never 404.
const archiveTestID = "archive-batch-test"

func intakePageHTTP(s *Service, kind, action string, values map[string]string, state string, version int, role string) *httptest.ResponseRecorder {
	if state == "" {
		state = fmt.Sprintf(`{"kind":%q,"days":7}`, kind)
	}
	body, _ := json.Marshal(wire.UIRequest{Context: &wire.UIContext{Locale: "en", UIVersion: version}, State: state, Action: action, Values: values})
	return intakeHTTP(s, "POST", "/api/v1/assistant/health/intake/ui?space=health", string(body), role)
}

func intakePageResult(t *testing.T, w *httptest.ResponseRecorder) wire.ActionResult {
	t.Helper()
	var res wire.ActionResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.View == nil {
		t.Fatalf("page: %d %s", w.Code, w.Body)
	}
	if err := wire.CheckView(res.View); err != nil {
		t.Fatal(err)
	}
	return res
}

// healthRoutes are the module's routes, each with a request it answers when the module is loaded. The archive
// requests answer 400 or 503 here (no archive store, no batch body): the guard checks presence, not a happy path.
var healthRouteRequests = []struct{ method, path, body string }{
	{"GET", "/api/v1/assistant/health/items", ""},
	{"PUT", "/api/v1/assistant/health/items", `{"items":[],"revision":0}`},
	{"GET", "/api/v1/assistant/health/intake", ""},
	{"POST", "/api/v1/assistant/health/intake", `{"id":"` + intakeTestID + `","kind":"water"}`},
	{"DELETE", "/api/v1/assistant/health/intake/" + intakeTestID, ""},
	{"GET", "/api/v1/assistant/health/intake/changes", ""},
	{"POST", "/api/v1/assistant/health/intake/ui", `{"state":"{\"kind\":\"water\",\"days\":7}"}`},
	{"POST", "/api/v1/assistant/health/intake/import", ""},
	{"POST", "/api/v1/assistant/health/water/reminder", `{"reminder":"r","action":"snooze"}`},
	{"POST", "/api/v1/assistant/health/archive/batches", ""},
	{"GET", "/api/v1/assistant/health/archive/batches/" + archiveTestID, ""},
	{"GET", "/api/v1/assistant/health/archive/changes", ""},
	{"GET", "/api/v1/assistant/health/archive/samples", ""},
	{"GET", "/api/v1/assistant/health/archive/status", ""},
	{"GET", "/api/v1/assistant/health/archive/settings", ""},
	{"PUT", "/api/v1/assistant/health/archive/settings", ""},
}

type healthTellModuleTestStore struct {
	*intakeTestStore
	healthtell.TellStore
}

func TestHealthFollowsItsModule(t *testing.T) {
	for _, off := range []bool{false, true} {
		t.Run(fmt.Sprintf("off=%v", off), func(t *testing.T) {
			absent := off || !healthhost.InBuild(moduleswitch.Set{})
			var modulesOff []string
			if off {
				modulesOff = []string{healthhost.ModuleID}
			}
			f, st := healthHub(), &healthTellModuleTestStore{intakeTestStore: &intakeTestStore{}, TellStore: &healthTellMemStore{}}
			s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), ModulesOff: modulesOff}))
			if !slices.Contains(s.Routes(), "POST /api/v1/assistant/health/tell") {
				t.Fatal("core Tell Health route absent")
			}
			if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/tell", `{"client_id":"module-tell-client","text":"note"}`, "answer"); w.Code != http.StatusAccepted {
				t.Fatalf("Tell Health with module off=%v: %d %s", off, w.Code, w.Body)
			}
			if s.healthOn() == absent {
				t.Fatalf("Health layer loaded = %v with the module off = %v", s.healthOn(), off)
			}
			for _, pattern := range []string{
				"GET /api/v1/assistant",
				"GET /api/v1/assistant/memory",
				"POST /api/v1/assistant/health/tell",
			} {
				if !slices.Contains(s.Routes(), pattern) {
					t.Fatalf("Core Health route %s disappeared with the data module off=%v", pattern, off)
				}
			}
			if w := intakeHTTP(s, "GET", "/api/v1/assistant?space=health", "", "full"); w.Code != http.StatusOK ||
				!strings.Contains(w.Body.String(), `"sleep-000-0000"`) || !strings.Contains(w.Body.String(), `"steps-000-0000"`) {
				t.Fatalf("Core Health conversation list with data module off=%v: %d %s", off, w.Code, w.Body)
			}
			for _, rq := range healthRouteRequests {
				w := intakeHTTP(s, rq.method, rq.path, rq.body, "full")
				listedPattern := strings.ReplaceAll(rq.path, intakeTestID, "{id}")
				listedPattern = strings.ReplaceAll(listedPattern, archiveTestID, "{id}")
				listed := slices.Contains(s.Routes(), rq.method+" "+listedPattern)
				if absent {
					if w.Code != http.StatusNotFound {
						t.Errorf("%s %s = %d %s with the module off, want 404", rq.method, rq.path, w.Code, w.Body)
					}
					if listed {
						t.Errorf("module-owned route %s %s stayed listed with the module off", rq.method, rq.path)
					}
					continue
				}
				if w.Code == http.StatusNotFound {
					t.Errorf("%s %s disappeared to 404 while the module was on: %s", rq.method, rq.path, w.Body)
				}
				if !listed {
					t.Errorf("module-owned route %s %s was not listed while the module was on", rq.method, rq.path)
				}
			}
			for _, name := range healthToolNames {
				listed := slices.ContainsFunc(s.ToolsFor(context.Background(), "server", "sleep-000-0000"), func(t proto.Tool) bool { return t.Name == name })
				if listed == absent {
					t.Errorf("%s listed = %v with the module off = %v", name, listed, off)
				}
			}
			caps := withHealth([]string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityHealthTell, assistantwire.CapabilityHealthIntake, assistantwire.CapabilityHealthItems}, s)
			if !slices.Contains(caps, assistantwire.CapabilityHealthTell) {
				t.Fatal("core Tell Health capability absent")
			}
			if slices.Contains(caps, assistantwire.CapabilityHealthIntake) == absent {
				t.Errorf("hello capabilities %v with the module off = %v", caps, off)
			}
			if slices.Contains(caps, assistantwire.CapabilityHealthItems) == absent {
				t.Errorf("health_items capabilities %v with module off = %v", caps, off)
			}
			if absent {
				if got := s.healthPrompt(context.Background(), "server").Render(); strings.Contains(got, "`health_intake`") {
					t.Error("intake instructions remained without the module")
				}
				if _, err := s.healthTool(context.Background(), healthhost.ToolCall{Name: healthhost.Tool, Args: json.RawMessage(`{"action":"list"}`)}); err == nil {
					t.Error("health_intake ran without the module")
				}
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				s.healthReminders(ctx) // returns at once: no loop without the module
			}
		})
	}
}

// The core keeps the tool to known Health conversations before the module reads any storage.
func TestHealthIntakeToolCallerBoundary(t *testing.T) {
	needsHealthModule(t)
	for _, tc := range []struct {
		machine, session string
		allowed          bool
	}{
		{"server", "main-0000-0000", false},
		{"server", "sleep-000-0000", true},
		{"server", "steps-000-0000", true},
		{"other", "remote-health", true},
		{"other", "health-subdir", true},
		{"server", "unknown", false},
		{"other", "sleep-000-0000", false},
		{"", "sleep-000-0000", false},
		{"server", "", false},
	} {
		t.Run(tc.machine+"/"+tc.session, func(t *testing.T) {
			f := healthHub()
			f.devices = append(f.devices, Device{ID: "other", Kind: "ssh"})
			f.sessions["other"] = []proto.Session{
				{SessionID: "remote-health", Space: SpaceHealth, Cwd: "/home/me/.persona/health", Assistant: true},
				{SessionID: "health-subdir", Cwd: "/home/me/.persona/health/reports", Assistant: true},
				{SessionID: "sleep-000-0000", Cwd: "/home/me/.persona/assistant", Assistant: true},
			}
			st := &intakeTestStore{}
			s := newServiceOn(t, f, st)
			setSettings(t, s, func(v *Settings) { v.MachineID = "server" })
			// A failing store distinguishes the space guard from a later storage error.
			st.FailWrites = !tc.allowed
			out, err := s.runTool(context.Background(), tc.machine, tc.session, "health_intake", json.RawMessage(`{"action":"list"}`))
			if tc.allowed && err != nil {
				t.Fatalf("valid Health caller: %s %v", out, err)
			}
			if !tc.allowed && (err == nil || !strings.Contains(err.Error(), "known Health conversation")) {
				t.Fatalf("caller passed space guard: %s %v", out, err)
			}
		})
	}
}

// Older apps get the intake page fitted by the core (extension.Fit): a gauge as its value and subtitle.
func TestHealthIntakePageCategoryColors(t *testing.T) {
	needsHealthModule(t)
	s := newServiceOn(t, newFakeHub(), &intakeTestStore{})
	for _, tc := range []struct{ kind, color string }{{"water", "blue"}, {"protein", "amber"}} {
		for _, version := range []int{6, 9, 11} {
			for _, days := range []int{7, 30} {
				t.Run(fmt.Sprintf("%s/v%d/%d", tc.kind, version, days), func(t *testing.T) {
					state := fmt.Sprintf(`{"kind":%q,"days":%d}`, tc.kind, days)
					res := intakePageResult(t, intakePageHTTP(s, tc.kind, "", nil, state, version, "full"))
					tile := res.View.Sections[0].Items[0].Tiles[0]
					if tile.Color != tc.color {
						t.Fatalf("%s tile color: %+v", tc.kind, tile)
					}
					if version >= 9 {
						if tile.Gauge == nil || tile.Gauge.Color != tc.color || *tile.Gauge.Ratio != 0 {
							t.Fatalf("%s gauge: %+v", tc.kind, tile.Gauge)
						}
					} else if tile.Gauge != nil || !strings.Contains(tile.Subtitle, "0%") {
						t.Fatalf("legacy gauge did not retain percentage: %+v", tile)
					}
					chart := res.View.Sections[3].Items[1]
					if chart.Kind != "bar" || len(chart.Series) != 1 || chart.Series[0].Color != tc.color || chart.Series[0].Tone != "" {
						t.Fatalf("%s chart color: %+v", tc.kind, chart)
					}
				})
			}
		}
	}
}

func TestHealthIntakePageLegacyProgressTotals(t *testing.T) {
	needsHealthModule(t)
	s := newServiceOn(t, newFakeHub(), &intakeTestStore{})
	for _, kind := range []string{"water", "protein"} {
		for _, version := range []int{1, 4, 5} {
			t.Run(fmt.Sprintf("%s/v%d", kind, version), func(t *testing.T) {
				res := intakePageResult(t, intakePageHTTP(s, kind, "", nil, "", version, "full"))
				row := res.View.Sections[0].Items[0]
				unit := map[string]string{"water": "ml", "protein": "g"}[kind]
				if row.Type != "row" || row.Value != "0 "+unit || !strings.Contains(row.Subtitle, "0%") {
					t.Fatalf("legacy totals lost: %+v", row)
				}
			})
		}
	}
}

// The push outbox keeps a water reminder's Health context while the hub is away.
func TestHealthWaterOutboxPreservesReminderContext(t *testing.T) {
	h := newOutboxHub(t)
	out := &memOutbox{}
	b := startOutboxManager(t, h, out)
	n := Notification{ID: "synthetic-reminder", Kind: assistantwire.NotifyHealthWater, Level: assistantwire.LevelP1,
		Title: "Time for some water", Health: &assistantwire.NotifyHealth{Reminder: "synthetic-reminder"}}
	res, err := b.NotifyRequest(context.Background(), NotifyRequest{Notification: n})
	if err != nil || !res.Queued || res.Devices != nil {
		t.Fatalf("offline: %+v %v", res, err)
	}
	items, err := out.OutboxItems(context.Background(), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("outbox: %v %v", items, err)
	}
	var saved Notification
	if err := json.Unmarshal(items[0].Body, &saved); err != nil || saved.Health == nil || saved.Health.Reminder != n.Health.Reminder || saved.Level != assistantwire.LevelP1 || saved.RelatedKey != "" {
		t.Fatalf("queued context lost: %+v %v", saved, err)
	}
	h.up.Store(true)
	h.waitFor(t, []string{"push synthetic-reminder"})
}
