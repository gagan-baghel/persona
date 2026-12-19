package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

func TestCLISelfTest(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"--selftest"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("selftest exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "voicelint selftest: PASS") {
		t.Fatalf("unexpected selftest output: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = run([]string{"--selftest", "--json"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("selftest --json exit=%d stderr=%s", code, errBuf.String())
	}
	var parsed cliSelfTestResult
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal selftest json: %v (raw=%q)", err, out.String())
	}
	if !parsed.Pass || parsed.Cases != voicelint.SelfTestCount() || parsed.Cases < 45 {
		t.Fatalf("parsed selftest json = %+v", parsed)
	}
}

func TestCLIStdinJSONAndOptions(t *testing.T) {
	input := "See https://ops.example.com/deploy/15528421, deploy 15528421, !258, ch_9f8e7d6c5b, task 305132802"
	var out, errBuf bytes.Buffer
	code := run([]string{
		"--stdin", "--json",
		"--audience", "im",
		"--handle-prefixes", "ch_, usr_",
	}, strings.NewReader(input), &out, &errBuf)
	if code != 0 {
		t.Fatalf("default observation mode must exit 0, got %d stderr=%s", code, errBuf.String())
	}
	var res cliScanResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal scan json: %v (raw=%q)", err, out.String())
	}
	if res.Lang != proto.VoiceLintLangEn || res.Clean || res.Count != 4 || len(res.Observations) != 4 {
		t.Fatalf("scan json = %+v", res)
	}

	// Same input with --fail-on-hits exits 2.
	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"--json", "--fail-on-hits",
		"--handle-prefixes", "ch_",
	}, strings.NewReader(input), &out, &errBuf)
	if code != 2 {
		t.Fatalf("--fail-on-hits exit=%d, want 2", code)
	}

	// Autolinks + human-refs suppress expected observations -> clean exit 0 even with --fail-on-hits.
	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"--json", "--fail-on-hits",
		"--audience", "code_review",
		"--autolinks", "!, #",
		"--handle-prefixes", "ch_",
		"--human-refs", "15528421, ch_9f8e7d6c5b, 305132802",
	}, strings.NewReader(input), &out, &errBuf)
	if code != 0 {
		t.Fatalf("exempted input exit=%d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	var cleanRes cliScanResult
	if err := json.Unmarshal(out.Bytes(), &cleanRes); err != nil {
		t.Fatalf("unmarshal clean json: %v", err)
	}
	if !cleanRes.Clean || cleanRes.Count != 0 || len(cleanRes.Observations) != 0 {
		t.Fatalf("clean json = %+v", cleanRes)
	}
}

func TestCLIFileAndPlainOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.txt")
	// i18n-ignore: Chinese draft test fixture
	if err := os.WriteFile(path, []byte("任务 305132802 已完成"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := run([]string{"--file", path}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("--file exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "OBSERVATIONS (1 total, lang=zh)") ||
		!strings.Contains(out.String(), "BARE_LABELED_ENTITY_ID: 1") {
		t.Fatalf("plain output = %q", out.String())
	}

	cleanPath := filepath.Join(dir, "clean.txt")
	if err := os.WriteFile(cleanPath, []byte("All checks passed."), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = run([]string{"--file", cleanPath}, strings.NewReader(""), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "CLEAN (0 observations, lang=en)") {
		t.Fatalf("clean plain output = (code=%d, %q)", code, out.String())
	}
}

func TestCLIErrorCases(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"unknown_flag", []string{"--nonexistent"}},
		{"positional_arg", []string{"extra.txt"}},
		{"file_and_stdin", []string{"--file", "a.txt", "--stdin"}},
		{"selftest_and_file", []string{"--selftest", "--file", "a.txt"}},
		{"selftest_and_stdin", []string{"--selftest", "--stdin"}},
		{"empty_file_flag", []string{"--file", ""}},
		{"missing_file", []string{"--file", filepath.Join(t.TempDir(), "does-not-exist.txt")}},
		{"mutually_exclusive_modes", []string{"--prepare-markdown", "--check-ratios"}},
		{"verify_without_remote", []string{"--verify-readback"}},
		{"verify_invalid_format", []string{"--verify-readback", "--remote", "x.txt", "--remote-format", "html"}},
		{"remote_without_verify", []string{"--remote", "x.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if code := run(tc.args, strings.NewReader(""), &out, &errBuf); code != 1 {
				t.Fatalf("%s: exit=%d, want 1 (stderr=%q)", tc.name, code, errBuf.String())
			}
		})
	}
}

func TestCLIPrepareMarkdown(t *testing.T) {
	// Plain output prints normalized text verbatim (no added trailing newline).
	var out, errBuf bytes.Buffer
	code := run([]string{"--prepare-markdown"}, strings.NewReader("Latency 8~9ms and ~100ms ~200ms"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("without --strict expected exit 0, got %d stderr=%s", code, errBuf.String())
	}
	if out.String() != "Latency 8–9ms and ~100ms ~200ms" {
		t.Fatalf("plain output = %q", out.String())
	}

	// JSON output + --strict exits 1 when warnings exist.
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--prepare-markdown", "--json", "--strict"}, strings.NewReader("15722/16570 >= 95% and 8~9ms"), &out, &errBuf)
	if code != 1 {
		t.Fatalf("with --strict and warning expected exit 1, got %d", code)
	}
	var res cliPrepareMarkdownResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v (raw=%q)", err, out.String())
	}
	if !res.Changed || res.TildeRangeFixes != 1 || res.RatioChecked != 1 || len(res.RatioWarnings) != 1 || len(res.WarningCodes) != 1 {
		t.Fatalf("unexpected json result: %+v", res)
	}

	// Clean with --strict exits 0.
	out.Reset()
	errBuf.Reset()
	code = run([]string{"--prepare-markdown", "--strict"}, strings.NewReader("8~9ms"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("clean --strict expected exit 0, got %d", code)
	}
}

func TestCLICheckRatios(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"--check-ratios", "--json"}, strings.NewReader("15,722/16,570 >= 95%"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("without --strict expected exit 0, got %d", code)
	}
	var res cliRatioCheckResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.Clean || res.CheckedCount != 1 || res.HitCount != 1 {
		t.Fatalf("unexpected ratio result: %+v", res)
	}

	out.Reset()
	code = run([]string{"--check-ratios", "--strict"}, strings.NewReader("15,722/16,570 >= 95%"), &out, &errBuf)
	if code != 1 || !strings.Contains(out.String(), voicelint.WarningCodeRatioThresholdMismatch) {
		t.Fatalf("strict output = (code=%d, %q)", code, out.String())
	}

	out.Reset()
	code = run([]string{"--check-ratios", "--strict"}, strings.NewReader("19/20 >= 95%"), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "CLEAN") {
		t.Fatalf("clean strict output = (code=%d, %q)", code, out.String())
	}
}

func TestCLIVerifyReadback(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "local.md")
	remoteBad := filepath.Join(dir, "remote_bad.xml")
	remoteOK := filepath.Join(dir, "remote_ok.xml")
	if err := os.WriteFile(localPath, []byte("# Title\n\nSee https://example.com/a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(remoteBad, []byte("<p><del>oops</del> https://example.com/a</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(remoteOK, []byte("<p>See https://example.com/a</p>"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"--verify-readback", "--file", localPath, "--remote", remoteBad, "--remote-format", "xml", "--json"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("without --strict expected exit 0, got %d stderr=%s", code, errBuf.String())
	}
	var res cliReadbackResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.OK || res.WarningCount < 2 {
		t.Fatalf("expected >= 2 warnings, got %+v", res)
	}

	out.Reset()
	code = run([]string{"--verify-readback", "--file", localPath, "--remote", remoteBad, "--remote-format", "xml", "--strict"}, strings.NewReader(""), &out, &errBuf)
	if code != 1 {
		t.Fatalf("with --strict expected exit 1, got %d", code)
	}

	out.Reset()
	code = run([]string{"--verify-readback", "--file", localPath, "--remote", remoteOK, "--remote-format", "xml", "--title", "Title", "--strict"}, strings.NewReader(""), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "OK") {
		t.Fatalf("matching title --strict = (code=%d, %q, stderr=%q)", code, out.String(), errBuf.String())
	}
}
