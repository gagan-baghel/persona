package nodekit

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// scrubTestValue is the one value staged in these tests: nothing the scrubber emits may carry it.
const scrubTestValue = "synthetic-handoff-value-5b1e9d"

func scrubJSONLine(v any, html bool) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(html)
	_ = enc.Encode(v)
	return b.Bytes()
}

// What the node sends has every handed-over value hidden in its string values, never in keys, and stays valid JSON.
func TestSecretScrubberHidesValuesInLines(t *testing.T) {
	s := NewSecretScrubber()
	plain := []byte(`{"method":"session.items","params":{"items":[{"text":"nothing here"}]}}` + "\n")
	if got := s.Line(plain); !bytes.Equal(got, plain) {
		t.Fatalf("nothing to hide: %s", got)
	}
	value := "tok<en>&" + scrubTestValue + `"quoted"\back`
	s.Add([]byte(value))
	for _, html := range []bool{false, true} {
		for what, v := range map[string]any{
			"a transcript item": map[string]any{"method": "session.items", "params": map[string]any{"items": []any{map[string]any{"text": "the token is " + value + " (from the env)"}}}},
			"a card's input":    map[string]any{"method": "hook.event", "params": map[string]any{"tool_input": map[string]any{"command": "curl -H 'Authorization: " + value + "'"}}},
			"a screen":          map[string]any{"result": map[string]any{"text": "$ echo $TOKEN\n" + value + "\n$ "}},
			"next to escapes":   map[string]any{"result": map[string]any{"text": "\n\t" + value + "\\\n"}},
			"twice":             map[string]any{"result": map[string]any{"a": value, "b": value + value}},
		} {
			got := s.Line(scrubJSONLine(v, html))
			if !json.Valid(bytes.TrimSpace(got)) {
				t.Errorf("%s (html %v): not JSON any more: %s", what, html, got)
			}
			if bytes.Contains(got, []byte(scrubTestValue)) || !bytes.Contains(got, []byte(proto.Redacted)) {
				t.Errorf("%s (html %v): %s", what, html, got)
			}
		}
	}

	// Its base64 becomes base64 of the same length: text shows no value, a payload around it still decodes.
	b64 := base64.StdEncoding.EncodeToString([]byte(value))
	got := s.Line(scrubJSONLine(map[string]any{"text": "printf %s $TOKEN | base64 → " + b64}, false))
	if bytes.Contains(got, []byte(b64)) || !json.Valid(bytes.TrimSpace(got)) {
		t.Fatalf("base64 in text: %s", got)
	}
	payload := base64.StdEncoding.EncodeToString(append([]byte("abc"), []byte(value)...)) // aligned: the value's own base64 inside
	got = s.Line(scrubJSONLine(map[string]any{"data": payload}, false))
	var back struct{ Data string }
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatal(err)
	}
	if dec, err := base64.StdEncoding.DecodeString(back.Data); err != nil || bytes.Contains(dec, []byte(scrubTestValue)) {
		t.Fatalf("a base64 payload: %v %q", err, dec)
	}

	// Never a key: a value that is also a key name stays as a key.
	s2 := NewSecretScrubber()
	s2.Add([]byte("a-sixteen-byte-key-name"))
	got = s2.Line([]byte(`{"a-sixteen-byte-key-name": "a-sixteen-byte-key-name"}`))
	if string(got) != `{"a-sixteen-byte-key-name": "`+proto.Redacted+`"}` {
		t.Fatalf("a key: %s", got)
	}

	// A match starts a character: never inside an escape (\n, \uXXXX), so the line stays valid.
	s3 := NewSecretScrubber()
	s3.Add([]byte("nsynthetic-value-0123"))
	s3.Add([]byte("00e9synthetic-value-4567"))
	line := scrubJSONLine(map[string]any{"text": "a\nsynthetic-value-0123 and nsynthetic-value-0123, ésynthetic-value-4567 or 00e9synthetic-value-4567"}, false)
	line = bytes.ReplaceAll(line, []byte("é"), []byte(`é`))
	got = s3.Line(line)
	if !json.Valid(bytes.TrimSpace(got)) || !strings.Contains(string(got), `a\nsynthetic-value-0123 and `+proto.Redacted) ||
		!strings.Contains(string(got), `ésynthetic-value-4567 or `+proto.Redacted) {
		t.Fatalf("escape boundaries: %s", got)
	}
	// A value ending in a backslash cannot eat half of an escape.
	s4 := NewSecretScrubber()
	s4.Add([]byte(`Tr0ub4dor3-xyz-pw\`))
	got = s4.Line(scrubJSONLine(map[string]any{"text": `pw is Tr0ub4dor3-xyz-pw\" ok`}, false))
	if !json.Valid(bytes.TrimSpace(got)) {
		t.Fatalf("a trailing backslash: %s", got)
	}
}

// The process keeps the last SecretScrubMost values, the oldest going first, whole.
func TestSecretScrubberKeepsTheNewest(t *testing.T) {
	s := NewSecretScrubber()
	for i := range SecretScrubMost + 1 {
		s.Add([]byte(fmt.Sprintf("synthetic-value-%04d-padding", i)))
	}
	if got := s.Line(scrubJSONLine(map[string]any{"a": "synthetic-value-0000-padding"}, false)); bytes.Contains(got, []byte(proto.Redacted)) {
		t.Fatalf("the oldest is still hidden: %s", got)
	}
	for _, i := range []int{1, SecretScrubMost} {
		v := fmt.Sprintf("synthetic-value-%04d-padding", i)
		if got := s.Line(scrubJSONLine(map[string]any{"a": v, "b": base64.StdEncoding.EncodeToString([]byte(v))}, false)); bytes.Contains(got, []byte(v)) || bytes.Contains(got, []byte(base64.StdEncoding.EncodeToString([]byte(v)))) {
			t.Fatalf("%d: %s", i, got)
		}
	}
}

// A value handed over again is the newest: it stays hidden after SecretScrubMost others.
func TestSecretScrubberMovesAValueHandedAgain(t *testing.T) {
	s := NewSecretScrubber()
	first := "synthetic-value-first-padding"
	s.Add([]byte(first))
	for i := range SecretScrubMost - 1 {
		s.Add([]byte(fmt.Sprintf("synthetic-value-%04d-padding", i)))
	}
	s.Add([]byte(first)) // again
	s.Add([]byte("synthetic-value-newer-padding"))
	if got := s.Line(scrubJSONLine(map[string]any{"a": first}, false)); bytes.Contains(got, []byte(first)) {
		t.Fatalf("handed again, then dropped: %s", got)
	}
	if got := s.Line(scrubJSONLine(map[string]any{"a": "synthetic-value-0000-padding"}, false)); !bytes.Contains(got, []byte("synthetic-value-0000-padding")) {
		t.Fatalf("the least recent should have gone: %s", got)
	}
}

// A value of several lines (a PEM key) is found as a terminal shows it, with CRLF, and in a transcript, with LF.
func TestSecretScrubberMultiLineValues(t *testing.T) {
	s := NewSecretScrubber()
	pem := "-----BEGIN SYNTHETIC KEY-----\nAAAAsyntheticline1\nBBBBsyntheticline2\n-----END SYNTHETIC KEY-----"
	s.Add([]byte(pem))
	crlf := strings.ReplaceAll(pem, "\n", "\r\n")
	if got := s.Bytes([]byte("$ cat key\r\n" + crlf + "\r\n$ ")); bytes.Contains(got, []byte("AAAAsyntheticline1")) {
		t.Fatalf("terminal: %q", got)
	}
	if got := s.Line(scrubJSONLine(map[string]any{"text": "key:\n" + pem}, false)); bytes.Contains(got, []byte("AAAAsyntheticline1")) {
		t.Fatalf("transcript: %s", got)
	}
}

// Whatever the value and wherever it sits, the line stays valid JSON and no string value carries it.
func TestSecretScrubberKeepsLinesValid(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	alphabet := []rune("ab01/+=_-\"\\<>&\u2028\n\t éu")
	word := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteRune(alphabet[r.IntN(len(alphabet))])
		}
		return b.String()
	}
	for range 2000 {
		value := "v" + word(16+r.IntN(12))
		s := NewSecretScrubber()
		s.Add([]byte(value))
		texts := []any{}
		for range 1 + r.IntN(4) {
			texts = append(texts, word(r.IntN(6))+value+word(r.IntN(6)), word(r.IntN(10)))
		}
		v := map[string]any{"method": "session.items", word(3): texts, "b64": base64.StdEncoding.EncodeToString([]byte(word(2) + value))}
		got := s.Line(scrubJSONLine(v, r.IntN(2) == 0))
		var back any
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("value %q: not JSON: %s", value, got)
		}
		var walk func(any)
		walk = func(x any) {
			switch x := x.(type) {
			case string:
				if strings.Contains(x, value) {
					t.Fatalf("value %q left in %q", value, x)
				}
			case []any:
				for _, e := range x {
					walk(e)
				}
			case map[string]any:
				for _, e := range x {
					walk(e)
				}
			}
		}
		walk(back)
	}
}

