package proto

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileTypeFixture is one of spec/fixtures/file-types: a real TypeScript module and a real MPEG-TS segment (ffmpeg).
func fileTypeFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "file-types", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScriptOrStreamGoesByTheBytes(t *testing.T) {
	script, segment := fileTypeFixture(t, "typescript.ts"), fileTypeFixture(t, "segment.ts")
	if len(segment)%188 != 0 || len(segment) < ScriptOrStreamProbe {
		t.Fatalf("segment fixture is %d bytes, not whole packets", len(segment))
	}
	// M2TS / AVCHD: a 4-byte timestamp before every 188-byte packet.
	var m2ts []byte
	for i := 0; i < len(segment); i += 188 {
		m2ts = append(append(m2ts, 0, 0, 0, byte(i)), segment[i:i+188]...)
	}
	// Text that has the sync byte where packets would start is still text.
	letters := []byte(strings.Repeat("G", 600))
	cut := []byte("const greeting = \"你好\";\n") // a probe can stop inside a character
	cut = cut[:bytes.IndexRune(cut, '好')+1]
	for _, test := range []struct {
		name string
		head []byte
		want string
	}{
		{"TypeScript", script, MimeTypeScript},
		{"TypeScript, probed", script[:min(len(script), ScriptOrStreamProbe)], MimeTypeScript},
		{"MPEG-TS", segment, MimeTransportStream},
		{"MPEG-TS, probed", segment[:ScriptOrStreamProbe], MimeTransportStream},
		{"MPEG-TS, node head", segment[:512], MimeTransportStream},
		{"M2TS", m2ts[:ScriptOrStreamProbe], MimeTransportStream},
		{"G every 188 bytes", letters, MimeTypeScript},
		{"cut character", cut, MimeTypeScript},
		{"empty", nil, MimeTypeScript},
		{"one packet", segment[:188], ""},
		{"lost sync", append(append([]byte{}, segment[:376]...), 0x48), ""},
		{"other binary", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), ""},
	} {
		if got := ScriptOrStream(test.head); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
	for ext, want := range map[string]bool{".ts": true, ".mts": true, ".cts": true, ".tsx": false, ".m2ts": false, ".js": false} {
		if ScriptOrStreamExt(ext) != want {
			t.Errorf("ScriptOrStreamExt(%q) = %v", ext, !want)
		}
	}
}

func TestScriptOrStreamRejectsInvalidUTF8Tail(t *testing.T) {
	for _, tc := range []struct {
		name string
		head []byte
		want string
	}{
		{"1-byte binary 0xff", []byte{0xff}, ""},
		{"1-byte stray continuation", []byte{0x80}, ""},
		{"2-byte stray continuations", []byte{0x80, 0x80}, ""},
		{"3-byte binary", []byte{0xff, 0xfe, 0xfd}, ""},
		{"overlong 2-byte lead 0xc0", []byte{0xc0, 0xaf}, ""},
		{"overlong 2-byte lead 0xc1", []byte{0xc1, 0x80}, ""},
		{"text plus 0xff", []byte("export const x = 1;\xff"), ""},
		{"text plus stray continuation", []byte("export const x = 1;\x80"), ""},
		{"text plus overlong 2-byte", []byte("export const x = 1;\xc0\xaf"), ""},
		{"text plus overlong 3-byte prefix", []byte("export const x = 1;\xe0\x80"), ""},
		{"text plus surrogate prefix", []byte("export const x = 1;\xed\xa0"), ""},
		{"text plus overlong 4-byte prefix", []byte("export const x = 1;\xf0\x80"), ""},
		{"text plus above U+10FFFF prefix", []byte("export const x = 1;\xf4\x90"), ""},
		{"text plus invalid lead 0xf5", []byte("export const x = 1;\xf5\x80"), ""},
		{"text plus consecutive leads", []byte("export const x = 1;\xc2\xc2"), ""},
		{"text plus bad 3rd byte", []byte("export const x = 1;\xe5\xa5\xe5"), ""},
		{"text plus broken 4-byte rune", []byte("export const x = 1;\xf0\x9f\x98 "), ""},
		{"valid cut 1 of 2 bytes", []byte("abc\xc2"), MimeTypeScript},
		{"valid cut 1 of 3 bytes", []byte("abc\xe5"), MimeTypeScript},
		{"valid cut 2 of 3 bytes", []byte("abc\xe5\xa5"), MimeTypeScript},
		{"valid cut E0 min 2nd byte", []byte("abc\xe0\xa0"), MimeTypeScript},
		{"valid cut ED max pre-surrogate", []byte("abc\xed\x9f"), MimeTypeScript},
		{"valid cut F0 min 2nd byte", []byte("abc\xf0\x90"), MimeTypeScript},
		{"valid cut F4 max 2nd byte", []byte("abc\xf4\x8f"), MimeTypeScript},
		{"valid cut 3 of 4 bytes", []byte("abc\xf0\x9f\x98"), MimeTypeScript},
		{"valid 2-byte cut at start", []byte("\xe5\xa5"), MimeTypeScript},
	} {
		if got := ScriptOrStream(tc.head); got != tc.want {
			t.Errorf("%s (%x): ScriptOrStream = %q, want %q", tc.name, tc.head, got, tc.want)
		}
	}
}
