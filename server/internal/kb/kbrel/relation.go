// Package kbrel contains the pure validation, visibility, ordering and bounded traversal rules for knowledge-graph
// relations. It depends only on the wire contract and the standard library so the knowledge store and assistant tools
// can share them without an import cycle.
//
//persona:layer library
package kbrel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/internal/kbwire"
)

const (
	MaxBasisBytes     = 160
	MaxEdgesPerFrom   = 64
	MaxEdgesTotal     = 20000
	DefaultFirstHop   = 40
	DefaultPerNode    = 8
	DefaultGraphEdges = 100
	LedgerVersion     = 1
)

var (
	validEntityKinds = map[string]bool{"people": true, "projects": true, "topics": true}
	validOrigins     = map[string]bool{kbwire.RelationOriginHuman: true, kbwire.RelationOriginAgent: true}
)

// SplitRef splits people/id, projects/id or topics/id.
func SplitRef(ref string) (kind, id string, ok bool) {
	kind, id, ok = strings.Cut(ref, "/")
	if !ok || !validEntityKinds[kind] || id == "" || strings.Contains(id, "/") {
		return "", "", false
	}
	if ref != strings.TrimSpace(ref) || strings.ContainsAny(id, "\\\x00\r\n") {
		return "", "", false
	}
	return kind, id, true
}

// Ref builds a canonical entity reference.
func Ref(kind, id string) string { return kind + "/" + id }

// ValidRef reports whether ref has one supported entity kind and a nonempty id.
func ValidRef(ref string) bool {
	_, _, ok := SplitRef(ref)
	return ok
}

// Normalize validates an edge and canonicalizes symmetric overlap ordering.
func Normalize(r kbwire.Relation) (kbwire.Relation, error) {
	r.From = strings.TrimSpace(r.From)
	r.Kind = strings.TrimSpace(r.Kind)
	r.To = strings.TrimSpace(r.To)
	r.Origin = strings.TrimSpace(r.Origin)
	if _, _, ok := SplitRef(r.From); !ok {
		return r, fmt.Errorf("invalid relation source %q", r.From)
	}
	fromKind, _, _ := SplitRef(r.From)
	toKind, _, ok := SplitRef(r.To)
	if !ok {
		return r, fmt.Errorf("invalid relation target %q", r.To)
	}
	if r.From == r.To {
		return r, errors.New("relation endpoints must differ")
	}
	valid := false
	switch r.Kind {
	case kbwire.RelationOwns:
		valid = fromKind == "people" && (toKind == "projects" || toKind == "topics")
	case kbwire.RelationReportsTo:
		valid = fromKind == "people" && toKind == "people"
	case kbwire.RelationDependsOn:
		valid = fromKind == "projects" && (toKind == "projects" || toKind == "topics")
	case kbwire.RelationConsumesFrom:
		valid = fromKind == "projects" && toKind == "projects"
	case kbwire.RelationOverlapsWith:
		valid = (fromKind == "projects" && toKind == "projects") || (fromKind == "topics" && toKind == "topics")
	case kbwire.RelationDecidesFor:
		valid = fromKind == "people" && (toKind == "projects" || toKind == "topics")
	default:
		return r, fmt.Errorf("unknown relation kind %q", r.Kind)
	}
	if !valid {
		return r, fmt.Errorf("invalid relation endpoints: %s %s %s", r.From, r.Kind, r.To)
	}
	if !validOrigins[r.Origin] {
		return r, fmt.Errorf("invalid relation origin %q", r.Origin)
	}
	if len(r.Basis) > MaxBasisBytes {
		return r, fmt.Errorf("relation basis exceeds %d bytes", MaxBasisBytes)
	}
	if strings.ContainsAny(r.Basis, "\r\n") {
		return r, errors.New("relation basis must be one line")
	}
	if r.Kind == kbwire.RelationOverlapsWith && r.From > r.To {
		r.From, r.To = r.To, r.From
	}
	if !r.At.IsZero() {
		r.At = r.At.UTC()
	}
	return r, nil
}

