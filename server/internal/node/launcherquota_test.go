package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/quota"
)

// TestLauncherQuotaNoGatewayIsUnsupportedMetadata pins the degradation contract: a probe with no gateway env answers
// the empty metadata shape (base_url "", has_key false) with no hard error, for both the metadata probe (req == nil)
// and a quota request — the manager maps the empty base to HTTP 200 {unsupported:true} instead of a 502.
func TestLauncherQuotaNoGatewayIsUnsupportedMetadata(t *testing.T) {
	for _, req := range []*quota.Request{nil, {Method: "GET", URL: "/usage"}} {
		out, err := launcherQuotaAnswer(context.Background(), Probe{Env: map[string]string{}}, req,
			func(context.Context, *http.Client, string, string, quota.Request) (quota.Response, error) {
				t.Fatal("quota.Do must not be called without a gateway")
				return quota.Response{}, nil
			}, nil)
		if err != nil {
			t.Fatalf("req=%v: unexpected error %v", req, err)
		}
		m, ok := out.(map[string]any)
		if !ok {
			t.Fatalf("req=%v: result %T, want map", req, out)
		}
		if m["base_url"] != "" || m["has_key"] != false {
			t.Fatalf("req=%v: unsupported metadata = %#v, want base_url=\"\" has_key=false", req, m)
		}
	}
}

