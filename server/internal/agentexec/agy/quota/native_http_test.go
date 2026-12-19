package quota

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNewCSRFTokenAndWithServerTokenEnv(t *testing.T) {
	tok1, err := NewCSRFToken()
	if err != nil || len(tok1) != 64 {
		t.Fatalf("NewCSRFToken = (%q, %v), want 64-hex token", tok1, err)
	}
	tok2, err := NewCSRFToken()
	if err != nil || len(tok2) != 64 || tok2 == tok1 {
		t.Fatalf("second NewCSRFToken = (%q, %v), want distinct 64-hex token", tok2, err)
	}

	backing := []string{"HOME=/h", ServerTokenEnv + "=", ServerTokenEnv + "=stale", "EXTRA=1"}
	got := WithServerTokenEnv(backing[:3], "fresh-token")
	want := []string{"HOME=/h", ServerTokenEnv + "=fresh-token"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithServerTokenEnv = %v, want %v", got, want)
	}
	if backing[3] != "EXTRA=1" {
		t.Fatalf("caller backing array mutated: backing[3] = %q", backing[3])
	}
}

func TestReadNativeJSONCSRFAndLaunchDirChildPID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Connect-Protocol-Version") != "1" {
			t.Errorf("missing Connect-Protocol-Version header")
		}
		switch r.Header.Get("X-Codeium-Csrf-Token") {
		case "":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"unauthenticated","message":"unauthenticated: missing CSRF token"}`)
		case "valid-csrf":
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"unauthenticated","message":"unauthenticated: invalid CSRF token"}`)
		}
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	client := NativeHTTPClient()

	if _, err := ReadNativeJSON(t.Context(), client, port, "", "GetUserStatus", `{"metadata":{}}`, 64<<10); err == nil {
		t.Fatal("expected missing CSRF token to fail against CSRF-enforcing server")
	}
	if _, err := ReadNativeJSON(t.Context(), client, port, "wrong-csrf", "GetUserStatus", `{"metadata":{}}`, 64<<10); err == nil {
		t.Fatal("expected mismatched CSRF token to fail against CSRF-enforcing server")
	}
	body, err := ReadNativeJSON(t.Context(), client, port, "valid-csrf", "GetUserStatus", `{"metadata":{}}`, 64<<10)
	if err != nil || string(body) != `{"ok":true}` {
		t.Fatalf("ReadNativeJSON(valid-csrf) = (%q, %v), want {\"ok\":true}", body, err)
	}

	dir := t.TempDir()
	if got := LaunchDirChildPID(dir); got != 0 {
		t.Fatalf("missing owner file returned %d, want 0", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".persona-owner"), []byte(`{"pid":1000,"childPid":4242}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LaunchDirChildPID(dir); got != 4242 {
		t.Fatalf("LaunchDirChildPID = %d, want 4242", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".persona-owner"), []byte(`{"pid":1000}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LaunchDirChildPID(dir); got != 0 {
		t.Fatalf("owner file without childPid returned %d, want 0", got)
	}
}
