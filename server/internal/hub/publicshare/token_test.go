package publicshare

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestWellFormedShareToken(t *testing.T) {
	raw48 := make([]byte, 48)
	if _, err := rand.Read(raw48); err != nil {
		t.Fatal(err)
	}
	valid := base64.RawURLEncoding.EncodeToString(raw48)
	if len(valid) != 64 {
		t.Fatalf("encoded length = %d, want 64", len(valid))
	}
	raw, ok := WellFormedShareToken(valid)
	if !ok {
		t.Fatal("valid token rejected")
	}
	if len(raw) != 48 {
		t.Fatalf("decoded length = %d, want 48", len(raw))
	}
	for _, bad := range []string{
		"",
		"too-short",
		valid + "=",     // padding is not canonical RawURL and changes length
		valid[:63],      // one char short
		"!" + valid[1:], // invalid alphabet
	} {
		if _, ok := WellFormedShareToken(bad); ok {
			t.Fatalf("malformed token accepted: %q", bad)
		}
	}
	// 64 canonical RawURL characters decoding to 48 bytes are well-formed even when all zero.
	if _, ok := WellFormedShareToken(strings.Repeat("A", 64)); !ok {
		t.Fatal("canonical zero token rejected")
	}
}
