package nodeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

func checkLarkCLIFailure(t *testing.T, ctx context.Context, args []string, wantCode int, wantStderr string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunLarkCLI(ctx, args, nil, &stdout, &stderr)
	if code != wantCode || stdout.Len() != 0 || stderr.String() != wantStderr {
		t.Errorf("got exit %d, stdout %q, stderr %q\nwant exit %d, empty stdout, stderr %q", code, stdout.String(), stderr.String(), wantCode, wantStderr)
	}
}

func TestLarkCLIRequiresArgumentSeparator(t *testing.T) {
	checkLarkCLIFailure(t, context.Background(), []string{"docs", "list"}, 2, "lark-cli: Expected -- before arguments.\n")
}

func TestLarkCLIInvalidLease(t *testing.T) {
	const wantStderr = "lark-cli: The Persona wrapper needs an active Persona-managed session." +
		" In a standalone script or unmanaged terminal, run the original lark-cli binary directly.\n"
	for _, tc := range []struct{ name, gate string }{
		{name: "malformed URL", gate: "http://127.0.0.1:1234/%zz"},
		{name: "non-loopback", gate: "http://example.test:1234/approval"},
		{name: "wrong scheme", gate: "https://127.0.0.1:1234/approval"},
		{name: "missing port", gate: "http://127.0.0.1/approval"},
		{name: "user info", gate: "http://user@127.0.0.1:1234/approval"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PERSONA_LARK_CLI_GATE", tc.gate)
			checkLarkCLIFailure(t, context.Background(), []string{"--", "docs", "list"}, 1, wantStderr)
		})
	}
}

func TestLarkCLIUnavailableApproval(t *testing.T) {
	const wantStderr = "lark-cli: Could not reach the local Persona node approval service." +
		" Check that personad is running. No command was run.\n"
	approvalServer := httptest.NewServer(http.NotFoundHandler())
	t.Setenv("PERSONA_LARK_CLI_GATE", approvalServer.URL+"/approval")
	approvalServer.Close()

	args := []string{"--", "docs", "list"}
	t.Run("unreachable", func(t *testing.T) {
		checkLarkCLIFailure(t, context.Background(), args, 1, wantStderr)
	})
	t.Run("deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 0)
		defer cancel()
		checkLarkCLIFailure(t, ctx, args, 1, wantStderr)
	})
}

func TestLarkCLIApprovalResponses(t *testing.T) {
	const denied = "lark-cli: Persona did not approve this command."
	const invalid = "lark-cli: The local Persona node returned an invalid approval response." +
		" No command was run. Try again from your Persona session.\n"
	const reason = "The owner declined  this command."
	missingBin := filepath.Join(t.TempDir(), "missing-lark-cli")
	allow := nodeproto.CLIApproval{Allow: true, Bin: missingBin}
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("redirect was followed")
		_ = json.NewEncoder(w).Encode(allow)
	}))
	defer redirectTarget.Close()

	for _, tc := range []struct {
		name       string
		status     int
		approval   nodeproto.CLIApproval
		rawBody    string
		wantStderr string
	}{
		{
			name: "denied with reason", status: http.StatusOK,
			approval:   nodeproto.CLIApproval{Bin: missingBin, Reason: reason},
			wantStderr: denied + " " + reason + "\n",
		},
		{
			name: "denied without reason", status: http.StatusOK,
			approval:   nodeproto.CLIApproval{Bin: missingBin},
			wantStderr: denied + " Check your session and any pending approval in Persona before retrying.\n",
		},
		{name: "non-200", status: http.StatusForbidden, approval: allow, wantStderr: invalid},
		{name: "redirect", status: http.StatusTemporaryRedirect, approval: allow, wantStderr: invalid},
		{
			name: "invalid approval body", status: http.StatusOK,
			rawBody: `{"reason":"Do not print this.","allow":"yes"}`, wantStderr: invalid,
		},
		{
			name: "relative binary", status: http.StatusOK,
			approval: nodeproto.CLIApproval{Allow: true, Bin: "lark-cli"}, wantStderr: invalid,
		},
		{
			name: "approved command could not start", status: http.StatusOK, approval: allow,
			wantStderr: "lark-cli: Could not start the approved command.\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", redirectTarget.URL)
				w.WriteHeader(tc.status)
				if tc.rawBody != "" {
					_, _ = io.WriteString(w, tc.rawBody)
					return
				}
				_ = json.NewEncoder(w).Encode(tc.approval)
			}))
			defer server.Close()
			t.Setenv("PERSONA_LARK_CLI_GATE", server.URL+"/approval")
			checkLarkCLIFailure(t, context.Background(), []string{"--", "docs", "+update"}, 1, tc.wantStderr)
		})
	}
}

func TestLarkCLIApprovedCommand(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"docs", "+update", "--text", "literal $value"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in nodeproto.CLIInvocation
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !slices.Equal(in.Args, args) || in.Cwd != cwd {
			t.Errorf("unexpected approval request %+v, decode error %v", in, err)
		}
		_ = json.NewEncoder(w).Encode(nodeproto.CLIApproval{
			Allow: true, Bin: bin, Prefix: []string{"-test.run=^TestLarkCLIPrintArgs$", "--", "--profile", "work"},
		})
	}))
	defer server.Close()
	t.Setenv("PERSONA_LARK_CLI_GATE", server.URL+"/approval")
	t.Setenv("PERSONA_TEST_LARK_CLI_PROCESS", "1")
	var stdout, stderr bytes.Buffer
	const wantStdout = "[\"--profile\",\"work\",\"docs\",\"+update\",\"--text\",\"literal $value\"]\n"
	code := RunLarkCLI(context.Background(), append([]string{"--"}, args...), nil, &stdout, &stderr)
	if code != 0 || stdout.String() != wantStdout || stderr.Len() != 0 {
		t.Errorf("got exit %d, stdout %q, stderr %q\nwant exit 0, stdout %q, empty stderr", code, stdout.String(), stderr.String(), wantStdout)
	}
}

