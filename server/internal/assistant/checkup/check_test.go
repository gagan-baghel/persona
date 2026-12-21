package checkup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type fixture struct {
	Name             string                           `json:"name"`
	HubStatus        devicewire.DoctorStatus          `json:"hub"`
	Launcher         string                           `json:"launcher"`
	Model            string                           `json:"model"`
	Execution        devicewire.DoctorStatus          `json:"execution"`
	Channel          assistantwire.IntegrationState   `json:"channel"`
	Connector        assistantwire.IntegrationState   `json:"connector"`
	PermissionStatus devicewire.DevicePrefStatus      `json:"permission_status"`
	PermissionValue  devicewire.DevicePrefValue       `json:"permission_value"`
	PushStatus       devicewire.DoctorStatus          `json:"push"`
	ComputerCode     string                           `json:"computer_code"`
	Paired           bool                             `json:"paired"`
	Status           assistantwire.SetupCheckupStatus `json:"status"`
	Codes            []assistantwire.SetupCheckupCode `json:"codes"`
}

type fixtureSource struct {
	fixture
	private string
}

func (s fixtureSource) Hub(context.Context) devicewire.DoctorStatus  { return s.HubStatus }
func (s fixtureSource) Push(context.Context) devicewire.DoctorStatus { return s.PushStatus }
func (s fixtureSource) Readiness(context.Context) readiness.Record {
	r := &readiness.Readiness{Launcher: s.private, Steps: []readiness.ReadinessStep{
		{ID: readiness.StepComputer, Code: s.ComputerCode, Detail: s.private, Machine: s.private},
		{ID: readiness.StepClaude, State: s.Launcher, Detail: s.private},
		{ID: readiness.StepModel, State: s.Model, Title: s.private, Detail: s.private, Launcher: s.private},
	}}
	if s.Paired {
		r.Machine = &readiness.ReadinessMachine{ID: s.private, Name: s.private}
	}
	return readiness.Record{Last: r}
}
func (s fixtureSource) ExecutionDoctor(context.Context) []devicewire.DoctorCheck {
	return []devicewire.DoctorCheck{
		{Name: "unknown-check", Status: devicewire.DoctorStatusFail, Detail: s.private},
		{Name: models.DoctorExecutionChannelsCheck, Status: s.Execution, Detail: s.private, Hint: s.private, Items: []string{s.private}},
	}
}
func (s fixtureSource) Integrations(_ context.Context, kind assistantwire.IntegrationSource) []assistantwire.IntegrationAvailability {
	if kind == assistantwire.IntegrationSourceChannels {
		return []assistantwire.IntegrationAvailability{{State: s.Channel}}
	}
	return []assistantwire.IntegrationAvailability{{State: s.Connector}}
}
func (s fixtureSource) NotificationPermission(context.Context, string) devicewire.DevicePrefResult {
	return devicewire.DevicePrefResult{Status: s.PermissionStatus, Value: s.PermissionValue}
}

func TestFixture(t *testing.T) {
	data, err := os.ReadFile("../../../../spec/fixtures/checkup/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Forbidden []string  `json:"forbidden"`
		Cases     []fixture `json:"cases"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range f.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			source := fixtureSource{tc, strings.Join(f.Forbidden, " ")}
			for _, lang := range []i18n.Lang{"en", "zh-Hans", "ja"} {
				got := Assess(t.Context(), source, "test-device", lang)
				if got.Status != tc.Status {
					t.Errorf("%s status = %s, want %s", lang, got.Status, tc.Status)
				}
				var codes []assistantwire.SetupCheckupCode
				for _, item := range got.Items {
					codes = append(codes, item.Code)
					if item.Title == "" || item.Detail == "" || strings.Contains(item.Title+item.Detail+item.Hint, "setup-checkup.") {
						t.Errorf("%s missing copy: %+v", lang, item)
					}
					if item.Status == assistantwire.SetupCheckupOK && (item.Action != assistantwire.SetupCheckupNoAction || item.Hint != "") ||
						item.Status != assistantwire.SetupCheckupOK && (item.Action == assistantwire.SetupCheckupNoAction || item.Hint == "") {
						t.Errorf("incorrect guidance: %+v", item)
					}
				}
				if !slices.Equal(codes, tc.Codes) {
					t.Errorf("%s codes = %v, want %v", lang, codes, tc.Codes)
				}
				body, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				for _, private := range f.Forbidden {
					if strings.Contains(string(body), private) {
						t.Error("response contains private diagnostic input")
					}
				}
			}
		})
	}
}

type routeSource struct {
	fixtureSource
	permissionDevice string
}

func (s *routeSource) NotificationPermission(_ context.Context, device string) devicewire.DevicePrefResult {
	s.permissionDevice = device
	return devicewire.DevicePrefResult{}
}

func TestRoutes(t *testing.T) {
	mux := http.NewServeMux()
	handle := func(pattern string, fn http.HandlerFunc) { mux.Handle(pattern, fn) }
	source := &routeSource{}
	Routes(handle, source, nil)
	request := func(method, role, device, extension string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, Path+"?probe=1&device=ignored", nil)
		r.Header.Set(assistantwire.RoleHeader, role)
		r.Header.Set(assistantwire.DeviceIDHeader, device)
		r.Header.Set(assistantwire.ExtensionHeader, extension)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if got := request("GET", "full", "test-device", "").Code; got != http.StatusNotFound {
		t.Fatalf("default status = %d", got)
	}
	enabled := false
	Routes(handle, source, func(_ context.Context, key string) bool {
		if key != "assistant.checkup" {
			t.Fatalf("unexpected key %q", key)
		}
		return enabled
	})
	if got := request("GET", "full", "test-device", "").Code; got != http.StatusNotFound {
		t.Fatalf("disabled status = %d", got)
	}
	enabled = true
	for _, tt := range []struct{ role, device, extension string }{
		{"answer", "test-device", ""}, {"", "test-device", ""}, {"full", "", ""}, {"full", "test-device", "extension"},
	} {
		if got := request("GET", tt.role, tt.device, tt.extension).Code; got != http.StatusForbidden {
			t.Errorf("request with %+v got %d", tt, got)
		}
	}
	if got := request("POST", "full", "test-device", "").Code; got != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d", got)
	}
	if source.permissionDevice != "" {
		t.Fatal("disabled or forbidden request read evidence")
	}
	w := request("GET", "full", "test-device", "")
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || source.permissionDevice != "test-device" {
		t.Fatalf("GET status = %d, cache = %q, permission device = %q", w.Code, w.Header().Get("Cache-Control"), source.permissionDevice)
	}
}
