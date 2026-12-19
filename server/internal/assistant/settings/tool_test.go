package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/settingscatalog"
)

type catalogHost struct {
	*platformtest.FakeBase
	own, ext  []assistantwire.Setting
	extFilter assistantwire.SettingsFilter
	extErr    error
}

func (h *catalogHost) ManagerSettings(context.Context) iter.Seq[assistantwire.Setting] {
	return slices.Values(h.own)
}

func (h *catalogHost) ListExtensionSettings(_ context.Context, f assistantwire.SettingsFilter) (assistantwire.SettingsCatalog, error) {
	h.extFilter = f
	return settingscatalog.Filter(f, slices.Values(h.ext)), h.extErr
}

func (*catalogHost) RunHubSetting(context.Context, assistantwire.ToolCall) proto.ToolResult {
	return proto.TextResult("hub action", false)
}

func (*catalogHost) AskSetting(context.Context, proto.Interaction) (proto.Resolution, error) {
	return proto.Resolution{}, errors.New("unexpected approval")
}

func runList(t *testing.T, h toolHost, args string) proto.ToolResult {
	t.Helper()
	return Tool(t.Context(), h, assistantwire.ToolCall{Name: ToolName, Arguments: json.RawMessage(args)}, "list", func() (proto.ToolResult, bool) {
		t.Fatal("a list entered the write dispatcher")
		return proto.ToolResult{}, false
	})
}

func TestSettingsListFiltersAndIsolatesOwners(t *testing.T) {
	h := &catalogHost{FakeBase: platformtest.NewBase(t), own: []assistantwire.Setting{
		{Key: "assistant.notes", Title: "About me", About: "the owner's notes", Category: "future-category"},
		{Key: "assistant.timezone", Title: "Timezone", Category: "future-category"},
	}, ext: []assistantwire.Setting{
		{Key: "extension.example", About: "example extension with notes", Category: "future-category"},
		{Key: "extension.unrelated", About: "notes in a different category"},
	}}
	h.SetHello(assistantwire.Hello{Locale: string(i18n.En)})
	f := assistantwire.SettingsFilter{Category: " FUTURE-category ", Query: "NOTE"}
	hubErr := errors.New("hub connection closed")
	h.HandleAppCalls(func(_ context.Context, app, method string, p any) (any, error) {
		if app != assistantwire.AppSettings || method != assistantwire.SettingsListFiltered || p != f {
			t.Fatalf("filtered hub request = %s %s %+v", app, method, p)
		}
		// The hub's own settings as they are: the manager matches them (#23437).
		return assistantwire.SettingsCatalog{Settings: []assistantwire.Setting{
			{Key: "hub.notes", Category: "future-category"},
			{Key: "hub.unrelated", About: "notes in a different category"},
		}}, hubErr
	})
	list := func() string {
		res := runList(t, h, `{"category":" FUTURE-category ","query":"NOTE"}`)
		if res.IsError || h.extFilter != f {
			t.Fatalf("filtered output = %+v; extension filter = %+v", res, h.extFilter)
		}
		return res.Content[0].Text
	}
	partial := list()
	if !strings.Contains(partial, "assistant.notes") || !strings.Contains(partial, "extension.example") ||
		!strings.Contains(partial, "Hub settings are unavailable") || strings.Contains(partial, "assistant.timezone") ||
		strings.Contains(partial, "extension.unrelated") || strings.Contains(partial, "hub connection closed") {
		t.Fatal(partial)
	}
	hubErr, h.extErr = nil, errors.New("extension catalog unavailable")
	partial = list()
	if !strings.Contains(partial, "assistant.notes") || !strings.Contains(partial, "hub.notes") ||
		!strings.Contains(partial, "Extension settings are unavailable") || strings.Contains(partial, "extension.example") ||
		strings.Contains(partial, "hub.unrelated") {
		t.Fatal(partial)
	}
	t.Log("filtered requests reached each owner; either owner can fail independently")
	if res := runList(t, h, `{"category":42}`); !res.IsError {
		t.Fatalf("the list accepted a non-string category: %+v", res)
	}
}

func TestSettingsListBoundedCatalog(t *testing.T) {
	h := &catalogHost{FakeBase: platformtest.NewBase(t)}
	h.SetHello(assistantwire.Hello{Locale: string(i18n.En)})
	const lastMatch = "the phrase near the end"
	for i := range 100 {
		h.own = append(h.own, assistantwire.Setting{Key: fmt.Sprintf("assistant.entry_%03d", i),
			Title: strings.Repeat("設定", 120), About: strings.Repeat("説明", 300) + lastMatch, Value: strings.Repeat("入力", 160)})
	}
	h.HandleAppCalls(func(context.Context, string, string, any) (any, error) {
		return assistantwire.SettingsCatalog{}, nil
	})
	run := runList(t, h, `{"query":"THE PHRASE NEAR THE END"}`)
	result := run.Content[0].Text
	if run.IsError || !strings.Contains(result, "assistant.entry_000") || !strings.Contains(result, "Some results were omitted") ||
		len(result) > maxListBytes || strings.Count(result, "\n- ") > settingscatalog.MaxEntries || !utf8.ValidString(result) {
		t.Fatalf("bounded list = %d bytes, error=%t, rows=%d", len(result), run.IsError, strings.Count(result, "\n- "))
	}
	t.Logf("100 matching entries with long UTF-8 metadata: %d rows, %d bytes (cap %d)", strings.Count(result, "\n- "), len(result), maxListBytes)
}

