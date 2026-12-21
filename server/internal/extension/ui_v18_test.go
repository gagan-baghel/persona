package extension

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const formV18 = `{"model":{"show":true},"no_cache":true,"sections":[{"key":"form","columns":2,"collapsible":true,"collapsed":false,"items":[
	{"type":"field","key":"enabled","name":"enabled","kind":"toggle","label":"Show","value":"true","bind":"show","span":"auto"},
	{"type":"button","key":"copy","title":"Copy","action":{"id":"copy","copy":{"text":"Example","sensitive":true,"clear_after_seconds":30}}},
	{"type":"row","key":"row","title":"Details","value":"","span":"full","visible":{"$expr":["get","show"]},
	 "action":{"id":"open","push":{"state":"detail","presentation":"sheet"}},"actions":[
		{"title":"Copy","action":{"id":"copyRow","copy":{"text":"Example"}}},
		{"title":"Save","swipe":false,"action":{"id":"save","submit":true}}]}
]}]}`

func TestUIVersion18Fit(t *testing.T) {
	if UIVersion != 18 {
		t.Fatalf("UIVersion = %d, want 18", UIVersion)
	}
	slot, _ := Slot("nav_page")
	for version := 1; version <= UIVersion; version++ {
		view := decodeVersionedView(t, formV18)
		if _, err := Fit(&view, slot, version); err != nil {
			t.Fatalf("v%d: %v", version, err)
		}
		if version >= 18 {
			if !reflect.DeepEqual(view, decodeVersionedView(t, formV18)) {
				t.Fatalf("v%d changed the form: %+v", version, view)
			}
			continue
		}
		section := view.Sections[0]
		if !view.NoCache || !section.Collapsible.IsZero() || !section.Collapsed.IsZero() || len(section.Items) != 2 || (version >= 8 && section.Columns != 2) {
			t.Fatalf("v%d: unexpected section: %s", version, viewItemsJSON(t, view))
		}
		field, row := section.Items[0], section.Items[1]
		if field.Bind != "" || field.Span != "" || field.Name != "enabled" || field.Value != "true" || row.Title != "Details" || row.Span != "" {
			t.Fatalf("v%d: lost data or leaked layout: %s", version, viewItemsJSON(t, view))
		}
		if version >= 3 && (row.Action.Push.State != "detail" || row.Action.Push.Presentation != "") {
			t.Fatalf("v%d: unexpected push: %+v", version, row.Action.Push)
		}
		if version >= 6 && (len(row.Actions) != 1 || row.Actions[0].Action.ID != "save" || !row.Actions[0].Action.Submit) {
			t.Fatalf("v%d: wrong menu: %+v", version, row.Actions)
		}
	}
}

func TestUIVersion18InvalidBeforeFit(t *testing.T) {
	slot, _ := Slot("nav_page")
	for _, change := range [][2]string{
		{`"bind":"show"`, `"bind":"__proto__"`},
		{`"kind":"toggle","label":"Show","value":"true"`, `"kind":"secret","label":"Name"`},
		{`"span":"auto"`, `"span":"half"`},
		{`"collapsible":true,"collapsed":false`, `"collapsed":true`},
		{`"clear_after_seconds":30`, `"clear_after_seconds":0`},
		{`"id":"copy"`, `"id":"copy","submit":true`},
		{`"presentation":"sheet"`, `"presentation":"dialog"`},
	} {
		raw := strings.Replace(formV18, change[0], change[1], 1)
		for _, version := range []int{17, 18} {
			view := decodeVersionedView(t, raw)
			if _, err := Fit(&view, slot, version); err == nil {
				t.Errorf("v%d accepted %s", version, change[1])
			}
			if _, err := FitNative([]byte(raw), slot, version, i18n.En); err == nil {
				t.Errorf("native v%d accepted %s", version, change[1])
			}
		}
	}
}

