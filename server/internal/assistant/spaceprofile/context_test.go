package spaceprofile_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
)

func TestSpaceProfilePolicy(t *testing.T) {
	r := spaceprofileadapt.Record{Slug: "team", Projects: []string{"one", "two", "one"}, SupervisionPolicy: "routine"}
	got, err := spaceprofileadapt.Context(r, "lead")
	if err != nil || got.Domain != "work" || got.ContextMode != "track" || got.SupervisionPolicy != "space_lead" || !slices.Equal(got.Projects, []string{"one", "two"}) {
		t.Fatal(got, err)
	}
	r.Domain = "health"
	r.ContextMode = "none"
	got, err = spaceprofileadapt.Context(r, "")
	if err != nil || got.Domain != "health" || got.ContextMode != "none" || got.SupervisionPolicy != "routine" {
		t.Fatal(got, err)
	}
	r.Domain = "unknown"
	if _, err := spaceprofileadapt.Context(r, ""); err == nil {
		t.Fatal("invalid domain")
	}
}
