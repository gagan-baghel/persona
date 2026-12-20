package kblexicon

import (
	"slices"
	"testing"
)

func TestJointIndexKeepsKindsAndEquivalentNames(t *testing.T) {
	lex := buildTestFile(fileWire{Equivalents: [][]string{{"阿尔法", "alpha", "ALP"}}})
	idx := NewIndex(lex, []Entity{
		NewEntity("topic", "alpha-topic", "Alpha topics", "alpha-topic", []string{"alpha", "话题别名"}),
		NewEntity("person", "person-1", "ALP", "", nil),
		NewEntity("project", "alpha-project", "Alpha", "alpha-project", []string{"阿尔法项目"}),
		NewEntity("project", "other", "Other", "other", nil),
	})
	got := idx.Lookup("阿尔法")
	refs := make([]string, len(got))
	for i, candidate := range got {
		refs[i] = candidate.Kind() + "/" + candidate.ID()
	}
	want := []string{"person/person-1", "project/alpha-project", "topic/alpha-topic"}
	if !slices.Equal(refs, want) {
		t.Fatalf("Lookup refs = %v, want %v (candidates=%+v)", refs, want, got)
	}
	if same := idx.Lookup("alpha-project"); len(same) != 1 || same[0].ID() != "alpha-project" {
		t.Fatalf("slug lookup = %+v", same)
	}
	if got := idx.Lookup("missing"); len(got) != 0 {
		t.Fatalf("missing lookup = %+v", got)
	}
}
