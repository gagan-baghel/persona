package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPlanMenuTransitions(t *testing.T) {
	const unset, off, on = assistantwire.LabUnset, assistantwire.LabOff, assistantwire.LabOn
	for _, tc := range []struct {
		name                          string
		from, to                      assistantwire.LabChoice
		saved, effective, explanation bool
	}{
		{"unset to unset", unset, unset, false, false, false},
		{"unset to off", unset, off, true, false, true},
		{"unset to on", unset, on, true, true, true},
		{"off to unset", off, unset, true, false, true},
		{"off to off", off, off, false, false, false},
		{"off to on", off, on, true, true, false},
		{"on to unset", on, unset, true, true, true},
		{"on to off", on, off, true, true, false},
		{"on to on", on, on, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			intent := ResetMenu(&tc.from)
			if tc.to != unset {
				intent = SetMenu(tc.to == on, &tc.from)
			}
			plan, err := PlanMenu(tc.from, intent)
			if err != nil {
				t.Fatal(err)
			}
			c := plan.Changes()
			if c.SavedChanged() != tc.saved || c.EffectiveChanged() != tc.effective || c.ExplanationChanged() != tc.explanation {
				t.Fatalf("changes = %+v, want saved=%t effective=%t explanation=%t", c, tc.saved, tc.effective, tc.explanation)
			}
			labs := assistantwire.UILabs{MainContextMenu: tc.from, CodeProjects: on}
			plan.Apply(&labs)
			if labs != (assistantwire.UILabs{MainContextMenu: tc.to, CodeProjects: on}) {
				t.Fatalf("applied labs = %+v", labs)
			}
		})
	}
}

func TestPlanMenuPreconditions(t *testing.T) {
	unset := assistantwire.LabUnset
	for _, intent := range []MenuIntent{SetMenu(false, &unset), ResetMenu(&unset)} {
		if _, err := PlanMenu(assistantwire.LabOff, intent); !errors.Is(err, ErrLabsConflict) {
			t.Fatalf("expected unset over explicit off: %v", err)
		}
	}
	for _, intent := range []MenuIntent{SetMenu(true, nil), ResetMenu(nil)} {
		if _, err := PlanMenu(assistantwire.LabOff, intent); err != nil {
			t.Fatalf("unconditional edit: %v", err)
		}
	}
}

func TestMenuPatch(t *testing.T) {
	const off, on, unset = assistantwire.LabOff, assistantwire.LabOn, assistantwire.LabUnset
	for _, tc := range []struct {
		name, body string
		want       assistantwire.LabChoice
		reset      bool
		wantErr    error
	}{
		{"omitted", `{}`, off, false, nil},
		{"null alone", `{"main_context_menu":null}`, off, false, nil},
		{"stale expectation alone", `{"expected_ui_labs":{"main_context_menu":true}}`, off, false, nil},
		{"unrelated expectation", `{"main_context_menu":null,"expected_ui_labs":{"code_projects":false}}`, off, false, nil},
		{"set without expectation", `{"main_context_menu":true}`, on, false, nil},
		{"expect unset", `{"main_context_menu":false,"expected_ui_labs":{"main_context_menu":null}}`, off, false, ErrLabsConflict},
		{"reset", `{"main_context_menu":null,"expected_ui_labs":{"main_context_menu":false}}`, unset, true, nil},
		{"case insensitive field", `{"MAIN_CONTEXT_MENU":null,"expected_ui_labs":{"main_context_menu":false}}`, unset, true, nil},
		{"stale reset", `{"main_context_menu":null,"expected_ui_labs":{"main_context_menu":null}}`, off, true, ErrLabsConflict},
		{"stale menu rolls back earlier edit", `{"code_projects":true,"main_context_menu":true,"expected_ui_labs":{"main_context_menu":true}}`, off, false, ErrLabsConflict},
		{"later conflict rolls back menu", `{"main_context_menu":true,"hide_leader_view_bar":true,"expected_ui_labs":{"hide_leader_view_bar":false}}`, off, false, ErrLabsConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var patch struct {
				assistantwire.UILabs
				Expected map[string]*bool `json:"expected_ui_labs"`
			}
			raw := json.RawMessage(tc.body)
			if err := json.Unmarshal(raw, &patch); err != nil {
				t.Fatal(err)
			}
			resets := UILabResets(raw, patch.UILabs, patch.Expected)
			if resets["main_context_menu"] != tc.reset {
				t.Fatalf("resets = %v", resets)
			}
			current := assistantwire.UILabs{MainContextMenu: off}
			err := PatchUILabs(&current, patch.UILabs, patch.Expected, resets)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("patch error = %v, want %v", err, tc.wantErr)
			}
			if current != (assistantwire.UILabs{MainContextMenu: tc.want}) {
				t.Fatalf("after patch = %+v", current)
			}
		})
	}
}

func TestResolveMenuCatalog(t *testing.T) {
	type profile struct{ assistantwire.UILabs }
	var current profile
	read := func(context.Context) (profile, bool) { return current, true }
	prepare := func(c LabChange[profile]) (LabChange[profile], error) { return c, nil }
	catalog := NewLabCatalog(read, read, nil, prepare, nil)
	for _, lab := range catalog.UI(func(v *profile) *assistantwire.UILabs { return &v.UILabs }) {
		if lab.spec.Key != "labs.main_context_menu" {
			continue
		}
		for _, tc := range []struct {
			saved     assistantwire.LabChoice
			effective bool
			source    MenuSource
		}{
			{assistantwire.LabUnset, false, BuiltInDefault()},
			{assistantwire.LabOff, false, ExplicitChoice()},
			{assistantwire.LabOn, true, ExplicitChoice()},
		} {
			state := ResolveMenu(tc.saved)
			if state.Saved() != tc.saved || state.Effective() != tc.effective || state.Explanation() != tc.source {
				t.Fatalf("saved %v resolved to %v, %t, %+v", tc.saved, state.Saved(), state.Effective(), state.Explanation())
			}
			current.MainContextMenu = tc.saved
			want := fmt.Sprintf("Current: %t. Default: false. Tier: 1. Reversible: true.", state.Effective())
			got, err := lab.get(t.Context())
			if err != nil || got != want || lab.catalogValue(current) != want {
				t.Fatalf("saved %v: get = %q, %v, catalog = %q, want %q", tc.saved, got, err, lab.catalogValue(current), want)
			}
			change, err := lab.set(t.Context(), json.RawMessage("null"))
			if err != nil {
				t.Fatal(err)
			}
			before, after := change.Preview()
			_, unchanged := change.Unchanged()
			if before != strconv.FormatBool(tc.effective) || after != "false" || unchanged != (tc.saved == assistantwire.LabUnset) {
				t.Fatalf("saved %v: reset preview %s -> %s, unchanged=%t", tc.saved, before, after, unchanged)
			}
		}
		return
	}
	t.Fatal("missing menu entry")
}
