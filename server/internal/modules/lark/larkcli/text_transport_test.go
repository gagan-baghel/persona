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

	cli "github.com/nwverse/persona/server/extensions/lark/larkcli"
)

func TestTextTransportLiteralBytes(t *testing.T) {
	for _, text := range []string{"@Example hello", "-", "line one\n\"quoted\" \\ $HOME\n", "@/example/body.txt"} {
		for _, reply := range []bool{false, true} {
			for _, identity := range []string{"bot", "user"} {
				t.Run(text+identity+map[bool]string{true: "reply", false: "send"}[reply], func(t *testing.T) {
					dir := t.TempDir()
					bin := filepath.Join(dir, "cli")
					contentPath := filepath.Join(dir, "content.json")
					t.Setenv("TEXT_CONTENT", contentPath)
					// Capture the single --content argument, then decode it as the CLI does.
					script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--text" ]; then printf '%s\n' 'unexpected --text' >&2; exit 2; fi
 if [ "$1" = "--content" ]; then shift; printf '%s' "$1" > "$TEXT_CONTENT"; fi
 shift
done
printf '{"ok":true}'
`
					if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
						t.Fatal(err)
					}
					r := New(Config{Bin: bin, Timeout: time.Second})
					var err error
					if reply {
						_, err = r.ReplyTextAs(context.Background(), identity, "om_example", text, "stable", true)
					} else {
						_, err = r.SendTextAs(context.Background(), identity, "oc_example", text, "stable")
					}
					if err != nil {
						t.Fatal(err)
					}
					raw, err := os.ReadFile(contentPath)
					if err != nil {
						t.Fatalf("CLI did not receive --content: %v", err)
					}
					var content struct {
						Text string `json:"text"`
					}
					if err := json.Unmarshal(raw, &content); err != nil {
						t.Fatalf("content %q: %v", raw, err)
					}
					if content.Text != text {
						t.Fatalf("decoded text = %q, want %q", content.Text, text)
					}
				})
			}
		}
	}
}

func TestFailureSafeDiagnostic(t *testing.T) {
	for _, stream := range []bool{false, true} {
		raw := []byte(`{"code":230001,"error":{"type":"validation","subtype":"invalid_argument","param":"--text","message":"secret body token=private","code":"230002"}}`)
		result := cli.Captured(raw, nil)
		if stream {
			result = cli.Captured(nil, raw)
		}
		err := classifyFailure(result)
		if err == nil || err.Diagnostic == nil || err.Diagnostic.Code != "230002" || err.Diagnostic.Param != "--text" || err.Diagnostic.Reason != "The source application rejected the reply text before sending." {
			t.Fatalf("diagnostic = %+v", err)
		}
	}
}

func TestFailureValidationWithoutCode(t *testing.T) {
	err := classifyFailure(cli.Captured(nil, []byte(`{"error":{"type":"validation","subtype":"invalid_argument","param":"--text","message":"private bot not in the chat token expired not found missing scope"}}`)))
	if err == nil || err.Diagnostic == nil || err.Diagnostic.Type != "validation" || err.Kind != KindOther {
		t.Fatalf("lost local validation: %+v", err)
	}
}

func TestTextFailureDiagnosticSubprocess(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cli")
	script := `#!/bin/sh
printf '%s\n' '{"error":{"type":"validation","subtype":"invalid_argument","param":"--text","message":"private body token"}}' >&2
exit 2
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := New(Config{Bin: bin, Timeout: time.Second}).ReplyText(context.Background(), "om_example", "@Example", "stable", true)
	var failure *Error
	if !errors.As(err, &failure) || failure.Diagnostic == nil || failure.Diagnostic.Param != "--text" {
		t.Fatalf("missing subprocess diagnosis: %v", err)
	}
	raw, _ := json.Marshal(failure)
	if strings.Contains(string(raw), "private") || strings.Contains(err.Error(), "private") {
		t.Fatalf("unsafe failure: %s", raw)
	}
}