func TestUIVersion18FitNative(t *testing.T) {
	slot, _ := Slot("nav_page")
	current, err := FitNative([]byte(formV18), slot, 18, i18n.En)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalOf(t, current) != canonicalOf(t, []byte(formV18)) {
		t.Fatalf("native form changed: %s", current)
	}
	older, err := FitNative([]byte(formV18), slot, 17, i18n.En)
	if err != nil {
		t.Fatal(err)
	}
	const expected = `{"no_cache":true,"sections":[{"key":"form","columns":2,"items":[
		{"type":"field","key":"enabled","name":"enabled","kind":"toggle","label":"Show","value":"true"},
		{"type":"row","key":"row","title":"Details","value":"","action":{"id":"open","push":{"state":"detail"}},
		 "actions":[{"title":"Save","swipe":false,"action":{"id":"save","submit":true}}]}
	]}]}`
	if canonicalOf(t, older) != canonicalOf(t, []byte(expected)) {
		t.Fatalf("legacy native form: %s", older)
	}
	if err := wire.ValidateJSON("UIStreamView", older); err != nil {
		t.Fatal(err)
	}
}

func TestUIVersion18NestedActions(t *testing.T) {
	slot, _ := Slot("nav_page")
	const raw = `{"sections":[{"link":{"title":"Copy","action":{"id":"link","copy":{"text":"A"}}},"items":[
		{"type":"control_bar","kind":"pills","bind":"choice","options":[{"label":"A","value":1},{"label":"B","value":2}]},
		{"type":"grid","tiles":[{"key":"tile","title":"Tile","action":{"id":"tile","copy":{"text":"A"}},"actions":[
			{"title":"Open","action":{"id":"open","push":{"presentation":"sheet"}}}]}]},
		{"type":"row","title":"Keep","action":{"id":"row","copy":{"text":"A"}}},
		{"type":"button","title":"Set","action":{"id":"set","set":{"choice":1}}}
	]}]}`
	view := decodeVersionedView(t, raw)
	if _, err := Fit(&view, slot, 17); err != nil {
		t.Fatal(err)
	}
	items := view.Sections[0].Items
	if view.Sections[0].Link != nil || items[0].Bind != "choice" || items[1].Tiles[0].Action != nil || items[2].Action != nil || items[3].Action.Set == nil {
		t.Fatal(viewItemsJSON(t, view))
	}
	actions := Actions(&view)
	if len(actions) != 2 || actions[0].Push.Presentation != "" || actions[1].ID != "set" {
		t.Fatal(viewItemsJSON(t, view))
	}
}

func TestUIVersion18ActionResults(t *testing.T) {
	slot, _ := Slot("nav_page")
	for _, version := range []int{4, 17, 18} {
		result := ActionResult{Push: &Push{State: "detail", Presentation: wire.PushPresentationSheet}, Items: decodeVersionedView(t, formV18).Sections[0].Items[1:2]}
		if err := FitResult(&result, slot, version); err != nil {
			t.Fatal(err)
		}
		if (result.Push.Presentation == "sheet") != (version >= 18) || result.Push.State != "detail" || len(result.Items) != 0 {
			t.Fatalf("v%d: expected refresh and fitted push: %+v", version, result)
		}
	}
	result := ActionResult{Push: &Push{Presentation: "popup"}}
	if err := FitResult(&result, slot, 17); err == nil {
		t.Fatal("invalid result push accepted")
	}
	view := decodeVersionedView(t, formV18)
	view.NoCache = false
	if _, err := Fit(&view, slot, 18); err != nil || !view.NoCache {
		t.Fatalf("sensitive copy remained cacheable: %v", err)
	}
	result = ActionResult{Items: view.Sections[0].Items[1:2]}
	result.Items[0].Action.Copy.Sensitive = false
	if err := FitResult(&result, slot, 18); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].Action.Copy == nil {
		t.Fatal("ordinary in-place copy lost")
	}
}