// TestLarkCLIPrintArgs stands in for the locally installed binary.
func TestLarkCLIPrintArgs(t *testing.T) {
	if os.Getenv("PERSONA_TEST_LARK_CLI_PROCESS") != "1" {
		return
	}
	if os.Getenv("LARKSUITE_CLI_PROFILE") != "work" {
		t.Fatal("profile was not pinned")
	}
	if err := json.NewEncoder(os.Stdout).Encode(flag.Args()); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestRunLarkCLIReadonly(t *testing.T) {
	t.Setenv("PERSONA_LOCALE", "en")
	t.Setenv("LARKSUITE_CLI_PROFILE", "outside")
	t.Setenv("PERSONA_LARK_CLI_GATE", "")
	t.Setenv("PERSONA_HOME", t.TempDir())
	t.Setenv("PERSONA_TEST_LARK_CLI_PROCESS", "1")
	args := []string{"--", "docs", "search", "--query", "literal $value"}
	var out, stderr bytes.Buffer
	run := func() int {
		out.Reset()
		stderr.Reset()
		return RunLarkCLI(t.Context(), args, nil, &out, &stderr)
	}
	if run() != 1 || !strings.Contains(stderr.String(), "personad") {
		t.Fatalf("offline: %s", stderr.String())
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	ln := listenPowerShellHook(t)
	for _, reply := range []nodeproto.CLIApproval{
		{Reason: "Denied by policy.", Bin: bin},
		{Allow: true, Bin: "relative"},
		{Allow: true, Bin: bin, Prefix: []string{"-test.run=^TestLarkCLIPrintArgs$", "--", "--profile", "work"}},
	} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, err := ln.Accept()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			var req Request
			var in nodeproto.CLIInvocation
			if json.NewDecoder(c).Decode(&req) != nil || req.Kind != LarkCLIReadonlyKind || json.Unmarshal(req.Input, &in) != nil || in.Cwd != cwd || !slices.Equal(in.Args, args[1:]) {
				t.Error("unexpected socket request")
			}
			_ = json.NewEncoder(c).Encode(reply)
		}()
		code := run()
		<-done
		if !reply.Allow {
			if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), reply.Reason) || !strings.Contains(stderr.String(), "downloads") {
				t.Fatalf("denied: %d %q %q", code, out.String(), stderr.String())
			}
		} else if reply.Bin != bin {
			if code != 1 || !strings.Contains(stderr.String(), "personad") {
				t.Fatalf("relative executable: %d %q", code, stderr.String())
			}
		} else if code != 0 || out.String() != "[\"--profile\",\"work\",\"docs\",\"search\",\"--query\",\"literal $value\"]\n" {
			t.Fatalf("approved: %d %q %q", code, out.String(), stderr.String())
		}
	}
}

func TestLarkCLIEnvDefaultProfile(t *testing.T) {
	for _, key := range []string{"LARKSUITE_CLI_PROFILE", "LARK_CLI_PROFILE", "LARKSUITE_CLI_CONFIG_DIR", "LARK_CLI_CONFIG", "FEISHU_CLI_PROFILE"} {
		t.Setenv(key, "untrusted-profile")
	}
	for _, entry := range LarkCLIEnv("example", nil) {
		if strings.HasSuffix(entry, "=untrusted-profile") {
			t.Fatal("inherited an account override")
		}
	}
}

func TestLarkCLIReadonlyOldNode(t *testing.T) {
	t.Setenv("PERSONA_LARK_CLI_GATE", "")
	t.Setenv("PERSONA_LOCALE", "")
	t.Setenv("LC_ALL", "ja_JP.UTF-8")
	ln := listenPowerShellHook(t)
	for _, raw := range []string{`{"error":"unknown kind"}`, `{"allow":false,"reason":" "}`, `{"error":"unavailable","allow":true,"bin":"/example"}`} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, err := ln.Accept()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			var req Request
			if json.NewDecoder(c).Decode(&req) != nil || req.Locale != "ja" {
				t.Error("missing terminal locale")
			}
			_, _ = io.WriteString(c, raw+"\n")
		}()
		checkLarkCLIFailure(t, t.Context(), []string{"--", "--help"}, 1, "lark-cli: "+i18n.T(i18n.Ja, "node-larkgate.readonly_offline")+"\n")
		<-done
	}
}

func TestLarkCLIReadonlyCancellation(t *testing.T) {
	t.Setenv("PERSONA_LARK_CLI_GATE", "")
	ln := listenPowerShellHook(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- RunLarkCLI(ctx, []string{"--", "--help"}, nil, io.Discard, io.Discard) }()
	_ = ln.SetDeadline(time.Now().Add(5 * time.Second))
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cancel()
	select {
	case exit := <-done:
		if exit != 1 {
			t.Fatalf("exit %d", exit)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("socket stayed open after cancellation")
	}
}
