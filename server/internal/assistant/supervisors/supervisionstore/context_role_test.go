package supervisionstore_test

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestSpaceContextRole(t *testing.T) {
	d := supervisionstore.Open(nil, "example-main", "", nil).Shared(new(supervisionstore.Cache), nil, func(_ context.Context, add func(string, string, string)) {
		add("example-space", "example-lead", "Example supervisor")
		add("other-space", "other-lead", "Other supervisor")
	}, nil)
	for _, tc := range []struct{ slug, session, role, id, title string }{
		{"unassigned", "example-member", prompts.SpaceRoleMember, "", ""},
		{"example-space", "example-lead", prompts.SpaceRoleSupervisor, "", ""},
		{"example-space", "example-member", prompts.SpaceRoleMember, "example-lead", "Example supervisor"},
		{"example-space", "", prompts.SpaceRoleMember, "example-lead", "Example supervisor"},
		{"example-space", "other-lead", prompts.SpaceRoleMember, "example-lead", "Example supervisor"},
	} {
		role, id, title := d.SpaceContextRole(t.Context(), tc.slug, tc.session)
		if role != tc.role || id != tc.id || title != tc.title {
			t.Errorf("SpaceContextRole(%q,%q) = (%q,%q,%q), want (%q,%q,%q)", tc.slug, tc.session, role, id, title, tc.role, tc.id, tc.title)
		}
	}
}
