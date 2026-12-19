package scriptcli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

func TestQuietSendSuccessAndStdin(t *testing.T) {
	t.Setenv("PERSONA_LANG", "en")
	var gotReq assistantwire.QuietSendRequest
	dialCalls := 0
	r := Runner{
		Dial: func(_ context.Context, rawReq any) ([]byte, error) {
			dialCalls++
			req := rawReq.(nodeclient.Request)
			if req.Kind != assistantwire.MethodConversationQuietSend {
				t.Fatalf("kind = %q", req.Kind)
			}
			if err := json.Unmarshal(req.Input, &gotReq); err != nil {
				t.Fatal(err)
			}
			return []byte(`{"status":"ok","kept":true,"deduplicated":false,"conversation_id":"conv-lead","queued_count":2,"expires_at":"2026-12-11T08:00:00Z"}`), nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := r.QuietSend(context.Background(), []string{
		"conv-lead",
		"--text", "-",
		"--from-title", "Audit session",
		"--from-machine", "box-1",
		"--from-session", "sess-9",
		"--idempotency-key", "audit-01",
	}, strings.NewReader("Line one\nLine two\n"), &stdout, &stderr)
	if code != ExitOK || stderr.Len() != 0 || dialCalls != 1 {
		t.Fatalf("code=%d stderr=%q dialCalls=%d", code, stderr.String(), dialCalls)
	}
	if gotReq.ConversationID != "conv-lead" || gotReq.Text != "Line one\nLine two\n" ||
		gotReq.FromTitle != "Audit session" || gotReq.FromMachineID != "box-1" || gotReq.FromSessionID != "sess-9" ||
		gotReq.IdempotencyKey != "audit-01" {
		t.Fatalf("unexpected request: %+v", gotReq)
	}
	var receipt map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &receipt); err != nil {
		t.Fatalf("stdout not JSON: %q (%v)", stdout.String(), err)
	}
	if receipt["kept"] != true || receipt["conversation_id"] != "conv-lead" || receipt["queued_count"] != float64(2) {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
}

func TestQuietSendUsageErrorsNeverDial(t *testing.T) {
	t.Setenv("PERSONA_LANG", "en")
	dialed := false
	r := Runner{
		Dial: func(context.Context, any) ([]byte, error) {
			dialed = true
			return nil, nil
		},
	}
	cases := []struct {
		name  string
		args  []string
		stdin string
	}{
		{name: "missing conversation id", args: []string{"--text", "hello"}},
		{name: "missing text", args: []string{"conv-1"}},
		{name: "empty stdin", args: []string{"conv-1", "--text", "-"}, stdin: "   \n"},
		{name: "text over 4000 runes", args: []string{"conv-1", "--text", strings.Repeat("a", 4001)}},
		{name: "stdin over 64KiB", args: []string{"conv-1", "--text", "-"}, stdin: strings.Repeat("x", (64<<10)+10)},
		{name: "half session pair machine only", args: []string{"conv-1", "--text", "hi", "--from-machine", "box"}},
		{name: "half session pair session only", args: []string{"conv-1", "--text", "hi", "--from-session", "sess"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := r.QuietSend(context.Background(), tc.args, strings.NewReader(tc.stdin), &stdout, &stderr)
			if code != ExitUsage || stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
		})
	}
	if dialed {
		t.Fatal("usage errors must not dial the node")
	}
}

func TestQuietSendHelpAndExitCodes(t *testing.T) {
	t.Setenv("PERSONA_LANG", "en")
	var stdout, stderr bytes.Buffer
	r := Runner{}
	if code := r.QuietSend(context.Background(), []string{"--help"}, nil, &stdout, &stderr); code != ExitOK || !strings.Contains(stdout.String(), "usage: personad quiet-send") {
		t.Fatalf("help: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	for _, tc := range []struct {
		name     string
		reply    string
		dialErr  error
		wantCode int
	}{
		{name: "invalid", reply: `{"status":"invalid","code":"invalid_params","error":"bad key"}`, wantCode: ExitUsage},
		{name: "failed", reply: `{"status":"failed","code":"side_chat_readonly","error":"readonly"}`, wantCode: ExitDenied},
		{name: "unavailable", reply: `{"status":"unavailable","code":"relay_unavailable","error":"db down"}`, wantCode: ExitUnreachable},
		{name: "no node", dialErr: nodeclient.ErrNoNode, wantCode: ExitUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Runner{Dial: func(context.Context, any) ([]byte, error) {
				if tc.dialErr != nil {
					return nil, tc.dialErr
				}
				return []byte(tc.reply), nil
			}}
			var out, errBuf bytes.Buffer
			code := r.QuietSend(context.Background(), []string{"conv-1", "--text", "note"}, nil, &out, &errBuf)
			if code != tc.wantCode || out.Len() != 0 || errBuf.Len() == 0 {
				t.Fatalf("got code=%d out=%q err=%q, want %d", code, out.String(), errBuf.String(), tc.wantCode)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rCtx := Runner{Dial: func(ctx context.Context, _ any) ([]byte, error) { return nil, ctx.Err() }}
	var out, errBuf bytes.Buffer
	if code := rCtx.QuietSend(ctx, []string{"conv-1", "--text", "note"}, nil, &out, &errBuf); code != ExitInterrupted {
		t.Fatalf("interrupted code = %d, want %d", code, ExitInterrupted)
	}
}
