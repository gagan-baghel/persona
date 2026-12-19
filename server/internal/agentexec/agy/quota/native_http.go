package quota

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	// NativeService is the ConnectRPC service prefix served by agy's local language server.
	NativeService = "/exa.language_server_pb.LanguageServerService/"
	// ServerTokenEnv is the environment variable agy's language server reads its CSRF token from.
	ServerTokenEnv = "ANTIGRAVITY_SERVER_CSRF_TOKEN"
)

// NewCSRFToken returns a fresh 256-bit hex token for a private `agy acp` child's local language server.
func NewCSRFToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// WithServerTokenEnv returns a copy of env with ANTIGRAVITY_SERVER_CSRF_TOKEN set to token,
// replacing any inherited or empty entry so the spawned `agy acp` process and its caller agree.
func WithServerTokenEnv(env []string, token string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && (k == ServerTokenEnv || (runtime.GOOS == "windows" && strings.EqualFold(k, ServerTokenEnv))) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, ServerTokenEnv+"="+token)
}

// LaunchDirChildPID reads the childPid recorded in dir/.persona-owner, or 0 when absent or invalid.
func LaunchDirChildPID(dir string) int {
	path := filepath.Join(dir, ".persona-owner")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1024 {
		return 0
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var owner struct {
		ChildPID int `json:"childPid"`
	}
	if json.Unmarshal(raw, &owner) != nil || owner.ChildPID <= 0 {
		return 0
	}
	return owner.ChildPID
}

// NativeHTTPClient returns a loopback HTTP client with keep-alives and redirects disabled.
func NativeHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ReadNativeJSON posts a ConnectRPC JSON request to agy's local HTTP language server.
// When csrfToken is non-empty, it is sent in the X-Codeium-Csrf-Token header (required by agy 1.6.0+).
func ReadNativeJSON(ctx context.Context, client *http.Client, port int, csrfToken, method, body string, limit int64) ([]byte, error) {
	url := "http://127.0.0.1:" + strconv.Itoa(port) + NativeService + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	if csrfToken != "" {
		req.Header.Set("X-Codeium-Csrf-Token", csrfToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("Antigravity native request failed")
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > limit {
		return nil, errors.New("Antigravity native response exceeds size limit")
	}
	return payload, nil
}
