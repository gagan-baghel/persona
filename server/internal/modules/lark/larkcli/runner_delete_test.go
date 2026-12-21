package larkcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidMessageID(t *testing.T) {
	valid := []string{
		"om_dc13264520392913993dd051dba21dcf",
		"om_example_sent",
		"om-123_abc",
		"m1",
		strings.Repeat("a", maxMessageIDLen),
	}
	for _, id := range valid {
		if !ValidMessageID(id) {
			t.Errorf("ValidMessageID(%q) = false, want true", id)
		}
	}

	invalid := []string{
		"",
		"-x",
		"--yes",
		"--message-id=om_1",
		" om_1",
		"om_1 ",
		"om_1 om_2",
		"om_1\tom_2",
		"om_1\nom_2",
		"om_1\rom_2",
		"om_1\x00",
		"om_1\x1f",
		"om_1\x7f",
		"om_1/other",
		"../om_1",
		"om_1..om_2",
		"om_1.json",
		`om_1\other`,
		"om_1?foo=bar",
		"om_1#frag",
		"om_1%2f",
		"om_消息",
		strings.Repeat("a", maxMessageIDLen+1),
	}
	for _, id := range invalid {
		if ValidMessageID(id) {
			t.Errorf("ValidMessageID(%q) = true, want false", id)
		}
	}
}

func TestSentMessageID(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"top level", `{"message_id":"om_top_1"}`, "om_top_1"},
		{"ok data envelope", `{"ok":true,"data":{"message_id":"om_wrapped_1"}}`, "om_wrapped_1"},
		{"code 0 data envelope", `{"code":0,"data":{"message_id":"om_code_1"}}`, "om_code_1"},
		{"nested message object", `{"ok":true,"data":{"message":{"message_id":"om_nested_1"}}}`, "om_nested_1"},
		{"string message field with top-level message_id", `{"message":"success","message_id":"om_str_msg_top"}`, "om_str_msg_top"},
		{"string message field inside data with message_id", `{"ok":true,"data":{"message":"success","message_id":"om_str_msg_data"}}`, "om_str_msg_data"},
		{"ok false rejected", `{"ok":false,"data":{"message_id":"om_bad"}}`, ""},
		{"nonzero code rejected", `{"code":230002,"data":{"message_id":"om_bad"}}`, ""},
		{"injection id rejected", `{"ok":true,"data":{"message_id":"--yes"}}`, ""},
		{"path traversal id rejected", `{"ok":true,"data":{"message_id":"../om_1"}}`, ""},
		{"empty data", `{"ok":true,"data":{}}`, ""},
		{"invalid json", `not-json`, ""},
		{"empty input", ``, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SentMessageID(json.RawMessage(tc.raw)); got != tc.want {
				t.Fatalf("SentMessageID(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func writeFakeDeleteCLI(t *testing.T, body string) (bin, argsLog string) {
	t.Helper()
	dir := t.TempDir()
	argsLog = filepath.Join(dir, "args.log")
	bin = filepath.Join(dir, "lark-cli")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + argsLog + "'\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsLog
}

func TestDeleteMessageAsArgumentsAndIdentities(t *testing.T) {
	for _, tc := range []struct {
		name     string
		identity string
		wantAs   string
	}{
		{"explicit bot", "bot", "bot"},
		{"explicit user", "user", "user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, argsLog := writeFakeDeleteCLI(t, `printf '{"ok":true,"data":{}}\n'`)
			r := New(Config{Bin: bin, Profile: "example", Timeout: 5 * time.Second})
			if err := r.DeleteMessageAs(context.Background(), tc.identity, "om_example_1"); err != nil {
				t.Fatalf("DeleteMessageAs: %v", err)
			}
			raw, err := os.ReadFile(argsLog)
			if err != nil {
				t.Fatal(err)
			}
			want := "--profile example im messages delete --message-id=om_example_1 --yes --as " + tc.wantAs + " --format json"
			if got := strings.TrimSpace(string(raw)); got != want {
				t.Fatalf("argv = %q, want %q", got, want)
			}
		})
	}
}

func TestDeleteMessageAsRejectsInjectionBeforeExec(t *testing.T) {
	bin, argsLog := writeFakeDeleteCLI(t, `printf '{"ok":true,"data":{}}\n'`)
	r := New(Config{Bin: bin, Timeout: 5 * time.Second})
	for _, id := range []string{"", "-x", "--yes", "om_1 om_2", "om_1\n", "../om_1", "om_1/x"} {
		if err := r.DeleteMessageAs(context.Background(), "bot", id); !errors.Is(err, ErrInvalidMessageID) {
			t.Errorf("id=%q: got %v, want ErrInvalidMessageID", id, err)
		}
	}
	for _, identity := range []string{"", "admin", "bot ", " user"} {
		if err := r.DeleteMessageAs(context.Background(), identity, "om_example_1"); !errors.Is(err, ErrInvalidIdentity) {
			t.Errorf("identity=%q: got %v, want ErrInvalidIdentity", identity, err)
		}
	}
	if _, err := os.Stat(argsLog); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CLI was invoked for invalid arguments: err=%v", err)
	}
}

