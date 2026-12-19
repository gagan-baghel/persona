package storage

import (
	"bytes"
	"errors"
	"testing"
)

func TestSeedEnforcesGrantAndArchiveBinding(test *testing.T) {
	grant := testScope().Granted
	seed := NewSeed(grant)
	if err := seed.Put("unknown", nil); !errors.Is(err, ErrDenied) {
		test.Fatalf("undeclared key: %v", err)
	}
	grant.Blobs = false
	if _, err := seed.Blob("media/object", nil); !errors.Is(err, ErrDenied) {
		test.Fatalf("undeclared blob access: %v", err)
	}
	grant.Blobs = true
	data := bytes.Repeat([]byte("x"), ChunkMost+1)
	if err := seed.Put("media/object", data); !errors.Is(err, ErrQuota) {
		test.Fatalf("oversize inline: %v", err)
	}
	handle, err := seed.Blob("media/object", data)
	if err != nil {
		test.Fatal(err)
	}
	for _, key := range []string{"media/object", "media/other"} {
		if err := seed.Put(key, []byte(handle)); err != nil {
			test.Fatal(err)
		}
	}
	if _, err := seed.Encode(); err != nil {
		test.Fatal(err)
	}
	read := func(entry []byte) (string, int, error) { return string(entry), len(data), nil }
	if _, err := seed.state.ReadArchive(grant, "media/other", read); !errors.Is(err, ErrCorrupt) {
		test.Fatalf("cross-key read: %v", err)
	}
	if raw, err := seed.state.ReadArchive(grant, "media/object", read); err != nil || !bytes.Equal(data, raw) {
		test.Fatalf("archive: %d %v", len(raw), err)
	}
	if _, err := seed.Blob("media/other", make([]byte, DataMost)); err != nil {
		test.Fatal(err)
	}
	if _, err := seed.Encode(); !errors.Is(err, ErrQuota) {
		test.Fatalf("aggregate limit: %v", err)
	}
}
