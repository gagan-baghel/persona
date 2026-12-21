package onboarding

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const testOwnerHeader = "X-Test-Onboarding-Owner"

func testMux(service *Service) *http.ServeMux {
	mux := http.NewServeMux()
	Routes(func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, handler) }, service,
		func(r *http.Request) (assistantwire.OnboardingOwnerID, bool) {
			owner := assistantwire.OnboardingOwnerID(r.Header.Get(testOwnerHeader))
			return owner, owner != ""
		})
	return mux
}

func callRoute(t *testing.T, mux http.Handler, method, path string, body any,
	owner assistantwire.OnboardingOwnerID) assistantwire.OnboardingReply {
	t.Helper()
	var encoded bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&encoded).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &encoded)
	req.Header.Set(testOwnerHeader, string(owner))
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("%s %s status = %d, body = %s", method, path, res.Code, res.Body.String())
	}
	if got := res.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var reply assistantwire.OnboardingReply
	if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode typed reply: %v; body = %s", err, res.Body.String())
	}
	return reply
}

func TestRoutesUseAuthenticatedOwnerAndTypedBodies(t *testing.T) {
	store := newMemoryStore(true)
	mux := testMux(newFixtureService(store))
	owner := assistantwire.OnboardingOwnerID("owner-a")

	// owner_id in the body is not a contract field and can never override the authenticated request identity.
	start := callRoute(t, mux, http.MethodPost, assistantwire.RouteAssistantOnboardingStart, struct {
		DeviceID  string `json:"device_id"`
		ReceiptID string `json:"receipt_id"`
		OwnerID   string `json:"owner_id"`
	}{DeviceID: "device-phone", ReceiptID: "receipt-start", OwnerID: "owner-b"}, owner)
	if start.State.OwnerID != owner || start.State.NextStepID != assistantwire.OnboardingStepComputer {
		t.Fatalf("Start used the wrong owner: %+v", start.State)
	}
	completed := callRoute(t, mux, http.MethodPost, assistantwire.RouteAssistantOnboardingComplete,
		assistantwire.OnboardingStepRequest{
			DeviceID: "device-phone", ReceiptID: "receipt-computer", StepID: assistantwire.OnboardingStepComputer,
		}, owner)
	if completed.State.NextStepID != assistantwire.OnboardingStepClaude || completed.Receipt == nil {
		t.Fatalf("Complete reply = %+v", completed)
	}
	resumed := callRoute(t, mux, http.MethodGet, assistantwire.RouteAssistantOnboarding, nil, owner)
	if resumed.State.OwnerID != owner || resumed.State.NextStepID != assistantwire.OnboardingStepClaude || resumed.Receipt != nil {
		t.Fatalf("Resume reply = %+v", resumed)
	}
	other := callRoute(t, mux, http.MethodGet, assistantwire.RouteAssistantOnboarding, nil, "owner-b")
	if other.State.Status != assistantwire.OnboardingNotStarted || other.State.OwnerID != "owner-b" {
		t.Fatalf("another owner saw progress: %+v", other.State)
	}
}

func TestRoutesRejectAnswerOnlyAndInvalidRequestsWithoutWrites(t *testing.T) {
	store := newMemoryStore(true)
	mux := testMux(newFixtureService(store))

	req := httptest.NewRequest(http.MethodPost, assistantwire.RouteAssistantOnboardingStart,
		bytes.NewBufferString(`{"device_id":"device-phone","receipt_id":"receipt-start"}`))
	req.Header.Set(testOwnerHeader, "owner-a")
	req.Header.Set(assistantwire.RoleHeader, "answer_only")
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("answer-only status = %d, want 403", res.Code)
	}

	req = httptest.NewRequest(http.MethodPost, assistantwire.RouteAssistantOnboardingStart,
		bytes.NewBufferString(`{"device_id":`))
	req.Header.Set(testOwnerHeader, "owner-a")
	res = httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON status = %d, want 400", res.Code)
	}
	if got := store.writeCount(); got != 0 {
		t.Fatalf("rejected routes wrote %d states", got)
	}
}
