package settingscli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedWebFontsCLI(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(tokenFile, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	writes := 0
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != fontSettingsPath || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong route or credential")
			w.WriteHeader(403)
			return
		}
		if r.Method == "PUT" {
			var patch map[string]map[string]string
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 || patch["sans"]["preset"] != "jetbrains" {
				t.Error("wrong font patch")
			}
			writes++
			w.Write([]byte(`{"sans":{"preset":"jetbrains"},"mono":{"preset":"menlo"}}`))
			return
		}
		w.Write([]byte(`{"sans":{"preset":"default"},"mono":{"preset":"menlo"}}`))
	}))
	defer h.Close()
	run := func(args ...string) string {
		t.Helper()
		var buf bytes.Buffer
		if err := Settings(t.Context(), append([]string{"fonts", "--hub", h.URL, "--token-file", tokenFile}, args...), &buf); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	if !strings.Contains(run(), "menlo") || !strings.Contains(run("sans", "jetbrains"), `"applied":false`) || writes != 0 {
		t.Fatal("preview should only read")
	}
	if !strings.Contains(run("--apply", "sans", "jetbrains"), `"applied":true`) || writes != 1 {
		t.Fatal("expected a single confirmed write")
	}
}
