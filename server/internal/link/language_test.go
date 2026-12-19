package link

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestCandidateSummaryCanonicalBytesAndPresentation(t *testing.T) {
	err := errors.Join(
		&attemptError{ep: Endpoint{URL: "https://192.0.2.10:18662", Kind: "lan"}, err: NewTextError("link-errors.timeout", nil)},
		&attemptError{ep: Endpoint{URL: "https://hub.example.com:18662", Kind: "name"}, err: errors.New("peer 原文：keep")},
	)
	canonical := "内网 192.0.2.10:18662：超时；域名 hub.example.com:18662：peer 原文：keep"
	requireEqual(t, summary(err), canonical)
	for _, language := range []i18n.Lang{i18n.En, i18n.Ja, i18n.Lang("fr")} {
		t.Setenv("PERSONA_LANG", string(language))
		got := summary(err)
		requireThat(t, got == canonical, "language %s changed canonical summary: %q", language, got)
	}
	requireEqual(t, summaryText(i18n.En, err), "LAN 192.0.2.10:18662: timed out; Domain hub.example.com:18662: peer 原文：keep")
	joined := ErrorText(i18n.En, err)
	requireThat(t, strings.Count(joined, "\n") == 1 && !strings.Contains(joined, "；"), "errors.Join presentation changed its newline separator: %q", joined)
}

func TestSavedCandidateKinds(t *testing.T) {
	for _, kind := range textKinds {
		for _, lang := range []i18n.Lang{i18n.En, i18n.Ja} {
			err := &attemptError{ep: Endpoint{URL: "https://[2001:db8::1]:443/hub", Kind: kind}, err: NewTextError("link-errors.timeout", nil)}
			if got, want := StatusErrorText(lang, summary(err)), summaryText(lang, err); got != want {
				t.Fatalf("kind %s: got %q, want %q", kind, got, want)
			}
		}
	}
}

func TestStatusErrorTextRecognizesOnlyKnownShapes(t *testing.T) {
	for _, test := range []struct {
		name, canonical, english string
	}{
		{"candidate", "内网 192.0.2.10:18662：超时", "LAN 192.0.2.10:18662: timed out"},
		{"listener", ":18663：端口被占用了", ":18663: the port is already in use"},
		{"node down", "本机的常驻 node 没在运行（/tmp/node.sock 连不上）：persona-link node install（systemd 用户服务）", "This computer's Persona background service isn't running (cannot connect to /tmp/node.sock): run persona-link node install (systemd user service)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireEqual(t, StatusErrorText(i18n.En, test.canonical), test.english)
			requireEqual(t, StatusErrorText(i18n.ZhHans, test.canonical), test.canonical)
		})
	}
	for _, text := range []string{
		"域名 b：peer 原文：keep",
		"peer：detail",
		"/tmp/link.json: peer：detail",
		"not-an-address：端口被占用了",
		":18663：an unrecognized operating-system error",
	} {
		got := StatusErrorText(i18n.En, text)
		checkThat(t, got == text, "unknown text %q changed to %q", text, got)
	}
}

func TestNodeMissingCanonicalAndLocalizedViews(t *testing.T) {
	err := nodeMissing("linux", "/tmp/node.sock")
	canonical := "本机的常驻 node 没在运行（/tmp/node.sock 连不上）：persona-link node install（systemd 用户服务）"
	requireThat(t, err.Error() == canonical, "Error = %q", err)
	requireEqual(t, ErrorText(i18n.En, err), "This computer's Persona background service isn't running (cannot connect to /tmp/node.sock): run persona-link node install (systemd user service)")
	if got := ErrorText(i18n.Ja, err); got == canonical || !strings.Contains(got, "/tmp/node.sock") {
		t.Fatalf("Japanese = %q", got)
	}
	requireThat(t, strings.Contains(canonical, NodeDownSelf+NodeDownMarker), "the hub and manager's canonical node-down markers changed")
}

func TestMaintainerLogAndTerminalErrorViews(t *testing.T) {
	err := NewTextError("link-errors.heartbeat_timeout", errors.New("boom"))
	if got, want := err.Error(), "Persona 服务器没有回应心跳：boom"; got != want {
		t.Fatalf("canonical error = %q, want %q", got, want)
	}
	requireEqual(t, ErrorText(i18n.En, err), "The Persona server didn't answer the heartbeat: boom")
	if got := ErrorText(i18n.Ja, err); got == err.Error() || !strings.HasSuffix(got, "boom") {
		t.Fatalf("terminal view = %q", got)
	}
}

