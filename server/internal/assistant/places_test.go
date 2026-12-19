package assistant

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/savedplaces"
)

// placeDo sends one request to s's routes, with role as its device's role ("" for full).
func placeDo(s *Service, role, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	s.ServeHTTP(rec, req)
	return rec
}

// listedPlace is a saved place as the routes list it, in the fields the root's tests read.
type listedPlace struct {
	Address      string  `json:"address"`
	Latitude     float64 `json:"latitude"`
	RadiusMeters int     `json:"radius_meters"`
}

func listedPlaces(t *testing.T, s *Service) []listedPlace {
	t.Helper()
	rec := placeDo(s, "", "GET", "/api/v1/assistant/places", "")
	var out struct{ Places []listedPlace }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	return out.Places
}

// The routes' own tests are the component's (savedplaces/places_test.go). These run the tools through the Service's
// dispatch (tools.go) and the routes the Service serves.

func TestPlacesNeedADatabase(t *testing.T) {
	s := newStorelessService(t, newFakeHub())
	if _, err := runTool(s, "c1", "list_places", map[string]any{}); err == nil {
		t.Fatal("list_places without a database says so")
	}
}

// Each use of the saved places takes the Service's one book, so changes made through different uses never overlap.
func TestSavedPlacesTakeTheServicesBook(t *testing.T) {
	s := &Service{}
	if s.savedPlaces().BookForTest() != &s.placeBook {
		t.Fatal("a use of the saved places changes them under a book of its own")
	}
}

func TestPlacesAreLimited(t *testing.T) {
	s := newTestService(t, newFakeHub())
	for i := range savedplaces.MaxPlacesForTest {
		body, _ := json.Marshal(map[string]any{"name": "p" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + string(rune('a'+i/26)), "latitude": 1, "longitude": 1})
		if rec := placeDo(s, "", "POST", "/api/v1/assistant/places", string(body)); rec.Code != 200 {
			t.Fatalf("place %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if _, err := runTool(s, "c1", "save_place", map[string]any{"name": "one more", "latitude": 1, "longitude": 1}); err == nil {
		t.Fatal("save_place past the limit is refused")
	}
}

// The assistant reads the saved places and saves one the user confirmed; saving a name it has changes that place.
func TestPlaceTools(t *testing.T) {
	s := newTestService(t, newFakeHub())
	out, err := runTool(s, "c1", "list_places", map[string]any{})
	if err != nil || !strings.Contains(out, "No saved places") || !strings.Contains(out, "save_place") {
		t.Fatalf("none yet: %q %v", out, err)
	}
	out, err = runTool(s, "c1", "save_place", map[string]any{"name": "公司", "address": "3 Example Road", "latitude": 31.24, "longitude": 121.5})
	if err != nil || !strings.HasPrefix(out, "Saved") || !strings.Contains(out, "radius 150 m") {
		t.Fatalf("save: %q %v", out, err)
	}
	out, err = runTool(s, "c1", "save_place", map[string]any{"name": " 公司 ", "latitude": 31.25, "longitude": 121.51, "radius_meters": 300})
	if err != nil || !strings.HasPrefix(out, "Changed") {
		t.Fatalf("the same name changes it: %q %v", out, err)
	}
	if got := listedPlaces(t, s); len(got) != 1 || got[0].Latitude != 31.25 || got[0].RadiusMeters != 300 || got[0].Address != "" {
		t.Fatalf("one place, as last saved: %+v", got)
	}
	out, err = runTool(s, "c1", "list_places", map[string]any{})
	var listed struct {
		Places []map[string]any `json:"places"`
	}
	if err != nil || json.Unmarshal([]byte(out), &listed) != nil || len(listed.Places) != 1 || listed.Places[0]["name"] != "公司" ||
		listed.Places[0]["latitude"] != 31.25 || listed.Places[0]["radius_meters"] != float64(300) || listed.Places[0]["created_at"] != nil {
		t.Fatalf("listed for the model, without the times: %q %v", out, err)
	}
	if _, err := runTool(s, "c1", "save_place", map[string]any{"name": "家"}); err == nil || !strings.Contains(err.Error(), "latitude") {
		t.Fatalf("no coordinates is refused, in English: %v", err)
	}
}
