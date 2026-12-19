package artifactrules

import (
	"encoding/base64"
	"testing"
)

func TestWellFormedToken(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	good := base64.RawURLEncoding.EncodeToString(raw)
	if len(good) != 43 {
		t.Fatalf("canonical token length = %d, want 43", len(good))
	}
	if !WellFormedToken(good) {
		t.Fatal("canonical 32-byte raw-URL token must be well formed")
	}
	// Flipping a character breaks the canonical re-encoding check.
	flipped := good[:42]
	if good[42] == 'A' {
		flipped += "B"
	} else {
		flipped += "A"
	}
	if flipped == good || WellFormedToken(flipped) {
		t.Fatalf("flipped token %q should be malformed", flipped)
	}
	for _, tok := range []string{"", "short", good[:42], good + "x", good[:len(good)-1] + "=", good + "\n", "not base64!!"} {
		if WellFormedToken(tok) {
			t.Errorf("expected malformed %q", tok)
		}
	}
}