func TestPassivePeerTextDoesNotFollowTerminalLanguage(t *testing.T) {
	t.Setenv("PERSONA_LANG", "ja")
	for _, test := range []struct {
		key  string
		want string
	}{
		{"rate_limited", "认证失败太多次，稍后再试"},
		{"wrong_credential", "凭据不对：这台电脑只认配对它的那台 Persona 服务器"},
		{"pair_json_required", "要一个 JSON：{code, token, machine, hub_id, hub_name}"},
		{"code_required", "没有 code"},
		{"token_invalid", "token 要 32 到 512 个可打印的 ASCII 字符，不含空白"},
		{"machine_required", "没有 machine（Persona 服务器给这台电脑的机器 id）"},
		{"bad_code", "配对码不对、过期了或者已经用过：在这台电脑上重新 persona-link pair --listen"},
		{"pair_save_failed", "存不下配对结果"},
		{"websocket_required", "要 WebSocket 升级"},
	} {
		t.Run(test.key, func(t *testing.T) {
			requireEqual(t, defaultText("link-peer."+test.key), test.want)
		})
	}
}

func TestMalformedConfigKeepsCanonicalParserDetail(t *testing.T) {
	path := newConfigPath(t) + "."
	requireNoError(t, os.WriteFile(path, []byte(`{broken`), 0o600))
	_, err := Read(path)
	requireThat(t, err != nil, "malformed JSON loaded")
	const detail = "invalid character 'b' looking for beginning of object key string"
	canonical := path + ": " + detail
	requireThat(t, err.Error() == canonical, "canonical error = %q, want %q", err, canonical)
	requireEqual(t, ErrorText(i18n.ZhHans, err), canonical)
	requireEqual(t, ErrorText(i18n.En, err), "Cannot read "+path+": "+detail)
	requireEqual(t, ErrorText(i18n.Ja, err), path+" を読み取れません："+detail)
	var syntax *json.SyntaxError
	requireThat(t, errors.As(err, &syntax) && syntax.Offset == 2, "cause is not the JSON parser's syntax error: %T %v", syntax, err)
	requireThat(t, errors.Is(err, syntax), "errors.Is does not reach the JSON parser's cause")
	err = Update(path, func(*Config) error { t.Fatal("edited malformed config"); return nil })
	requireThat(t, errors.As(err, &syntax) && syntax.Offset == 2, "update lost the parser error: %v", err)
	for _, lang := range []i18n.Lang{i18n.ZhHans, i18n.En, i18n.Ja} {
		requireEqual(t, ErrorText(lang, err), canonical)
	}
}

func TestTextErrorCauseFillsErrorAlongsideArguments(t *testing.T) {
	cause := errors.New("disk full")
	const path = "/tmp/persona-link"
	args := i18n.Args{"path": path}
	err := NewTextError("link-cli.binary_install_failed", cause, args)
	if got, want := err.Error(), "放不进 "+path+"：disk full"; got != want {
		t.Fatalf("canonical error = %q, want %q", got, want)
	}
	if got, want := ErrorText(i18n.En, err), "Cannot install "+path+": disk full"; got != want {
		t.Fatalf("English error = %q, want %q", got, want)
	}
	requireThat(t, errors.Is(err, cause), "errors.Is does not reach the install failure")
	_, mutated := args["error"]
	requireThat(t, !mutated, "the constructor mutated the caller's argument map")

	explicit := errors.New("shown detail")
	withExplicitError := NewTextError("link-cli.binary_install_failed", cause, i18n.Args{"path": path, "error": explicit})
	if got, want := ErrorText(i18n.En, withExplicitError), "Cannot install "+path+": shown detail"; got != want {
		t.Fatalf("explicit error argument = %q, want %q", got, want)
	}
	requireThat(t, errors.Is(withExplicitError, cause), "an explicit error argument detached the wrapped cause")
}

func TestLegacyErrorFallbackPreservesData(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.Ja} {
		args := i18n.Args{"expected": "first", "actual": "second"}
		text := defaultText("link-errors.pair_machine_mismatch", args)
		if got, want := StatusErrorText(lang, text), i18n.T(lang, "link-errors.pair_machine_mismatch", args); got != want {
			t.Fatalf("translated %q, want %q", got, want)
		}
	}
}
