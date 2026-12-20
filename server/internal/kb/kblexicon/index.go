package kblexicon

import "slices"

// Entity is one name-bearing knowledge-base entity used to build the joint index. Its fields are private so the
// leaf library does not add an exported-field record; NewEntity supplies the values.
type Entity struct {
	kind    string
	id      string
	name    string
	slug    string
	aliases []string
}

// NewEntity returns an index input.
func NewEntity(kind, id, name, slug string, aliases []string) Entity {
	return Entity{kind: kind, id: id, name: name, slug: slug, aliases: aliases}
}

// Candidate is a matching entity. Use Kind, ID and Name to read it.
type Candidate struct {
	kind string
	id   string
	name string
}

// Kind is the entity kind.
func (c Candidate) Kind() string { return c.kind }

// ID is the canonical entity ID.
func (c Candidate) ID() string { return c.id }

// Name is the display name at index time.
func (c Candidate) Name() string { return c.name }

// Index maps normalized names and lexicon equivalence classes to entities. A key may hold several kinds; results are
// sorted by kind, ID and display name rather than collapsing to one arbitrary entity.
type Index struct {
	byKey   map[string][]Candidate
	byClass map[int][]Candidate
	classOf map[string]int
}

// NewIndex builds a joint index over projects, topics and people.
func NewIndex(lex *Lexicon, entities []Entity) *Index {
	idx := &Index{
		byKey:   make(map[string][]Candidate),
		byClass: make(map[int][]Candidate),
		classOf: make(map[string]int),
	}
	if lex == nil {
		lex = Builtin()
	}
	for key, class := range lex.classByKey {
		idx.classOf[key] = class
	}
	for _, entity := range entities {
		if entity.kind == "" || entity.id == "" {
			continue
		}
		candidate := Candidate{kind: entity.kind, id: entity.id, name: entity.name}
		keys := []string{NormName(entity.name), NormName(entity.slug)}
		for _, alias := range entity.aliases {
			keys = append(keys, NormName(alias))
		}
		seenKeys := make(map[string]bool)
		seenClasses := make(map[int]bool)
		for _, key := range keys {
			if key == "" || seenKeys[key] {
				continue
			}
			seenKeys[key] = true
			idx.byKey[key] = appendDistinct(idx.byKey[key], candidate)
			if class, ok := lex.classByKey[key]; ok && !seenClasses[class] {
				seenClasses[class] = true
				idx.byClass[class] = appendDistinct(idx.byClass[class], candidate)
			}
		}
	}
	for key := range idx.byKey {
		sortCandidates(idx.byKey[key])
	}
	for class := range idx.byClass {
		sortCandidates(idx.byClass[class])
	}
	return idx
}

func appendDistinct(in []Candidate, candidate Candidate) []Candidate {
	for _, existing := range in {
		if existing == candidate {
			return in
		}
	}
	return append(in, candidate)
}

func sortCandidates(in []Candidate) {
	slices.SortFunc(in, func(a, b Candidate) int {
		if a.kind != b.kind {
			if a.kind < b.kind {
				return -1
			}
			return 1
		}
		if a.id != b.id {
			if a.id < b.id {
				return -1
			}
			return 1
		}
		if a.name < b.name {
			return -1
		}
		if a.name > b.name {
			return 1
		}
		return 0
	})
}

// Lookup returns direct name matches and, when the key belongs to an equivalence class, every entity reachable
// through that class. The returned slice is a copy and is safe for callers to sort.
func (idx *Index) Lookup(term string) []Candidate {
	if idx == nil {
		return nil
	}
	key := NormName(term)
	if key == "" {
		return nil
	}
	out := slices.Clone(idx.byKey[key])
	if class, ok := idx.classOf[key]; ok {
		out = append(out, idx.byClass[class]...)
	}
	if len(out) == 0 {
		return nil
	}
	sortCandidates(out)
	out = slices.Compact(out)
	return out
}
