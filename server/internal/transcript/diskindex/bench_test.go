package diskindex

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkRecordPutGet(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "index"), 64<<20)
	if err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte(`{"id":"tool#0","off":123456,"len":4096}`), 64)
	meta := NewMeta(1, 1<<20, time.Unix(1, 0), time.Unix(2, 0), 3, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.PutRecord("items", "session", meta, payload); err != nil {
			b.Fatal(err)
		}
		if _, _, ok := s.GetRecord("items", "session"); !ok {
			b.Fatal("miss")
		}
	}
}

func BenchmarkBlobPutAndRead(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "index"), 64<<20)
	if err != nil {
		b.Fatal(err)
	}
	data := bytes.Repeat([]byte("oversized tool output line\n"), 4096)
	ref, err := s.PutBlob(data)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := s.ReadBlob(ref)
		if err != nil || len(got) != len(data) {
			b.Fatal(err)
		}
	}
}