// TestLauncherQuotaMetadataWithGatewayUnchanged keeps the req==nil metadata path exactly as before: the gateway root
// (without a trailing /v1) and whether a key is set.
func TestLauncherQuotaMetadataWithGatewayUnchanged(t *testing.T) {
	p := Probe{Env: map[string]string{
		"ANTHROPIC_BASE_URL":   "https://gw.example.com/v1/",
		"ANTHROPIC_AUTH_TOKEN": "sk-secret",
	}}
	out, err := launcherQuotaAnswer(context.Background(), p, nil,
		func(context.Context, *http.Client, string, string, quota.Request) (quota.Response, error) {
			t.Fatal("quota.Do must not be called for the metadata probe")
			return quota.Response{}, nil
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["base_url"] != "https://gw.example.com" {
		t.Fatalf("base_url = %v, want https://gw.example.com", m["base_url"])
	}
	if m["has_key"] != true {
		t.Fatalf("has_key = %v, want true", m["has_key"])
	}

	// A gateway without any known key still reports has_key false (the plugin decides what to do).
	pNoKey := Probe{Env: map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:8321"}}
	out, err = launcherQuotaAnswer(context.Background(), pNoKey, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m = out.(map[string]any)
	if m["base_url"] != "http://127.0.0.1:8321" || m["has_key"] != false {
		t.Fatalf("no-key metadata = %#v", m)
	}
}

// TestLauncherQuotaRequestSendsToGatewayWithKey verifies the req != nil path still calls quota.Do with the inferred
// base/key and returns its response; the doer is injected so no HTTP is made.
func TestLauncherQuotaRequestSendsToGatewayWithKey(t *testing.T) {
	var gotBase, gotKey string
	var gotReq quota.Request
	called := 0
	do := func(_ context.Context, _ *http.Client, base, key string, req quota.Request) (quota.Response, error) {
		called++
		gotBase, gotKey, gotReq = base, key, req
		return quota.Response{Status: 200, Body: `{"ok":true}`}, nil
	}
	p := Probe{Env: map[string]string{
		"OPENAI_BASE_URL": "https://gw.example.com",
		"OPENAI_API_KEY":  "sk-openai",
	}}
	req := &quota.Request{Method: "GET", URL: "/me"}
	out, err := launcherQuotaAnswer(context.Background(), p, req, do, nil)
	if err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("doer called %d times, want 1", called)
	}
	if gotBase != "https://gw.example.com" || gotKey != "sk-openai" || gotReq.URL != "/me" {
		t.Fatalf("doer args base=%q key=%q req=%+v", gotBase, gotKey, gotReq)
	}
	resp, ok := out.(quota.Response)
	if !ok || resp.Status != 200 || resp.Body != `{"ok":true}` {
		t.Fatalf("result = %#v", out)
	}
}

// TestLauncherQuotaRequestWithoutKeyStillErrors preserves the explicit no-key failure for a known gateway.
func TestLauncherQuotaRequestWithoutKeyStillErrors(t *testing.T) {
	p := Probe{Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com"}}
	_, err := launcherQuotaAnswer(context.Background(), p, &quota.Request{URL: "/me"},
		func(context.Context, *http.Client, string, string, quota.Request) (quota.Response, error) {
			t.Fatal("quota.Do must not be called without a key")
			return quota.Response{}, nil
		}, nil)
	if err == nil || err.Error() != "这个启动器没有 Key" {
		t.Fatalf("err = %v, want the no-key error", err)
	}
}

// TestLauncherQuotaProbeAnswerMapsUnseenWrapper verifies the probe's errProbeUnseen (a wrapper/script the stubs could
// not see into) degrades to the same unsupported metadata, while unrelated probe failures stay hard errors.
func TestLauncherQuotaProbeAnswerMapsUnseenWrapper(t *testing.T) {
	out, err := launcherQuotaProbeAnswer(errProbeUnseen)
	if err != nil {
		t.Fatalf("errProbeUnseen must not propagate: %v", err)
	}
	m, ok := out.(map[string]any)
	if !ok || m["base_url"] != "" || m["has_key"] != false {
		t.Fatalf("unseen probe answer = %#v", out)
	}

	// A wrapped errProbeUnseen (errors.Is through fmt.Errorf %w) is recognized too.
	out, err = launcherQuotaProbeAnswer(fmt.Errorf("probe failed: %w", errProbeUnseen))
	if err != nil || out == nil {
		t.Fatalf("wrapped errProbeUnseen: out=%v err=%v", out, err)
	}

	plain := errors.New("shell exploded")
	if out, err := launcherQuotaProbeAnswer(plain); !errors.Is(err, plain) || out != nil {
		t.Fatalf("unrelated probe error must propagate: out=%v err=%v", out, err)
	}
}

// helperScript writes an executable mock apiKeyHelper (a shell script) and gives its path.
func helperScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the mock helper is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "key-helper.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// A claude launcher whose key comes from its settings' apiKeyHelper (#29714): the quota request runs the helper in the
// launcher's environment and sends what it prints; the metadata says there is a key without running it; a key in the
// environment wins and the helper is not run.
func TestLauncherQuotaKeyFromAPIKeyHelper(t *testing.T) {
	helper := helperScript(t, `printf '%s-key\n' "$MOCK_KEY_PREFIX"`)
	p := Probe{Agent: "claude", keyHelper: helper, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com", "MOCK_KEY_PREFIX": "sk-mock"}}
	var gotKey string
	do := func(_ context.Context, _ *http.Client, _, key string, _ quota.Request) (quota.Response, error) {
		gotKey = key
		return quota.Response{Status: 200, Body: `{}`}, nil
	}
	run := func(ctx context.Context, p Probe) (string, error) { return runKeyHelper(ctx, p, t.TempDir()) }
	if _, err := launcherQuotaAnswer(context.Background(), p, &quota.Request{URL: "/me"}, do, run); err != nil {
		t.Fatal(err)
	}
	if gotKey != "sk-mock-key" {
		t.Fatalf("key sent = %q, want the helper's output in the launcher's environment", gotKey)
	}
	never := func(context.Context, Probe) (string, error) {
		t.Fatal("the helper must not run")
		return "", nil
	}
	out, err := launcherQuotaAnswer(context.Background(), p, nil, nil, never)
	if err != nil || out.(map[string]any)["has_key"] != true {
		t.Fatalf("metadata = %#v, %v; want has_key true without running the helper", out, err)
	}
	p.Env["ANTHROPIC_AUTH_TOKEN"] = "sk-env"
	if _, err := launcherQuotaAnswer(context.Background(), p, &quota.Request{URL: "/me"}, do, never); err != nil || gotKey != "sk-env" {
		t.Fatalf("key sent = %q, %v; want the environment's", gotKey, err)
	}
}

// A helper that fails, prints nothing or more than one line, or takes too long gives no key, and the error says so
// without the command or anything it printed.
func TestLauncherKeyHelperFailuresSayNothingOfTheHelper(t *testing.T) {
	was := launcherKeyHelperTimeout
	launcherKeyHelperTimeout = 300 * time.Millisecond
	t.Cleanup(func() { launcherKeyHelperTimeout = was })
	for name, c := range map[string]struct {
		body string
		want error
	}{
		"exit":    {`echo sk-leaked; echo secret-detail >&2; exit 3`, errLauncherKeyHelper},
		"empty":   {`exit 0`, errLauncherKeyHelper},
		"lines":   {`printf 'sk-a\nsk-b\n'`, errLauncherKeyHelper},
		"timeout": {`sleep 5; echo sk-late`, errLauncherKeyHelperTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			helper := helperScript(t, c.body)
			start := time.Now()
			key, err := runKeyHelper(context.Background(), Probe{keyHelper: helper}, t.TempDir())
			if key != "" || !errors.Is(err, c.want) {
				t.Fatalf("key %q, err %v; want no key and %v", key, err, c.want)
			}
			for _, leak := range []string{"sk-", "secret", helper} {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("error %q gives away %q", err, leak)
				}
			}
			if time.Since(start) > 4*time.Second {
				t.Fatalf("the helper ran %v: its group was not stopped at the timeout", time.Since(start))
			}
		})
	}
	// the quota read fails with that error, and the gateway is not asked
	p := Probe{keyHelper: helperScript(t, `exit 1`), Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com"}}
	_, err := launcherQuotaAnswer(context.Background(), p, &quota.Request{URL: "/me"},
		func(context.Context, *http.Client, string, string, quota.Request) (quota.Response, error) {
			t.Fatal("quota.Do must not be called without a key")
			return quota.Response{}, nil
		},
		func(ctx context.Context, p Probe) (string, error) { return runKeyHelper(ctx, p, t.TempDir()) })
	if !errors.Is(err, errLauncherKeyHelper) {
		t.Fatalf("err = %v, want the helper's failure", err)
	}
}