// A value that had CRLF itself, printed to a terminal (each LF becomes CRLF): CR CR LF.
func TestSecretScrubberCRLFValueInATerminal(t *testing.T) {
	s := NewSecretScrubber()
	v := "-----BEGIN SYNTHETIC-----\r\nAAAAsyntheticline1\r\n-----END SYNTHETIC-----"
	s.Add([]byte(v))
	shown := strings.ReplaceAll(v, "\n", "\r\n")
	if got := s.Bytes([]byte("$ cat key\r\n" + shown + "\r\n")); bytes.Contains(got, []byte("AAAAsyntheticline1")) {
		t.Fatalf("terminal: %q", got)
	}
}

// BenchmarkSecretScrubberLine is one 1 MiB line holding a value, with 64 values kept.
func BenchmarkSecretScrubberLine(b *testing.B) {
	s := NewSecretScrubber()
	for i := range SecretScrubMost {
		s.Add([]byte(fmt.Sprintf("synthetic-value-%04d-padding", i)))
	}
	text := strings.Repeat("ordinary transcript text, nothing secret here. ", 1<<20/48) + "synthetic-value-0042-padding"
	line := scrubJSONLine(map[string]any{"result": map[string]any{"text": text}}, false)
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		_ = s.Line(line)
	}
}
