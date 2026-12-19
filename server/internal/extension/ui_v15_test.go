package extension

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const view15JSON = `{
  "model":{"show":false},
  "sections":[{"key":"results","visible":false,"items":[
    {"type":"graph","key":"route","visible":{"$expr":["get","show"]},
     "nodes":[{"id":"start","title":"Start"},{"id":"end","title":"End"}],
     "edges":[{"from":"start","to":"end","label":"Next","tone":"positive"}],
     "steps":[{"title":"Follow the route","nodes":["start","end"],"edges":[{"from":"start","to":"end"}]}]},
    {"type":"table","key":"stops","visible":true,"columns":[{"title":"Stop"}],
     "rows":[["Start"],["End"]],"sortable":true,
     "cell_styles":[{"row":0,"col":0,"badge":{"text":"First","tone":"positive"}}]}
  ]}]
}`

const view14JSON = `{
  "model":{"show":false},
  "sections":[{"key":"results","items":[
    {"type":"graph","key":"route","nodes":[{"id":"start","title":"Start"},{"id":"end","title":"End"}],
     "edges":[{"from":"start","to":"end"}]},
    {"type":"table","key":"stops","columns":[{"title":"Stop"}],"rows":[["Start"],["End"]]}
  ]}]
}`

func decodeVersionedView(t *testing.T, raw string) View {
	t.Helper()
	var v View
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestUIVersion15Fit(t *testing.T) {
	slot, _ := Slot("nav_page")
	for _, tt := range []struct {
		name    string
		version int
		want    string
	}{
		{"keeps v15", 15, view15JSON},
		{"downgrades to v14", 14, view14JSON},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := decodeVersionedView(t, view15JSON)
			if _, err := Fit(&v, slot, tt.version); err != nil {
				t.Fatal(err)
			}
			want := decodeVersionedView(t, tt.want)
			if !reflect.DeepEqual(v, want) {
				gotJSON, _ := json.Marshal(v)
				t.Fatalf("fit returned %s, want %s", gotJSON, tt.want)
			}
		})
	}
}

func TestDowngrade15Pages(t *testing.T) {
	root := decodeVersionedView(t, view15JSON)
	root.Pages = map[string]View{"detail": decodeVersionedView(t, view15JSON)}
	downgrade15(&root)

	want := decodeVersionedView(t, view14JSON)
	want.Pages = map[string]View{"detail": decodeVersionedView(t, view14JSON)}
	if !reflect.DeepEqual(root, want) {
		gotJSON, _ := json.Marshal(root)
		t.Fatalf("downgrade left or altered fields on the root or detail page: %s", gotJSON)
	}
}

func TestUIVersion15NativeStreamFitting(t *testing.T) {
	const raw = `{"sections":[{"key":"results","items":[
	  {"type":"graph","key":"route","nodes":[{"id":"start","title":"Start"},{"id":"end","title":"End"}],
	   "edges":[{"from":"start","to":"end","label":"Next","tone":"positive"}]}
	]}]}`
	slot, _ := Slot("nav_page")
	fitted, err := FitNative([]byte(raw), slot, UIVersion, i18n.En)
	if err != nil {
		t.Fatal(err)
	}
	v := decodeVersionedView(t, string(fitted))
	if len(v.Sections) != 1 || len(v.Sections[0].Items) != 2 {
		t.Fatalf("native stream lost graph content: %s", fitted)
	}
	for _, row := range v.Sections[0].Items {
		if row.Type != wire.ComponentRow || len(row.Edges) != 0 {
			t.Fatalf("native stream did not lower the graph to rows: %s", fitted)
		}
	}
}
