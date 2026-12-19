package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
)

func TestConversationTagFilterSetting(t *testing.T) {
	t.Run("legacy store", func(t *testing.T) { checkFilterSetting(t, new(platformtest.MemStore)) })
	t.Run("PostgreSQL", func(t *testing.T) {
		database, _, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
		checkFilterSetting(t, repositorystore.New(database))
	})
}

// Check what the caller received, what another read of the route shows, and what survived in storage.
// An absent response field, JSON null (automatic) and [] (customized empty) are three different answers.
func checkFilterSetting(t *testing.T, st assistant.Store) {
	t.Helper()
	n := g.Inventory("server", g.Main, g.Other)
	s := manager(st, n, n.Fleet())
	check := func(source string, raw []byte, want []string) {
		t.Helper()
		var row struct {
			Filters json.RawMessage `json:"conversation_tag_filters"`
		}
		var got []string
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if err := json.Unmarshal(row.Filters, &got); err != nil || (got == nil) != (want == nil) || !slices.Equal(got, want) {
			t.Fatalf("%s: filters=%s, want %#v (err=%v)", source, row.Filters, want, err)
		}
	}
	row := func() g.Row {
		t.Helper()
		if rs, ok := st.(settings.RevisionStore); ok {
			return g.ReadRow(t, rs, settings.ProfileKey)
		}
		return g.Row{JSON: string(g.Read[json.RawMessage](t, st, settings.ProfileKey))}
	}
	put := func(role, body string, status int, want []string) {
		t.Helper()
		var before g.Row
		if status != http.StatusOK {
			before = row()
		}
		out := g.HTTP(t.Context(), s, role, http.MethodPut, g.Root, body)
		if out.Code != status {
			t.Fatalf("PUT: HTTP %d, want %d: %s", out.Code, status, out.Body)
		}
		saved := row()
		if status == http.StatusOK {
			check("PUT", out.Body.Bytes(), want)
		} else if saved != before {
			t.Fatalf("HTTP %d changed the saved profile", status)
		}
		check("storage", []byte(saved.JSON), want)
		get := new(g.Trace).Do(t, s, http.MethodGet, g.Root, "", http.StatusOK)
		check("GET", get.Body.Bytes(), want)
	}
	custom := []string{"planning", "trip", "not-currently-in-use"}
	put("full", `{"main_background_folded":true}`, http.StatusOK, nil)
	put("full", `{"conversation_tag_filters":[" planning ","trip","planning","not-currently-in-use"]}`, http.StatusOK, custom)
	put("full", `{"main_background_folded":false}`, http.StatusOK, custom)
	put("answer", `{"conversation_tag_filters":[]}`, http.StatusForbidden, custom)
	put("full", `{"conversation_tag_filters":[]}`, http.StatusOK, []string{})
	put("full", `{"conversation_tag_filters":null}`, http.StatusOK, nil)
	labels := []string{"kept", "bad id does not matter", "xx"}
	put("full", `{"conversation_tag_filters":["kept","bad id does not matter","xx"]}`, http.StatusOK, labels)
	put("full", `{"conversation_tag_filters":["replacement",`+strconv.Quote(strings.Repeat("好", convtags.TagMaxRunes+1))+`]}`, http.StatusBadRequest, labels)
}