func TestCheckSettingLocation(t *testing.T) {
	activeLead := func(targetID string) bool { return targetID == "lead-a" }
	aliasSame := func(a, b string) bool {
		if a == "server-alias" {
			a = "server"
		}
		if b == "server-alias" {
			b = "server"
		}
		return a == b
	}
	alwaysSame := func(string, string) bool { return true }
	for _, tc := range []struct {
		name      string
		action    string
		key       string
		machine   string
		session   string
		same      func(string, string) bool
		leadCheck func(string) bool
		wantErr   string
	}{
		{name: "read allowed anywhere", action: "get", key: "direction.lead-a.prompt", machine: "box", session: "side", leadCheck: activeLead},
		{name: "main edits any direction prompt", action: "set", key: "direction.lead-b.prompt", machine: "server", session: "main", leadCheck: activeLead},
		{name: "main wrong machine refused on direction prompt", action: "set", key: "direction.lead-b.prompt", machine: "box", session: "main", leadCheck: activeLead, wantErr: "own active lead"},
		{name: "main alias allowed on direction prompt", action: "set", key: "direction.lead-b.prompt", machine: "server-alias", session: "main", same: aliasSame, leadCheck: activeLead},
		{name: "empty machine refused even if sameMachine returns true", action: "set", key: "direction.lead-b.prompt", machine: "", session: "main", same: alwaysSame, leadCheck: activeLead, wantErr: "own active lead"},
		{name: "active lead edits own prompt", action: "set", key: "direction.lead-a.prompt", machine: "server", session: "lead-a", leadCheck: activeLead},
		{name: "active lead refused on other direction prompt", action: "set", key: "direction.lead-b.prompt", machine: "server", session: "lead-a", leadCheck: activeLead, wantErr: "own active lead"},
		{name: "inactive lead refused on own prompt", action: "set", key: "direction.lead-b.prompt", machine: "server", session: "lead-b", leadCheck: activeLead, wantErr: "own active lead"},
		{name: "side chat refused on direction prompt", action: "set", key: "direction.lead-a.prompt", machine: "server", session: "side", leadCheck: activeLead, wantErr: "own active lead"},
		{name: "empty session refused on direction prompt", action: "set", key: "direction.lead-a.prompt", machine: "server", session: "", leadCheck: activeLead, wantErr: "own active lead"},
		{name: "lead refused on standing authorizations", action: "set", key: "assistant.standing_authorizations", machine: "server", session: "lead-a", leadCheck: activeLead, wantErr: "only the main conversation"},
		{name: "main wrong machine refused on standing authorizations", action: "set", key: "assistant.standing_authorizations", machine: "box", session: "main", leadCheck: activeLead, wantErr: "only the main conversation"},
		{name: "main alias allowed on standing authorizations", action: "set", key: "assistant.standing_authorizations", machine: "server-alias", session: "main", same: aliasSame, leadCheck: activeLead},
		{name: "main allowed on standing authorizations", action: "set", key: "assistant.standing_authorizations", machine: "server", session: "main", leadCheck: activeLead},
		{name: "lead refused on agent communication", action: "set", key: "assistant.agent_communication", machine: "server", session: "lead-a", leadCheck: activeLead, wantErr: "only the main conversation"},
		{name: "lead refused on own auto review policy", action: "set", key: "direction.lead-a.auto_review_policy", machine: "server", session: "lead-a", leadCheck: activeLead, wantErr: "only the main conversation"},
		{name: "main wrong machine refused on auto review policy", action: "set", key: "direction.lead-a.auto_review_policy", machine: "box", session: "main", leadCheck: activeLead, wantErr: "only the main conversation"},
		{name: "main alias allowed on auto review policy", action: "set", key: "direction.lead-a.auto_review_policy", machine: "server-alias", session: "main", same: aliasSame, leadCheck: activeLead},
		{name: "main allowed on auto review policy", action: "set", key: "direction.lead-a.auto_review_policy", machine: "server", session: "main", leadCheck: activeLead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckSettingLocation(tc.action, tc.key, tc.machine, tc.session, "main", "server", tc.same, tc.leadCheck)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
