package kbhistory

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type anchorReaderAtFunc func([]byte, int64) (int, error)

func (f anchorReaderAtFunc) ReadAt(p []byte, off int64) (int, error) { return f(p, off) }

func TestReadAnchorSpanAtRequiresTheWholeSpan(t *testing.T) {
	buf := make([]byte, 4)
	full := bytes.NewReader([]byte("data"))
	if err := readAnchorSpanAt(full, buf, 0); err != nil {
		t.Fatalf("full read: %v", err)
	}
	short := bytes.NewReader([]byte("da"))
	if err := readAnchorSpanAt(short, buf, 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short read err=%v, want unexpected EOF", err)
	}
	sentinel := errors.New("device failed")
	failing := anchorReaderAtFunc(func([]byte, int64) (int, error) { return 0, sentinel })
	if err := readAnchorSpanAt(failing, buf, 0); !errors.Is(err, sentinel) {
		t.Fatalf("I/O error=%v, want sentinel", err)
	}
}
