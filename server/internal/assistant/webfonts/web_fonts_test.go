package webfonts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

const webFontsPath = "/api/v1/settings/web-fonts"

const roleFull, roleAnswer = "full", "answer"

// webFontsMux binds the routes on st as assistant.New does.
func webFontsMux(st Store) *http.ServeMux {
	mux := http.NewServeMux()
	Routes(func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, handler) }, func() Store { return st })
	return mux
}

func call(s http.Handler, method, path, body, role string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestWebFontSettingsValidationAndDefaults(t *testing.T) {
	s := webFontsMux(&platformtest.MemStore{})
	w := call(s, "GET", webFontsPath, "", roleAnswer)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sans":{"preset":"default"},"mono":{"preset":"default"}`) {
		t.Fatalf("defaults: %d %s", w.Code, w.Body)
	}
	w = call(s, "PUT", webFontsPath, `{"sans":{"preset":"inter"}}`, roleAnswer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("answer access changed fonts: %d %s", w.Code, w.Body)
	}
	for _, body := range []string{
		`{}`, `{"sans":null}`, `{"sans":{"preset":"inter"},"mono":{"preset":"menlo"}}`,
		`{"sans":{"preset":"__proto__"}}`, `{"mono":{"preset":"menlo","family":"Courier"}}`,
		`{"sans":{"preset":"custom","family":"I; color:red"}}`, `{"mono":{"preset":"custom","family":"\u0000"}}`,
		`{"sans":{"preset":"custom","family":"` + strings.Repeat("A", 101) + `"}}`,
	} {
		if w := call(s, "PUT", webFontsPath, body, roleFull); w.Code != http.StatusBadRequest {
			t.Fatalf("accepted %s: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestWebFontSettingsPersistAcrossManagers(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	database, err := db.Open(context.Background(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	a := webFontsMux(database)
	b := webFontsMux(database)
	for _, body := range []string{`{"sans":{"preset":"custom","family":"  A \"B\"  "}}`, `{"mono":{"preset":"jetbrains"}}`} {
		if w := call(a, "PUT", webFontsPath, body, roleFull); w.Code != http.StatusOK {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	w := call(b, "GET", webFontsPath, "", roleFull)
	want := webFonts{Sans: webFontChoice{Preset: "custom", Family: `A "B"`}, Mono: webFontChoice{Preset: "jetbrains"}}
	var got webFonts
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got != want {
		t.Fatalf("second service: %d %+v (%v), want %+v", w.Code, got, err, want)
	}
	w = call(b, "PUT", webFontsPath, `{"sans":{"preset":"default"}}`, roleFull)
	want.Sans = webFontChoice{Preset: "default"}
	got = webFonts{}
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got != want {
		t.Fatalf("reset one choice: %d %+v (%v), want %+v", w.Code, got, err, want)
	}
}
