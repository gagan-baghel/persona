package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFeatureFileArchiveIncluded(t *testing.T) {
	if !slices.Contains(Features, FeatureFileArchive) {
		t.Fatalf("Features does not contain %q", FeatureFileArchive)
	}
}

func TestArchiveStreamIDAndJSONOmitZero(t *testing.T) {
	var zeroID ArchiveStreamID
	if zeroID.Valid() || zeroID.String() != "" {
		t.Fatalf("zero ArchiveStreamID should be invalid and empty")
	}
	id := ArchiveStreamID("stream-42")
	if !id.Valid() || id.String() != "stream-42" {
		t.Fatalf("valid ArchiveStreamID mismatch: valid=%v str=%q", id.Valid(), id.String())
	}

	raw, err := json.Marshal(ArchiveEntry{Path: "a.txt", Name: "a.txt", Size: 12, SizeKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"mtime"`) {
		t.Fatalf("zero ModTime must be omitted on wire, got %s", raw)
	}

	ts := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	rawWithTime, err := json.Marshal(ArchiveEntry{Path: "a.txt", Name: "a.txt", Size: 12, SizeKnown: true, ModTime: ts})
	if err != nil {
		t.Fatal(err)
	}
	var decoded ArchiveEntry
	if err := json.Unmarshal(rawWithTime, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.ModTime.Equal(ts) {
		t.Fatalf("ModTime round-trip = %v, want %v", decoded.ModTime, ts)
	}

	chunkRaw, err := json.Marshal(ArchiveEntryChunk{Path: "/a.zip", Entry: "a.txt", Name: "a.txt", Mime: "text/plain", Revision: "rev", EOF: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(chunkRaw), `"modified"`) || strings.Contains(string(chunkRaw), `"stream_id"`) {
		t.Fatalf("zero Modified and empty StreamID must be omitted on wire, got %s", chunkRaw)
	}
}
