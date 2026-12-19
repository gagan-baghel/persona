package spaceanchor

import (
	"errors"
	"strings"
	"testing"
)

func validCard() Card {
	return Card{ID: "card-1", Title: "Current goal", Goal: "Ship the increment",
		Payload: Payload{Projects: []string{"persona"}, Boundaries: []Boundary{{Text: "Keep the API additive", Source: "user"}}}}
}

func TestValidateFieldLimitsAndSources(t *testing.T) {
	bound := []string{"persona"}
	for _, tc := range []struct {
		name string
		edit func(*Card)
	}{
		{"title required", func(c *Card) { c.Title = "  " }},
		{"title bytes", func(c *Card) { c.Title = strings.Repeat("t", MaxTitleBytes+1) }},
		{"goal required", func(c *Card) { c.Goal = "" }},
		{"goal bytes", func(c *Card) { c.Goal = strings.Repeat("g", MaxGoalBytes+1) }},
		{"project count", func(c *Card) { c.Projects = []string{"a", "b", "c", "d", "e", "f"} }},
		{"project binding", func(c *Card) { c.Projects = []string{"other"} }},
		{"relation count", func(c *Card) {
			c.Relations = make([]Relation, MaxRelations+1)
			for i := range c.Relations {
				c.Relations[i] = Relation{From: "people/a", Kind: "owns", To: "projects/p"}
			}
		}},
		{"relation kind", func(c *Card) { c.Relations = []Relation{{From: "a", Kind: "likes", To: "b"}} }},
		{"relation endpoint", func(c *Card) { c.Relations = []Relation{{Kind: "owns", To: "b"}} }},
		{"relation self loop", func(c *Card) { c.Relations = []Relation{{From: "a", Kind: "depends_on", To: "a"}} }},
		{"boundary count", func(c *Card) {
			c.Boundaries = make([]Boundary, MaxBoundaries+1)
			for i := range c.Boundaries {
				c.Boundaries[i] = Boundary{Text: "b", Source: "user"}
			}
		}},
		{"boundary text", func(c *Card) { c.Boundaries[0].Text = strings.Repeat("b", MaxBoundaryBytes+1) }},
		{"boundary missing source", func(c *Card) { c.Boundaries[0].Source = "" }},
		{"boundary bad source", func(c *Card) { c.Boundaries[0].Source = "projects/persona#pinned" }},
		{"open count", func(c *Card) {
			c.Open = make([]OpenQuestion, MaxOpen+1)
			for i := range c.Open {
				c.Open[i].Text = "q"
			}
		}},
		{"open text", func(c *Card) { c.Open = []OpenQuestion{{Text: strings.Repeat("?", MaxOpenBytes+1)}} }},
		{"id", func(c *Card) { c.ID = "Bad ID" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := validCard()
			tc.edit(&c)
			if err := Validate(c, bound); !errors.Is(err, ErrInvalid) || errors.Is(err, ErrTooLarge) {
				t.Fatalf("Validate = %v, want ErrInvalid", err)
			}
		})
	}
	for _, source := range []string{"user", "decision/accepted:t1/promote/decision/1", "chats/oc_123", "todo/todo-1"} {
		c := validCard()
		c.Boundaries[0].Source = source
		if err := Validate(c, bound); err != nil {
			t.Fatalf("source %q: %v", source, err)
		}
	}
}

func TestValidateWholeCard2048BytesAnd413(t *testing.T) {
	c := validCard()
	c.Projects = nil
	c.Boundaries = nil
	c.Relations = []Relation{{From: "people/a", Kind: "owns", To: "projects/p"}}
	// Basis is not individually capped, so it can tune the canonical whole-card size to the exact boundary.
	n := 0
	for {
		c.Relations[0].Basis = strings.Repeat("x", n)
		size := c.ContentBytes()
		if size >= MaxCardBytes {
			if size != MaxCardBytes {
				t.Fatalf("size jumped past %d to %d", MaxCardBytes, size)
			}
			break
		}
		n++
		if n > MaxCardBytes {
			t.Fatal("did not reach card size cap")
		}
	}
	if err := Validate(c, nil); err != nil {
		t.Fatalf("exactly %d bytes must be accepted: %v", MaxCardBytes, err)
	}
	c.Relations[0].Basis += "x"
	if got := c.ContentBytes(); got != MaxCardBytes+1 {
		t.Fatalf("size = %d", got)
	}
	err := Validate(c, nil)
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrInvalid) {
		t.Fatalf("one byte over: %v, want ErrTooLarge and ErrInvalid", err)
	}
	if len(c.Relations[0].Basis) != n+1 {
		t.Fatal("validation mutated/truncated the oversized card")
	}
}

func TestValidSourcesAndSlugs(t *testing.T) {
	for _, slug := range []string{"qa", "space-1", "ab"} {
		if !ValidSpaceSlug(slug) {
			t.Errorf("ValidSpaceSlug(%q) = false", slug)
		}
	}
	for _, slug := range []string{"a", "1bad", "UPPER", "has_underscore", ""} {
		if ValidSpaceSlug(slug) {
			t.Errorf("ValidSpaceSlug(%q) = true", slug)
		}
	}
	if !ValidDerivedSource("projects/persona#pinned") {
		t.Fatal("derived pinned source rejected")
	}
	if ValidStoredSource("projects/persona#pinned") {
		t.Fatal("pinned source must not be writable")
	}
}
