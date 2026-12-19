package models

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func decodeModelProbePromptForTest(t *testing.T, system, user string) (modelProbeInput, error) {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"provider": "managed",
		"samples":  []map[string]string{{"system": system, "user": user}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return decodeModelProbeInput(args)
}

func TestModelProbePromptLimitBoundary(t *testing.T) {
	exact := strings.Repeat("x", modelProbeMaxPromptBytes)
	if in, err := decodeModelProbePromptForTest(t, "", exact); err != nil || len(in.Samples) != 1 {
		t.Fatalf("prompt at %d bytes rejected: %v", modelProbeMaxPromptBytes, err)
	}
	if _, err := decodeModelProbePromptForTest(t, "", exact+"x"); err == nil ||
		!strings.Contains(err.Error(), "system+user exceeds 131072 bytes") {
		t.Fatalf("prompt one byte over the limit: err = %v", err)
	}

	half := modelProbeMaxPromptBytes / 2
	if _, err := decodeModelProbePromptForTest(t, strings.Repeat("s", half), strings.Repeat("u", half)); err != nil {
		t.Fatalf("combined system+user at the limit rejected: %v", err)
	}
	if _, err := decodeModelProbePromptForTest(t, strings.Repeat("s", half), strings.Repeat("u", half+1)); err == nil {
		t.Fatal("combined system+user one byte over the limit succeeded")
	}

	// encoding/json expands '<' to a six-byte escape. A maximum-size prompt must remain valid inside the raw JSON
	// envelope even when the caller's bytes are escaped rather than copied verbatim.
	escaped := strings.Repeat("<", modelProbeMaxPromptBytes)
	args, err := json.Marshal(map[string]any{
		"provider": "managed",
		"samples":  []map[string]string{{"user": escaped}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) <= modelProbeMaxPromptBytes {
		t.Fatalf("escaped fixture is not larger than the decoded prompt: %d bytes", len(args))
	}
	if _, err := decodeModelProbeInput(args); err != nil {
		t.Fatalf("JSON-escaped maximum prompt rejected (%d raw bytes): %v", len(args), err)
	}
}

func TestModelProbeInputEnvelopeLimit(t *testing.T) {
	args := json.RawMessage(`{"provider":"managed","samples":[{"user":"` +
		strings.Repeat("x", modelProbeMaxInputBytes) + `"}]}`)
	if _, err := decodeModelProbeInput(args); err == nil ||
		!strings.Contains(err.Error(), "input exceeds 8388608 bytes") {
		t.Fatalf("input over the envelope limit: err = %v", err)
	}
}

func TestModelProbeOptionDefaultsAndBounds(t *testing.T) {
	defaults, err := resolveModelProbeOptions(modelProbeInput{})
	if err != nil {
		t.Fatal(err)
	}
	if defaults.concurrency != 1 || defaults.maxTokens != 256 || defaults.timeoutSeconds != 30 {
		t.Fatalf("defaults = %+v, want concurrency 1, max_tokens 256, timeout 30", defaults)
	}

	intPointer := func(v int) *int { return &v }
	accepted := []struct {
		name string
		in   modelProbeInput
		want modelProbeOptions
	}{
		{"tokens lower bound", modelProbeInput{MaxTokens: intPointer(1)}, modelProbeOptions{concurrency: 1, maxTokens: 1, timeoutSeconds: 30}},
		{"tokens upper bound", modelProbeInput{MaxTokens: intPointer(8192)}, modelProbeOptions{concurrency: 1, maxTokens: 8192, timeoutSeconds: 30}},
		{"timeout lower bound", modelProbeInput{TimeoutSeconds: intPointer(1)}, modelProbeOptions{concurrency: 1, maxTokens: 256, timeoutSeconds: 1}},
		{"timeout upper bound", modelProbeInput{TimeoutSeconds: intPointer(180)}, modelProbeOptions{concurrency: 1, maxTokens: 256, timeoutSeconds: 180}},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveModelProbeOptions(tc.in)
			if err != nil || got != tc.want {
				t.Fatalf("options = %+v, err = %v; want %+v", got, err, tc.want)
			}
		})
	}

	rejected := []struct {
		name string
		in   modelProbeInput
		want string
	}{
		{"tokens zero", modelProbeInput{MaxTokens: intPointer(0)}, "max_tokens must be in 1..8192"},
		{"tokens over", modelProbeInput{MaxTokens: intPointer(8193)}, "max_tokens must be in 1..8192"},
		{"timeout zero", modelProbeInput{TimeoutSeconds: intPointer(0)}, "timeout_seconds must be in 1..180"},
		{"timeout over", modelProbeInput{TimeoutSeconds: intPointer(181)}, "timeout_seconds must be in 1..180"},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resolveModelProbeOptions(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestModelProbeTextLimitBoundary(t *testing.T) {
	exact := strings.Repeat("a", modelProbeMaxTextBytes)
	if got, truncated := modelProbeText(exact); got != exact || truncated {
		t.Fatalf("text at the limit changed: bytes=%d truncated=%v", len(got), truncated)
	}
	got, truncated := modelProbeText(exact + "b")
	if !truncated || len(got) != modelProbeMaxTextBytes || got != exact {
		t.Fatalf("text over the limit: bytes=%d truncated=%v", len(got), truncated)
	}

	multibyte := strings.Repeat("界", modelProbeMaxTextBytes/3+1)
	got, truncated = modelProbeText(multibyte)
	if !truncated || len(got) > modelProbeMaxTextBytes || !utf8.ValidString(got) {
		t.Fatalf("multibyte text over the limit: bytes=%d valid=%v truncated=%v", len(got), utf8.ValidString(got), truncated)
	}
}

func TestReadModelProbeResponseLimitBoundary(t *testing.T) {
	if _, err := readModelProbeResponse(bytes.NewReader(make([]byte, modelProbeMaxResponseBytes))); err != nil {
		t.Fatalf("response at the limit rejected: %v", err)
	}
	if _, err := readModelProbeResponse(bytes.NewReader(make([]byte, modelProbeMaxResponseBytes+1))); err == nil ||
		!strings.Contains(err.Error(), "provider response exceeds 4194304 bytes") {
		t.Fatalf("response one byte over the limit: err = %v", err)
	}
}
