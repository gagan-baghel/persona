package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

// Organize chats reads group membership as GET /api/v1/assistant shows it (#33538): a chat already in a group is not a
// candidate, whether the rows come from the fleet's inventory or from the hub, whose rows carry no tags. With three
// chats, one of them grouped, two remain: fewer than organizing takes, so the answer is an empty proposal over two
// chats and no model call (a third candidate would go to the model, which here fails: 502).
func TestOrganizeReadsCurrentGroupMembership(t *testing.T) {
	ids := []string{"conv-c-0003", "conv-d-0004", "conv-e-0005"}
	for _, fleet := range []bool{true, false} {
		t.Run(map[bool]string{true: "fleet", false: "hub"}[fleet], func(t *testing.T) {
			st := new(g.Store)
			n := g.Inventory("mac", append([]string{g.Main}, ids...)...)
			for i := range n.Rows {
				n.Rows[i].UpdatedAt = time.Now().UTC()
			}
			g.Put(t, st, settings.ProfileKey, assistant.Settings{MachineID: "mac", Main: g.Main, ConversationGroups: []w.ConversationGroup{{Tag: "trip", Color: "pink"}}})
			devs := assistant.Devices(nil)
			if fleet {
				devs = n.Fleet()
			}
			s := manager(st, n, devs)
			new(g.Trace).Edit(t, s, http.MethodPut, g.Root+"/conversations/"+ids[0]+"/tags", `{"tags":["trip"]}`, 200, true)
			if tags := view(t, s, "").row(t, ids[0]).Tags; tags == nil || !slices.Equal(*tags, []string{"trip"}) {
				t.Fatalf("the view does not show %s in trip: %v", ids[0], tags)
			}
			out := new(g.Trace).Do(t, s, http.MethodPost, g.Root+"/conversations/organize", `{"hours":6}`, http.StatusOK)
			var p w.ConversationOrganizeProposal
			if err := json.Unmarshal(out.Body.Bytes(), &p); err != nil || p.Considered != 2 || len(p.Groups) != 0 {
				t.Fatalf("organize: %s %v", out.Body, err)
			}
		})
	}
}