// MustNormalize is Normalize for already-valid fixtures and internal constants.
func MustNormalize(r kbwire.Relation) kbwire.Relation {
	out, err := Normalize(r)
	if err != nil {
		panic(err)
	}
	return out
}

func originRank(origin string) int {
	if origin == kbwire.RelationOriginHuman {
		return 0
	}
	return 1
}

// Less defines human-first, weight-descending, newest-first and reference-lexicographic order.
func Less(a, b kbwire.Relation) bool {
	if ao, bo := originRank(a.Origin), originRank(b.Origin); ao != bo {
		return ao < bo
	}
	if a.Weight != b.Weight {
		return a.Weight > b.Weight
	}
	if !a.At.Equal(b.At) {
		return a.At.After(b.At)
	}
	if a.From != b.From {
		return a.From < b.From
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.To < b.To
}

// Sort returns a sorted copy of edges.
func Sort(edges []kbwire.Relation) []kbwire.Relation {
	out := append([]kbwire.Relation(nil), edges...)
	sort.Slice(out, func(i, j int) bool { return Less(out[i], out[j]) })
	return out
}

type ledger struct {
	Version   int               `json:"version"`
	Relations []kbwire.Relation `json:"relations"`
}

// Encode writes the versioned relation ledger.
func Encode(edges []kbwire.Relation) ([]byte, error) {
	for i := range edges {
		r, err := Normalize(edges[i])
		if err != nil {
			return nil, err
		}
		edges[i] = r
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	if err := enc.Encode(ledger{Version: LedgerVersion, Relations: Sort(edges)}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Decode reads and validates a versioned relation ledger.
func Decode(raw []byte) ([]kbwire.Relation, error) {
	edges, _, err := decode(raw, false)
	return edges, err
}

// DecodeRecover keeps valid edges and reports how many invalid entries or duplicates were skipped. It is used by
// deletion and forgetting paths, where one bad historical entry must not block privacy cleanup.
func DecodeRecover(raw []byte) (edges []kbwire.Relation, skipped int, err error) {
	return decode(raw, true)
}

type decodeIdentity struct {
	kbwire.RelationKey
	Space string
}

func decode(raw []byte, recover bool) ([]kbwire.Relation, int, error) {
	var l ledger
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, 0, err
	}
	if l.Version != LedgerVersion {
		return nil, 0, fmt.Errorf("unsupported relation ledger version %d", l.Version)
	}
	out := make([]kbwire.Relation, 0, len(l.Relations))
	seen := map[decodeIdentity]bool{}
	skipped := 0
	for _, r := range l.Relations {
		n, err := Normalize(r)
		if err == nil {
			id := decodeIdentity{RelationKey: n.Key(), Space: n.Space}
			if seen[id] {
				err = errors.New("duplicate relation")
			} else {
				seen[id] = true
			}
		}
		if err != nil {
			if !recover {
				return nil, skipped, err
			}
			skipped++
			continue
		}
		out = append(out, n)
	}
	return Sort(out), skipped, nil
}

// IsHuman reports whether an edge has human priority.
func IsHuman(r kbwire.Relation) bool { return r.Origin == kbwire.RelationOriginHuman }

// OldestAgentLess orders eviction candidates: lowest weight, oldest, then reverse reference order for deterministic
// tie-breaking. Human edges are never candidates.
func OldestAgentLess(a, b kbwire.Relation) bool {
	if a.Weight != b.Weight {
		return a.Weight < b.Weight
	}
	if !a.At.Equal(b.At) {
		return a.At.Before(b.At)
	}
	if a.From != b.From {
		return a.From > b.From
	}
	if a.Kind != b.Kind {
		return a.Kind > b.Kind
	}
	return a.To > b.To
}
