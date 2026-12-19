package memoryapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/proto"
)

// applicabilityVectors is the shared JSON contract in
// schema/extension/testdata/memory_applicability_vectors.json. The extension
// side can load the same file; these tests execute every vector rather than a
// hand-picked subset.
type applicabilityVectors struct {
	Authority []struct {
		Kind    string `json:"kind"`
		Context string `json:"context"`
		ID      string `json:"id"`
	} `json:"authority"`
	Normalize []struct {
		ID   string `json:"id"`
		Want string `json:"want"`
	} `json:"normalize"`
	Sessions map[string]struct {
		Place []string `json:"place"`
		Main  bool     `json:"main"`
	} `json:"sessions"`
	Provenance []struct {
		Name    string                `json:"name"`
		Session string                `json:"session"`
		Places  []wire.MemoryPlaceRef `json:"places"`
		Empty   bool                  `json:"empty"`
	} `json:"provenance"`
	Coverage []struct {
		Name       string                `json:"name"`
		Session    string                `json:"session"`
		Mode       string                `json:"mode"`
		Places     []wire.MemoryPlaceRef `json:"places"`
		Excluded   []wire.MemoryPlaceRef `json:"excluded"`
		Reincluded []wire.MemoryPlaceRef `json:"reincluded"`
		Allow      bool                  `json:"allow"`
	} `json:"coverage"`
}

func loadApplicabilityVectors(t *testing.T) applicabilityVectors {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "schema", "extension", "testdata", "memory_applicability_vectors.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read shared vectors %s: %v", path, err)
	}
	var v applicabilityVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode shared vectors: %v", err)
	}
	return v
}

func vectorPlace(t *testing.T, v applicabilityVectors, name string) ([4]string, bool) {
	t.Helper()
	s, ok := v.Sessions[name]
	if !ok {
		t.Fatalf("unknown session %q", name)
	}
	if len(s.Place) != 4 {
		t.Fatalf("session %q place has %d levels, want 4", name, len(s.Place))
	}
	return CurrentPlace(s.Place[0], s.Place[1], s.Place[2], s.Place[3]), s.Main
}

func vectorWhere(t *testing.T, in wire.MemoryWhere) *proto.AssistantEntryWhere {
	t.Helper()
	out, reason := whereOfReason(&in)
	if reason != "" {
		t.Fatalf("vector place block is invalid (%s): %+v", reason, in)
	}
	return out
}

// The four authoritative coordinate levels and both task shapes are accepted
// opaque ids; task ids are bare conversation/todo ids, never source refs.
func TestSharedPlaceVectorsAuthority(t *testing.T) {
	v := loadApplicabilityVectors(t)
	seen := map[string]bool{}
	first := map[string]string{}
	for _, a := range v.Authority {
		if !placeIDOK(a.ID) {
			t.Errorf("authority id %q (%s) is not a valid place id", a.ID, a.Context)
		}
		if got := placeCoord(a.ID); got != a.ID {
			t.Errorf("authority id %q normalizes to %q", a.ID, got)
		}
		if a.Kind == "task" && strings.Contains(a.ID, "/") {
			t.Errorf("task coordinate %q must be a bare id", a.ID)
		}
		seen[a.Kind] = true
		if _, ok := first[a.Kind]; !ok {
			first[a.Kind] = a.ID
		}
	}
	for kind, want := range map[string]string{"system": "persona", "space": "qa-space", "project": "proj-alpha"} {
		if first[kind] != want {
			t.Errorf("%s authority coordinate = %q, want %q", kind, first[kind], want)
		}
	}
	for _, kind := range []string{"system", "space", "project", "task"} {
		if !seen[kind] {
			t.Errorf("authority vectors omit the %s level", kind)
		}
	}
}

func TestSharedPlaceVectorsNormalization(t *testing.T) {
	v := loadApplicabilityVectors(t)
	for _, tc := range v.Normalize {
		if got := placeCoord(tc.ID); got != tc.Want {
			t.Errorf("placeCoord(%q) = %q, want %q", tc.ID, got, tc.Want)
		}
		w := vectorWhere(t, wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "project", ID: wire.MemoryPlaceID(tc.ID)}}})
		if got := string(w.Places[0].ID); got != tc.Want {
			t.Errorf("boundary normalization of %q = %q, want %q", tc.ID, got, tc.Want)
		}
	}
}

func TestSharedPlaceVectorsProvenance(t *testing.T) {
	v := loadApplicabilityVectors(t)
	for _, tc := range v.Provenance {
		t.Run(tc.Name, func(t *testing.T) {
			place, main := vectorPlace(t, v, tc.Session)
			w := vectorWhere(t, wire.MemoryWhere{Mode: "unstated", Places: tc.Places})
			got := ProvenanceTail(w, place, main, "en")
			if (got == "") != tc.Empty {
				t.Fatalf("ProvenanceTail = %q, empty want %v", got, tc.Empty)
			}
		})
	}
}

func TestSharedPlaceVectorsCoverage(t *testing.T) {
	v := loadApplicabilityVectors(t)
	for _, tc := range v.Coverage {
		t.Run(tc.Name, func(t *testing.T) {
			place, main := vectorPlace(t, v, tc.Session)
			mode := tc.Mode
			if mode == "" {
				mode = "unstated"
			}
			w := vectorWhere(t, wire.MemoryWhere{Mode: mode, Places: tc.Places, Excluded: tc.Excluded, Reincluded: tc.Reincluded})
			if got := whereAllows(w, place, main); got != tc.Allow {
				t.Fatalf("whereAllows = %v, want %v (place=%v main=%v)", got, tc.Allow, place, main)
			}
		})
	}
}

// The schema's place-id regex must be RE2-compatible, allow leading/trailing
// ordinary spaces (the boundary trims them), and still require a non-space,
// non-control character. It is read from the schema itself so the published
// contract and the Go tests cannot drift.
func TestMemoryPlaceIDSchemaPatternRE2AndVectors(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "schema", "extension", "memory.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read memory schema: %v", err)
	}
	var doc struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode memory schema: %v", err)
	}
	var def struct {
		Pattern string `json:"pattern"`
	}
	if err := json.Unmarshal(doc.Defs["MemoryPlaceID"], &def); err != nil {
		t.Fatalf("decode MemoryPlaceID: %v", err)
	}
	re, err := regexp.Compile(def.Pattern)
	if err != nil {
		t.Fatalf("MemoryPlaceID pattern is not RE2-compatible: %v", err)
	}
	v := loadApplicabilityVectors(t)
	for _, tc := range v.Normalize {
		if !re.MatchString(tc.ID) {
			t.Errorf("schema pattern rejects normalization sample %q", tc.ID)
		}
	}
	for _, id := range []string{"", "   ", "bad\nid", "bad\tid", "bad\x00id", "bad\x7fid", "bad\u0085id"} {
		if re.MatchString(id) {
			t.Errorf("schema pattern accepts empty/whitespace/control id %q", id)
		}
	}
}
