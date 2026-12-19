package kbcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// fakeDial is a nodeclient.Dialer that records the request and returns a canned answer line.
type fakeDial struct {
	mu   sync.Mutex
	reqs []nodeclient.Request
	line []byte
	err  error
	fn   func(ctx context.Context, req any) ([]byte, error)
}

func (d *fakeDial) dial(ctx context.Context, req any) ([]byte, error) {
	if d.fn != nil {
		return d.fn(ctx, req)
	}
	r := req.(nodeclient.Request)
	d.mu.Lock()
	d.reqs = append(d.reqs, r)
	d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	return d.line, nil
}

func (d *fakeDial) requests() []nodeclient.Request {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]nodeclient.Request(nil), d.reqs...)
}

func replyLine(t *testing.T, rep kbPutDocReply) []byte {
	t.Helper()
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func resultLine(t *testing.T, res kbwire.DocWriteResult) []byte {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return replyLine(t, kbPutDocReply{OK: true, Result: raw})
}

func runCLI(t *testing.T, d *fakeDial, stdin io.Reader, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	r := runner{dial: d.dial, readFile: os.ReadFile}
	code := r.run(context.Background(), args, stdin, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestKBCLIHelpAndDispatch(t *testing.T) {
	d := &fakeDial{}
	if code, out, errOut := runCLI(t, d, nil, "-h"); code != exitOK || !strings.Contains(out, kbUsage) || errOut != "" {
		t.Fatalf("kb -h: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, d, nil, "put-doc", "-h"); code != exitOK ||
		!strings.Contains(out, "--body-file") || !strings.Contains(out, "Exit codes") || errOut != "" {
		t.Fatalf("kb put-doc -h: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, _ := runCLI(t, d, nil); code != exitUsage {
		t.Fatalf("kb with no args: code=%d want 2", code)
	}
	if code, _, errOut := runCLI(t, d, nil, "bogus"); code != exitUsage || !strings.Contains(errOut, `unknown subcommand "bogus"`) {
		t.Fatalf("kb bogus: code=%d err=%q", code, errOut)
	}
	if code, _, errOut := runCLI(t, d, nil, "--nope"); code != exitUsage || !strings.Contains(errOut, "unknown option") {
		t.Fatalf("kb --nope: code=%d err=%q", code, errOut)
	}
	if len(d.requests()) != 0 {
		t.Fatalf("help/dispatch mistakes must not dial the node: %+v", d.requests())
	}
}

func TestKBCLIValidation(t *testing.T) {
	longTitle := strings.Repeat("t", kbwire.DocWriteMaxTitleRunes+1)
	longBody := strings.Repeat("b", kbwire.DocWriteMaxBodyBytes+1)
	tooManyTags := strings.Repeat("tag,", kbwire.DocWriteMaxTags+1)
	cases := []struct {
		name string
		args []string
	}{
		{"no flags", []string{"put-doc"}},
		{"missing title", []string{"put-doc", "--id", "doc-1", "--body", "body"}},
		{"missing body", []string{"put-doc", "--id", "doc-1", "--title", "T"}},
		{"empty id", []string{"put-doc", "--id", "", "--title", "T", "--body", "B"}},
		{"traversal id", []string{"put-doc", "--id", "../escape", "--title", "T", "--body", "B"}},
		{"double dot id", []string{"put-doc", "--id", "a..b", "--title", "T", "--body", "B"}},
		{"separator edge id", []string{"put-doc", "--id", "-bad", "--title", "T", "--body", "B"}},
		{"title too long", []string{"put-doc", "--id", "doc-1", "--title", longTitle, "--body", "B"}},
		{"body too large", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", longBody}},
		{"bad category", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "B", "--category", "bad cat"}},
		{"too many tags", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "B", "--tags", tooManyTags}},
		{"bad at", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "B", "--at", "2026/11/30"}},
		{"negative revision", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "B", "--expected-revision", "-1"}},
		{"body and body-file", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "x", "--body-file", "/tmp/whatever"}},
		{"unknown flag", []string{"put-doc", "--id", "doc-1", "--title", "T", "--body", "B", "--bogus"}},
		{"positional args", []string{"put-doc", "extra"}},
		{"bad input json", []string{"put-doc", "--input-json", "/nonexistent/kb-input.json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDial{}
			code, _, errOut := runCLI(t, d, strings.NewReader(""), tc.args...)
			if code != exitUsage {
				t.Fatalf("code=%d want %d; stderr=%s", code, exitUsage, errOut)
			}
			if len(d.requests()) != 0 {
				t.Fatalf("validation failure must not dial: %+v", d.requests())
			}
		})
	}
}

func TestKBCLIBodyFileAndStdin(t *testing.T) {
	dir := t.TempDir()
	bodyPath := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(bodyPath, []byte("# Synthetic monthly summary\n\nAggregated figures only."), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &fakeDial{line: resultLine(t, kbwire.DocWriteResult{ID: "finance-monthly-2026-11", Revision: 1, Created: true})}
	code, out, errOut := runCLI(t, d, nil, "put-doc",
		"--id", "finance-monthly-2026-11", "--title", "Finance Monthly 2026-11",
		"--body-file", bodyPath, "--category", "finance", "--json")
	if code != exitOK {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	reqs := d.requests()
	if len(reqs) != 1 || reqs[0].Kind != nodeclient.KBPutDocKind {
		t.Fatalf("requests=%+v", reqs)
	}
	var w kbwire.DocWrite
	if err := json.Unmarshal(reqs[0].Input, &w); err != nil {
		t.Fatal(err)
	}
	if w.Body != "# Synthetic monthly summary\n\nAggregated figures only." || w.Category != "finance" {
		t.Fatalf("payload = %+v", w)
	}

	// --body-file - reads the body from stdin.
	d2 := &fakeDial{line: resultLine(t, kbwire.DocWriteResult{ID: "health-weekly-w49", Revision: 1, Created: true})}
	code, _, errOut = runCLI(t, d2, strings.NewReader("synthetic health summary body"), "put-doc",
		"--id", "health-weekly-w49", "--title", "Health Weekly W49", "--body-file", "-", "--category", "health")
	if code != exitOK {
		t.Fatalf("stdin body: code=%d err=%q", code, errOut)
	}
	var w2 kbwire.DocWrite
	if err := json.Unmarshal(d2.requests()[0].Input, &w2); err != nil {
		t.Fatal(err)
	}
	if w2.Body != "synthetic health summary body" || w2.Category != "health" {
		t.Fatalf("stdin payload = %+v", w2)
	}
}

func TestKBCLISuccessOutputsAndPayload(t *testing.T) {
	d := &fakeDial{line: resultLine(t, kbwire.DocWriteResult{
		ID: "finance-collection-status", Revision: 1, Created: true, Sensitive: true, Category: "finance",
	})}
	code, out, errOut := runCLI(t, d, nil, "put-doc",
		"--id", "finance-collection-status", "--title", "Collection Status",
		"--body", "status body", "--category", "Finance", // uppercase is normalized to the canonical slug
		"--tags", "finance,bills", "--tags", "auto-sync",
		"--projects", "bills", "--sensitive=false",
		"--at", "2026-12-05T12:34:42Z", "--json")
	if code != exitOK || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var res kbwire.DocWriteResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil || !res.Created || !res.Sensitive {
		t.Fatalf("json output = %q err=%v", out, err)
	}
	var w kbwire.DocWrite
	if err := json.Unmarshal(d.requests()[0].Input, &w); err != nil {
		t.Fatal(err)
	}
	if w.Category != "finance" {
		t.Errorf("category not normalized: %q", w.Category)
	}
	if got := strings.Join(w.Tags, ","); got != "finance,bills,auto-sync" {
		t.Errorf("tags = %v", w.Tags)
	}
	if len(w.Projects) != 1 || w.Projects[0] != "bills" {
		t.Errorf("projects = %v", w.Projects)
	}
	if w.Sensitive {
		t.Errorf("--sensitive=false must override; the manager forces sensitivity from the category")
	}
	if w.At.IsZero() || w.At.Format(time.RFC3339) != "2026-12-05T12:34:42Z" {
		t.Errorf("at = %v", w.At)
	}

	// Human output for created / unchanged / updated states.
	for _, tc := range []struct {
		res  kbwire.DocWriteResult
		want string
	}{
		{kbwire.DocWriteResult{ID: "d1", Revision: 1, Created: true}, "(created)"},
		{kbwire.DocWriteResult{ID: "d1", Revision: 1, Unchanged: true}, "(unchanged)"},
		{kbwire.DocWriteResult{ID: "d1", Revision: 2}, "(updated)"},
	} {
		hd := &fakeDial{line: resultLine(t, tc.res)}
		code, out, errOut := runCLI(t, hd, nil, "put-doc", "--id", "d1", "--title", "T", "--body", "B")
		if code != exitOK || !strings.Contains(out, tc.want) || errOut != "" {
			t.Fatalf("human %+v: code=%d out=%q err=%q", tc.res, code, out, errOut)
		}
	}
}

func TestKBCLIInputJSONAndOverride(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "doc.json")
	payload := `{
		"id": "finance-monthly-2026-10",
		"title": "Old Title",
		"summary": "from feed",
		"body": "feed body",
		"category": "finance",
		"tags": ["finance"],
		"projects": ["bills"],
		"at": "2026-10-31T23:59:59Z"
	}`
	if err := os.WriteFile(in, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &fakeDial{line: resultLine(t, kbwire.DocWriteResult{ID: "finance-monthly-2026-10", Revision: 1, Created: true})}
	code, _, errOut := runCLI(t, d, nil, "put-doc", "--input-json", in, "--title", "New Title")
	if code != exitOK {
		t.Fatalf("input-json: code=%d err=%q", code, errOut)
	}
	var w kbwire.DocWrite
	if err := json.Unmarshal(d.requests()[0].Input, &w); err != nil {
		t.Fatal(err)
	}
	if w.Title != "New Title" || w.Body != "feed body" || w.Category != "finance" || len(w.Projects) != 1 {
		t.Fatalf("merge payload = %+v", w)
	}

	// --input-json - reads the structured feed from stdin.
	d2 := &fakeDial{line: resultLine(t, kbwire.DocWriteResult{ID: "health-w49", Revision: 1, Created: true})}
	code, _, errOut = runCLI(t, d2, strings.NewReader(`{"id":"health-w49","title":"H","body":"hb","category":"health"}`),
		"put-doc", "--input-json", "-")
	if code != exitOK {
		t.Fatalf("input-json stdin: code=%d err=%q", code, errOut)
	}
	var w2 kbwire.DocWrite
	_ = json.Unmarshal(d2.requests()[0].Input, &w2)
	if w2.ID != "health-w49" || w2.Category != "health" {
		t.Fatalf("stdin feed payload = %+v", w2)
	}

	// Strict decoding rejects unknown fields in the feed.
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"id":"x","title":"T","body":"B","mystery":1}`), 0o600)
	d3 := &fakeDial{}
	if code, _, _ := runCLI(t, d3, nil, "put-doc", "--input-json", bad); code != exitUsage {
		t.Fatalf("unknown feed field: code=%d want 2", code)
	}
}

func TestKBCLIErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		dial     *fakeDial
		args     []string
		stdin    io.Reader
		wantCode int
		wantErr  string
		jsonErr  bool
	}{
		{
			name:     "no node socket",
			dial:     &fakeDial{err: nodeclient.ErrNoNode},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUnavailable, wantErr: "node",
		},
		{
			name:     "transport failure",
			dial:     &fakeDial{err: errors.New("dial unix /tmp/node.sock: connect: connection refused")},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUnavailable, wantErr: "local Persona node",
		},
		{
			name: "cross writer denied",
			dial: &fakeDial{line: replyLine(t, kbPutDocReply{
				OK: false, Code: assistantwire.CodeKBNotWriter, Error: kbwire.ErrNotDocWriter.Error()})},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitFailed, wantErr: "not the caller's own",
		},
		{
			name: "server invalid params maps to usage",
			dial: &fakeDial{line: replyLine(t, kbPutDocReply{
				OK: false, Code: bus.CodeInvalidParams, Error: "kb.cli_put_doc: invalid document"})},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUsage, wantErr: "invalid document",
		},
		{
			name: "kb read only is unavailable",
			dial: &fakeDial{line: replyLine(t, kbPutDocReply{
				OK: false, Code: assistantwire.CodeKBReadOnly, Error: "knowledge base is read-only"})},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUnavailable, wantErr: "read-only",
		},
		{
			name:     "legacy unknown kind",
			dial:     &fakeDial{line: []byte(`{"error":"unknown kind"}` + "\n")},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUnavailable, wantErr: "unknown kind",
		},
		{
			name:     "garbage answer",
			dial:     &fakeDial{line: []byte("not json\n")},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"},
			wantCode: exitUnavailable, wantErr: "bad answer",
		},
		{
			name: "json error line",
			dial: &fakeDial{line: replyLine(t, kbPutDocReply{
				OK: false, Code: assistantwire.CodeKBConflict, Error: "document revision conflict"})},
			args:     []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B", "--json"},
			wantCode: exitFailed, wantErr: `"code":"conflict"`, jsonErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, tc.dial, tc.stdin, tc.args...)
			if code != tc.wantCode {
				t.Fatalf("code=%d want %d; stdout=%q stderr=%q", code, tc.wantCode, out, errOut)
			}
			if !strings.Contains(errOut, tc.wantErr) {
				t.Fatalf("stderr %q does not contain %q", errOut, tc.wantErr)
			}
			if tc.jsonErr && !strings.Contains(errOut, `"ok":false`) {
				t.Fatalf("json error expected in stderr: %q", errOut)
			}
		})
	}
}

func TestKBCLIInterrupted(t *testing.T) {
	d := &fakeDial{fn: func(ctx context.Context, _ any) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	r := runner{dial: d.dial, readFile: os.ReadFile}
	code := r.run(ctx, []string{"put-doc", "--id", "d1", "--title", "T", "--body", "B"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitInterrupted {
		t.Fatalf("code=%d want %d stderr=%q", code, exitInterrupted, stderr.String())
	}
}
