package supervisionpolicy

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
)

// A lead and the background supervisor follow Main chat's model setting, from a start authorized for either role on;
// the main conversation and any other conversation or start do not.
func TestFollowsSettingIsTheLeadsAndTheBackgroundSupervisors(t *testing.T) {
	f := newFake()
	f.leaders = map[string]bool{"lead": true}
	c := New(f)
	ctx := context.Background()
	for id, want := range map[string]bool{"lead": true, bg: true, main: false, "side": false} {
		if got := c.FollowsSetting(ctx, id); got != want {
			t.Errorf("FollowsSetting(%s) = %v, want %v", id, got, want)
		}
	}
	f.settings.main = bg // a background supervisor that is the main conversation follows main's own rules
	if c.FollowsSetting(ctx, bg) {
		t.Error("the main conversation follows the setting as the background supervisor")
	}
	starts := map[supervisionrole.Role]bool{supervisionrole.RoleLeader(): true, supervisionrole.RoleBackground(): true,
		supervisionrole.RoleMain(): false, supervisionrole.RoleSide(): false}
	for role, want := range starts {
		if got := c.FollowsSetting(context.WithValue(ctx, Startup{}, role), ""); got != want {
			t.Errorf("a start as %s: FollowsSetting = %v, want %v", word(role), got, want)
		}
	}
	if c.FollowsSetting(ctx, "") {
		t.Error("a start with no authorized role follows the setting")
	}
}
