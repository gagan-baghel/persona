//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/netshape"
)

func TestSoakCLIHelper(t *testing.T) {
	if os.Getenv("SOAK_TEST_CLI") == "1" {
		os.Args = append([]string{"slowlinksoak"}, flag.Args()...)
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
		os.Exit(runMain())
	}
}

func runCLI(t *testing.T, code int, args ...string) string {
	t.Helper()
	t.Setenv("SOAK_TEST_CLI", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, exe, append([]string{"-test.run=^TestSoakCLIHelper$", "--"}, args...)...)
	out, err := c.CombinedOutput()
	if c.ProcessState == nil || c.ProcessState.ExitCode() != code {
		t.Fatalf("CLI %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestSoakStartupOwnership(t *testing.T) {
	dir := t.TempDir()
	bin := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOAK_TEST_EXE", exe)
	t.Setenv("SOAK_TEST_BIN", bin)
	t.Setenv("SOAK_TEST_WORK", dir)
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(filepath.Join(dir, "report.json"), "previous measurements")
	write(filepath.Join(bin, "initdb"), `#!/bin/sh
echo initdb >> "$SOAK_TEST_WORK/calls"
mkdir "$2" || { echo 'existing cluster' >&2; exit 1; }
`)
	// Retry at the point the first invocation owns an active cluster. Only its own
	// cleanup may stop it. The fake bin directory deliberately has no hub executable.
	write(filepath.Join(bin, "pg_ctl"), `#!/bin/sh
case " $* " in
*" start "*)
  echo start >> "$SOAK_TEST_WORK/calls"
  "$SOAK_TEST_EXE" -test.run='^TestSoakCLIHelper$' -- -pg "$SOAK_TEST_BIN" -bin "$SOAK_TEST_BIN" -work "$SOAK_TEST_WORK" -label retry > "$SOAK_TEST_WORK/retry"
  test "$?" = 1 ;;
*) echo stop >> "$SOAK_TEST_WORK/calls" ;;
esac
`)
	args := []string{"-pg", bin, "-bin", bin, "-work", dir}
	runCLI(t, 1, args...)
	if got := read("calls"); got != "initdb\nstart\ninitdb\nstop\n" {
		t.Fatalf("Postgres ownership: %q", got)
	}
	retry := strings.Split(strings.TrimSpace(read("retry")), "\n")
	last := retry[len(retry)-1]
	if !strings.HasPrefix(last, "RESULT retry: error: initdb:") || !strings.Contains(last, "existing cluster") || read("report.json") != "previous measurements" {
		t.Fatalf("retry lost earlier evidence or its final diagnostic: %q", last)
	}
	// A failed start also leaves cleanup to the cluster's owner.
	write(filepath.Join(bin, "initdb"), "#!/bin/sh\nexit 0\n")
	write(filepath.Join(bin, "pg_ctl"), `#!/bin/sh
echo "$*" >> "$SOAK_TEST_WORK/failed-start"
echo "start refused" >&2
exit 1
`)
	out := runCLI(t, 1, args...)
	if !strings.Contains(out, "pg_ctl start:") || !strings.Contains(out, "start refused") || strings.Contains(read("failed-start"), "stop") {
		t.Fatalf("pg_ctl failure: %s", out)
	}
}

func TestSoakInvalidWorkAndFlags(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	t.Setenv("TMPDIR", missing)
	out := runCLI(t, 1, "-bin", dir, "-pg", dir)
	if !strings.Contains(out, "RESULT run: error:") || !strings.Contains(out, missing) || strings.Contains(out, "starting Postgres") {
		t.Fatalf("temporary directory failure: %s", out)
	}
	for _, args := range [][]string{{"-port-base=-1"}, {"-port-base=65533"}, {"-shots=-1"}, {"-session-mb=-1"}} {
		out := runCLI(t, 2, append([]string{"-bin", dir, "-pg", dir}, args...)...)
		if !strings.HasPrefix(out, "RESULT run: error:") {
			t.Fatalf("invalid %v: %s", args, out)
		}
	}
	help := runCLI(t, 0, "-h")
	for _, description := range []string{"under test", "default: -bin", "initdb, pg_ctl and postgres", "new temporary one", "name of this run", "four free ports", "bytes a second", "round trip", "socket buffers", "mostly screenshots", "screenshots in the transcript", "how long to watch"} {
		if !strings.Contains(help, description) {
			t.Errorf("help missing %q", description)
		}
	}
}

func TestOnlyThroughRequiresReadableObjectAndPreservesUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "link.json")
	const address = "https://proxy.example"
	if err := onlyThrough(path, address); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing config: %v", err)
	}
	for _, malformed := range []string{"", "{", "null", "[]"} {
		if err := os.WriteFile(path, []byte(malformed), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := onlyThrough(path, address); err == nil {
			t.Fatalf("accepted %q", malformed)
		}
	}
	if err := os.WriteFile(path, []byte(`{"future":1e999,"endpoints":[{"url":"https://old.example"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := onlyThrough(path, address); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Future    json.Number
		Endpoints []struct {
			URL, Kind string
			Manual    bool
		}
	}
	if err := json.Unmarshal(b, &cfg); err != nil || cfg.Future != "1e999" || len(cfg.Endpoints) != 1 ||
		cfg.Endpoints[0].URL != address || cfg.Endpoints[0].Kind != "ipv4" || !cfg.Endpoints[0].Manual {
		t.Fatalf("route rewrite: %s, %v", b, err)
	}
}

func TestReportPublication(t *testing.T) {
	o := options{work: t.TempDir(), label: "test"}
	rep := &report{Label: o.label, ReadsOK: 17}
	path := filepath.Join(o.work, "report.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(o.work, "previous")
	if err := os.Link(path, old); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if o.finish(&out, rep, nil) != 0 {
		t.Fatal(out.String())
	}
	prior, err := os.ReadFile(old)
	if err != nil || string(prior) != "old" {
		t.Fatalf("previous report inode overwritten: %q, %v", prior, err)
	}
	o.work = path // forces a persistence error after measurement
	out.Reset()
	if o.finish(&out, rep, nil) != 1 || !strings.Contains(out.String(), `"reads_ok": 17`) || !strings.Contains(out.String(), "\nRESULT test: error:") {
		t.Fatalf("lost report on save failure: %s", &out)
	}
}

func TestSoakHTTPTransferAndMachines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const items = "/api/v1/sessions/" + machine + "/" + session + "/items"
		switch r.URL.Path {
		case "/short" + items, "/exact" + items:
			w.Header().Set("Content-Length", "13")
			io.WriteString(w, `{"items":[]}`)
			if r.URL.Path == "/exact"+items {
				io.WriteString(w, "\n")
			}
		case "/redirect":
			http.Redirect(w, r, "/empty", http.StatusFound)
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/machines":
			io.WriteString(w, `{"revision":3,"Machines":[{"ID":"slowbox","Online":true}]}`)
		case "/bad/api/v1/machines":
			io.WriteString(w, `{"machines":[{"id":"slowbox","online":"yes"}]}`)
		}
	}))
	defer srv.Close()
	api := soakAPI{hub: srv.URL}
	for _, path := range []string{"/redirect", "/empty"} {
		if err := api.get(t.Context(), path, time.Second, nil); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	var rep report
	short := soakAPI{hub: srv.URL + "/short"}
	short.readItems(t.Context(), &rep)
	if rep.ReadsOK != 0 || rep.ReadsFailed != 1 {
		t.Fatalf("short transfer: %d OK and %d failed", rep.ReadsOK, rep.ReadsFailed)
	}
	exact := soakAPI{hub: srv.URL + "/exact"}
	exact.readItems(t.Context(), &rep)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	api.readItems(cancelled, &rep)
	if rep.ReadsFailed != 1 || rep.ReadsOK != 1 {
		t.Fatalf("transfers: %d OK and %d failed", rep.ReadsOK, rep.ReadsFailed)
	}
	if reason := api.online(t.Context()); reason != "" {
		t.Fatal(reason)
	}
	api.hub += "/bad"
	if reason := api.online(t.Context()); !strings.HasPrefix(reason, "machines:") {
		t.Fatalf("ill-typed machine: %q", reason)
	}
}

type transcriptWriter func([]byte) (int, error)

func (w transcriptWriter) Write(b []byte) (int, error) { return w(b) }

func TestTranscriptReturnsFirstWriteError(t *testing.T) {
	for _, first := range []error{io.ErrClosedPipe, nil} {
		calls := 0
		w := transcriptWriter(func(p []byte) (int, error) {
			calls++
			if calls == 1 {
				return len(p) - 1, first
			}
			return len(p), nil
		})
		want := first
		if want == nil {
			want = io.ErrShortWrite
		}
		if err := writeTranscript(w, 1, 4, []string{"user", "assistant"}); err != want || calls != 1 {
			t.Fatalf("writes = %d, error = %v, want first error %v", calls, err, want)
		}
	}
	if err := writeTranscript(io.Discard, 0, math.MaxInt, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSoakWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		err := waitFor(t.Context(), time.Minute, time.Second, "ready", func() bool { calls++; return calls == 2 })
		if err != nil || calls != 2 || time.Since(start) != time.Second {
			t.Fatalf("probe: calls %d, elapsed %s, err %v", calls, time.Since(start), err)
		}
		start = time.Now()
		if err := pause(t.Context(), 3*time.Second); err != nil || time.Since(start) != 3*time.Second {
			t.Fatalf("settle delay: %s, %v", time.Since(start), err)
		}
	})
}

func TestProxyDrainsOrCancelsBothDirections(t *testing.T) {
	for _, finish := range []string{"stalled after FIN", "cancel while idle"} {
		t.Run(finish, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, near := net.Pipe()
				far, peer := net.Pipe()
				defer client.Close()
				defer peer.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				go func() {
					new(shapedProxy).forward(ctx, near, far, netshape.Config{}, netshape.Config{})
					close(done)
				}()
				start := time.Now()
				if finish == "stalled after FIN" {
					if _, err := client.Write([]byte("queued")); err != nil {
						t.Fatal(err)
					}
					client.Close() // peer never reads the queued bytes
				} else {
					cancel()
				}
				<-done
				if elapsed := time.Since(start); elapsed > time.Second || finish == "cancel while idle" && elapsed != 0 {
					t.Fatalf("pump teardown took %s", elapsed)
				}
			})
		})
	}
}
