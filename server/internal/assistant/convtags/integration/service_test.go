package integration_test

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db/dbtest"

	_ "github.com/nwverse/persona/server/internal/modules/all" // link the same task-workspace routes as the manager
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Main(func() int { return dbtest.Main(m) })) }

func manager(st assistant.Store, n *g.Node, devs assistant.Devices) *assistant.Service {
	s := assistant.New(assistant.Options{Store: func() assistant.Store { return st }, Hub: g.ObservedHub{Hub: n}, Devices: devs})
	if devs != nil {
		raw, err := json.Marshal(w.DeviceSessions{MachineID: n.Machine, Sessions: n.Rows})
		if err != nil {
			panic(err)
		}
		s.NodeEvent(n.Machine, "sessions.changed", raw)
	}
	return s
}
func mac(t *testing.T, st assistant.Store, profile assistant.Settings) *assistant.Service {
	t.Helper()
	profile.MachineID, profile.Main = "mac", g.Main
	g.Put(t, st, settings.ProfileKey, profile)
	n := g.Inventory("mac", g.Main, g.Other)
	return manager(st, n, n.Fleet())
}
func atomicManager(t *testing.T, st assistant.Store) *assistant.Service {
	t.Helper()
	s := mac(t, st, assistant.Settings{ConversationGroups: []w.ConversationGroup{{Tag: "planning", Color: "blue"}}, ConversationTagFilters: []string{"planning", "trip"}})
	for id, tags := range map[string]string{g.Main: `["planning","misc"]`, g.Other: `["planning","keep"]`} {
		new(g.Trace).Edit(t, s, http.MethodPut, g.Root+"/conversations/"+id+"/tags", `{"tags":`+tags+`}`, 200, true)
	}
	return s
}
func view(t *testing.T, s *assistant.Service, query string) wView {
	t.Helper()
	out := new(g.Trace).Do(t, s, http.MethodGet, g.Root+query, "", 200)
	var v wView
	if err := json.Unmarshal(out.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type wView struct {
	Manager       string                `json:"manager"`
	Conditional   *bool                 `json:"conversation_groups_conditional"`
	Conversations []proto.Session       `json:"conversations"`
	Groups        []w.ConversationGroup `json:"conversation_groups"`
}

func (v wView) row(t *testing.T, id string) proto.Session {
	t.Helper()
	for _, s := range v.Conversations {
		if s.SessionID == id {
			return s
		}
	}
	t.Fatalf("missing conversation %q in %v", id, v.Conversations)
	return proto.Session{}
}
func book(t *testing.T, st assistant.Store) convtags.Records {
	t.Helper()
	return g.Read[convtags.Records](t, st, convtags.BookKey)
}
func profile(t *testing.T, st assistant.Store) assistant.Settings {
	t.Helper()
	return g.Read[assistant.Settings](t, st, settings.ProfileKey)
}