func TestDeleteMessageAsOutcomesAndErrorMapping(t *testing.T) {
	const secret = "SECRET-TOKEN-DO-NOT-LEAK"

	cases := []struct {
		name     string
		body     string
		timeout  time.Duration
		wantNil  bool
		wantErr  error
		wantKind ErrorKind
	}{
		{
			name:    "exit 0 empty json object",
			body:    `printf '{}\n'`,
			wantNil: true,
		},
		{
			name:    "exit 0 code 0",
			body:    `printf '{"code":0,"msg":"success","data":{}}\n'`,
			wantNil: true,
		},
		{
			name:    "already recalled 230011 on stderr",
			body:    `printf '{"error":{"type":"api","code":230011,"message":"The message is recalled; %s"}}\n' '` + secret + `' >&2; exit 1`,
			wantNil: true,
		},
		{
			name:    "already deleted 231003 on stdout",
			body:    `printf '{"code":231003,"msg":"The message is not found, maybe not exist or deleted"}\n'; exit 1`,
			wantNil: true,
		},
		{
			name:    "already recalled inside exit 0 error envelope",
			body:    `printf '{"ok":false,"error":{"code":230011,"message":"The message was withdrawn"}}\n'`,
			wantNil: true,
		},
		{
			name:    "invalid param 230001",
			body:    `printf '{"code":230001,"msg":"invalid message_id %s"}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteNotRecallable,
		},
		{
			name:    "recall window 230014 without english phrase",
			body:    `printf '{"code":230014,"msg":"operation rejected %s"}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteNotRecallable,
		},
		{
			name:    "recall window 230040 without english phrase",
			body:    `printf '{"error":{"type":"api","code":230040,"message":"disallowed %s"}}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteNotRecallable,
		},
		{
			name:    "recall window expired does not classify as token expired",
			body:    `printf '{"error":{"type":"api","code":230040,"message":"message recall time expired %s"}}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteNotRecallable,
		},
		{
			name:    "explicit 230027 with already recalled text does not falsely succeed",
			body:    `printf '{"code":230027,"msg":"denied: message already recalled %s"}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:     "bot not in chat 230002",
			body:     `printf '{"code":230002,"msg":"Bot not in the chat %s"}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindBotNotInChat,
		},
		{
			name:    "bot not sender 230012",
			body:    `printf '{"error":{"type":"api","code":230012,"message":"not sender %s"}}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:    "no permission 230027",
			body:    `printf '{"code":230027,"msg":"lack of permission %s"}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:    "exit 0 ok false refused",
			body:    `printf '{"ok":false,"error":{"code":230027,"message":"no permission %s"}}\n' '` + secret + `'`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:    "exit 0 ok false classifies stderr error",
			body:    `printf '{"ok":false}\n'; printf '{"code":230027,"msg":"no permission %s"}\n' '` + secret + `' >&2`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:    "exit 0 error object without ok or top-level code",
			body:    `printf '{"error":{"code":230027,"message":"no permission %s"}}\n' '` + secret + `'`,
			wantErr: ErrDeleteRefused,
		},
		{
			name:    "exit 0 dry_run true is outcome unknown",
			body:    `printf '{"ok":true,"dry_run":true,"data":{}}\n'`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:    "exit 0 ambiguous json without ok or code 0 is outcome unknown",
			body:    `printf '{"status":"error"}\n'`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:     "missing scope",
			body:     `printf '{"error":{"type":"permission","subtype":"missing_scope","missing_scopes":["im:message:recall"],"message":"%s"}}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindMissingPermission,
		},
		{
			name:     "missing scope code 99991679",
			body:     `printf '{"code":99991679,"msg":"user scope required %s"}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindMissingPermission,
		},
		{
			name:     "missing scope code 99991676",
			body:     `printf '{"code":99991676,"msg":"scope required %s"}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindMissingPermission,
		},
		{
			name:     "rate limited",
			body:     `printf '{"error":{"type":"rate_limit","subtype":"rate_limited","message":"%s"}}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindRateLimited,
		},
		{
			name:     "token expired",
			body:     `printf '{"error":{"type":"authentication","subtype":"token_expired","message":"%s"}}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindExpired,
		},
		{
			name:     "not logged in",
			body:     `printf '{"error":{"type":"authentication","subtype":"not_logged_in","message":"%s"}}\n' '` + secret + `' >&2; exit 1`,
			wantKind: KindNotLoggedIn,
		},
		{
			name:    "certificate expired is outcome unknown not token expired",
			body:    `printf 'x509: certificate has expired %s\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:    "plain text not found is outcome unknown not missing permission",
			body:    `printf 'profile not found %s\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:    "5xx server failure is outcome unknown",
			body:    `printf '{"error":{"type":"server","code":500,"message":"internal error %s"}}\n' '` + secret + `' >&2; exit 1`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:    "unclassified crash is outcome unknown",
			body:    `printf 'crash %s\n' '` + secret + `' >&2; exit 17`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:    "exit 0 non-json is outcome unknown",
			body:    `printf 'plain text %s\n' '` + secret + `'`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
		{
			name:     "timeout",
			body:     `exec sleep 5`,
			timeout:  40 * time.Millisecond,
			wantKind: KindTimeout,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin, _ := writeFakeDeleteCLI(t, tc.body)
			timeout := tc.timeout
			if timeout == 0 {
				timeout = 5 * time.Second
			}
			r := New(Config{Bin: bin, Timeout: timeout})
			err := r.DeleteMessageAs(context.Background(), "bot", "om_example_1")
			if tc.wantNil {
				if err != nil {
					t.Fatalf("got err=%v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("got nil, want error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked secret: %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			if tc.wantKind != "" && KindOf(err) != tc.wantKind {
				t.Fatalf("got kind=%q (%v), want %q", KindOf(err), err, tc.wantKind)
			}
		})
	}
}

func TestDeleteMessageAsNonAuthExpiryDoesNotInvalidateAuthCache(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		wantErr error
	}{
		{
			name:    "recall time expired",
			body:    `printf '{"error":{"type":"api","code":230040,"message":"recall time expired"}}\n' >&2; exit 1`,
			wantErr: ErrDeleteNotRecallable,
		},
		{
			name:    "x509 certificate expired",
			body:    `printf 'x509: certificate has expired\n' >&2; exit 1`,
			wantErr: ErrDeleteOutcomeUnknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, log := writeFakeDeleteCLI(t, `case "$*" in "auth status --json") printf '{}'; exit 0;; esac
`+tc.body)
			r := New(Config{Bin: bin, Timeout: 5 * time.Second})
			if _, err := r.AuthStatus(t.Context()); err != nil {
				t.Fatal(err)
			}
			err := r.DeleteMessageAs(context.Background(), "bot", "om_example_1")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			if _, err := r.AuthStatus(t.Context()); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(log)
			if err != nil || strings.Count(string(raw), "auth status") != 1 {
				t.Fatalf("auth cache invalidated: %q, %v", raw, err)
			}
		})
	}
}

func TestDeleteMessageAsNotInstalled(t *testing.T) {
	r := New(Config{Bin: filepath.Join(t.TempDir(), "missing-lark-cli")})
	err := r.DeleteMessageAs(context.Background(), "bot", "om_example_1")
	if KindOf(err) != KindNotInstalled {
		t.Fatalf("got kind=%q (%v), want KindNotInstalled", KindOf(err), err)
	}
}
