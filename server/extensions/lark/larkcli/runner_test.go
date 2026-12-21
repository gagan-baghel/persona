package larkcli

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestCappedBufferBoundariesAndConcurrency(t *testing.T) {
	b := &cappedBuffer{limit: 4}
	if n, err := b.Write([]byte("abcd")); err != nil || n != 4 {
		t.Fatalf("Write exact limit = (%d, %v)", n, err)
	}
	if got, trunc := b.bytes(); string(got) != "abcd" || trunc {
		t.Fatalf("exact limit = (%q, %v), want (\"abcd\", false)", got, trunc)
	}
	// A zero-byte write when full must not mark truncated.
	if n, err := b.Write(nil); err != nil || n != 0 {
		t.Fatalf("Write(nil) = (%d, %v)", n, err)
	}
	if _, trunc := b.bytes(); trunc {
		t.Fatal("zero-byte write at full capacity marked truncated")
	}
	// Writing one byte past limit marks truncated while preserving first limit bytes.
	if n, err := b.Write([]byte("e")); err != nil || n != 1 {
		t.Fatalf("Write(+1) = (%d, %v)", n, err)
	}
	if got, trunc := b.bytes(); string(got) != "abcd" || !trunc {
		t.Fatalf("limit+1 = (%q, %v), want (\"abcd\", true)", got, trunc)
	}

	// Zero limit ignores empty writes and truncates non-empty writes.
	z := &cappedBuffer{limit: 0}
	_, _ = z.Write(nil)
	if _, trunc := z.bytes(); trunc {
		t.Fatal("zero-limit buffer marked truncated on empty write")
	}
	_, _ = z.Write([]byte("x"))
	if got, trunc := z.bytes(); len(got) != 0 || !trunc {
		t.Fatalf("zero-limit non-empty = (%q, %v), want (\"\", true)", got, trunc)
	}

	// Concurrent writers and readers must stay race-free and bounded.
	cb := &cappedBuffer{limit: 64}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				_, _ = cb.Write([]byte("0123456789"))
				_, _ = cb.bytes()
			}
		}()
	}
	wg.Wait()
	if got, trunc := cb.bytes(); len(got) != 64 || !trunc {
		t.Fatalf("concurrent cappedBuffer = (len=%d, trunc=%v), want (64, true)", len(got), trunc)
	}
}

func TestLoginLineWriterEdgeCases(t *testing.T) {
	newWriter := func() (*string, *loginLineWriter) {
		var last string
		return &last, &loginLineWriter{line: func(line string) { last = line }}
	}
	t.Run("split URL and split CRLF across writes", func(t *testing.T) {
		last, w := newWriter()
		_, _ = w.Write([]byte("Open https://accounts.feishu.cn/device?user_"))
		_, _ = w.Write([]byte("code=SPLIT-1\r"))
		_, _ = w.Write([]byte("\n"))
		if got := *last; got != "Open https://accounts.feishu.cn/device?user_code=SPLIT-1" {
			t.Fatalf("info = %+v, want SPLIT-1", got)
		}
	})

	t.Run("exact 64KiB line accepted", func(t *testing.T) {
		last, w := newWriter()
		suffix := " https://accounts.feishu.cn/device?user_code=EXACT-64K"
		line := strings.Repeat("a", loginLineLimit-len(suffix)) + suffix
		_, _ = w.Write([]byte(line + "\n"))
		if got := *last; got != line {
			t.Fatalf("info = %+v, want EXACT-64K", got)
		}
	})

	t.Run("64KiB+1 line skipped without merging next line", func(t *testing.T) {
		last, w := newWriter()
		_, _ = w.Write(bytes.Repeat([]byte("a"), loginLineLimit+1))
		_, _ = w.Write([]byte("\nhttps://accounts.feishu.cn/device?user_code=AFTER-BIG\n"))
		if got := *last; got != "https://accounts.feishu.cn/device?user_code=AFTER-BIG" {
			t.Fatalf("info = %+v, want AFTER-BIG", got)
		}
	})

	t.Run("mid-line truncation at 1MiB scan cap discards partial URL and frees buffer", func(t *testing.T) {
		last, w := newWriter()
		// Fill just shy of loginScanLimit so the URL is cut in half across the cap.
		prefixURL := "https://accounts.feishu.cn/device?user_code=HALF-CUT"
		cutAt := len(prefixURL) - 4 // leaves "HALF" before cap, "-CUT" after cap
		padLen := loginScanLimit - cutAt
		for padLen > 0 {
			chunk := min(padLen, 4096)
			buf := bytes.Repeat([]byte("z"), chunk)
			buf[len(buf)-1] = '\n'
			_, _ = w.Write(buf)
			padLen -= chunk
		}
		_, _ = w.Write([]byte(prefixURL + "\n"))
		w.Flush()
		if got := *last; strings.Contains(got, "user_code") {
			t.Fatalf("partial URL across 1MiB cap was parsed: %+v", got)
		}
		if w.buf != nil {
			t.Fatal("loginLineWriter retained line buffer after reaching scan limit")
		}
	})

	t.Run("unterminated final line parsed on Flush", func(t *testing.T) {
		last, w := newWriter()
		_, _ = w.Write([]byte("https://accounts.feishu.cn/device?user_code=NO-NEWLINE"))
		if got := *last; got != "" {
			t.Fatalf("parsed before newline or Flush: %+v", got)
		}
		w.Flush()
		if got := *last; got != "https://accounts.feishu.cn/device?user_code=NO-NEWLINE" {
			t.Fatalf("Flush did not parse unterminated line: %+v", got)
		}
	})
}
