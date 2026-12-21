package wire

import (
	"strings"
	"testing"
)

func TestViewV18Wire(t *testing.T) {
	const raw = `{"model":{"show":true},"sections":[{"key":"form","columns":2,"collapsible":true,"collapsed":false,"items":[
		{"type":"field","key":"toggle","name":"enabled","kind":"toggle","label":"Show","bind":"show","span":"auto"},
		{"type":"row","key":"details","title":"Details","span":"full","visible":{"$expr":["get","show"]},
		 "action":{"id":"details","push":{"presentation":"sheet"}},
		 "actions":[{"title":"Copy","action":{"id":"copy","copy":{"text":"Example","label":"Copy","toast":"Copied","clear_after_seconds":5}}}]}
	]}]}`
	view, err := DecodeCheckedStreamViewJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	section := view.Sections[0]
	field, row := section.Items[0], section.Items[1]
	if section.Collapsible != SectionFoldFlagTrue || section.Collapsed != SectionFoldFlagFalse || field.Bind != "show" || field.Span != ComponentSpanAuto || row.Span != ComponentSpanFull || row.Action.Push.Presentation != PushPresentationSheet {
		t.Fatalf("wrong form: %+v", section)
	}
	copyAction := row.Actions[0].Action.Copy
	if copyAction.Text != "Example" || *copyAction.ClearAfterSeconds != 5 || copyAction.Label != "Copy" || copyAction.Toast != "Copied" {
		t.Fatalf("wrong copy payload: %+v", copyAction)
	}
	if err := CheckView(&view); err != nil {
		t.Fatal(err)
	}
}

func TestViewV18RejectsInvalidProps(t *testing.T) {
	const view = `{"sections":[{"key":"form","collapsible":true,"collapsed":true,"items":[
		{"type":"field","key":"field","kind":"text","bind":"name","name":"input","label":"Name","span":"auto"},
		{"type":"button","key":"copy","title":"Copy","action":{"id":"copy","copy":{"text":"Example","clear_after_seconds":300}}},
		{"type":"row","key":"row","title":"Details","action":{"id":"open","push":{"presentation":"page"}}}
	]}]}`
	if err := CheckViewJSON([]byte(view)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ from, to string }{
		{`"bind":"name"`, `"bind":""`},
		{`"bind":"name"`, `"bind":"` + strings.Repeat("x", 65) + `"`},
		{`"bind":"name"`, `"bind":"profile.constructor"`},
		{`"kind":"text"`, `"kind":"secret"`},
		{`"auto"`, `"wide"`},
		{`"collapsible":true`, `"collapsible":false`},
		{`"collapsible":true,"collapsed":true`, `"collapsed":false`},
		{`"page"`, `"modal"`},
		{`"Example"`, `""`},
		{`"Example"`, `"` + strings.Repeat("x", 4097) + `"`},
		{`300`, `4`}, {`300`, `301`}, {`300`, `5.5`},
		{`"copy":{`, `"set":{"name":1},"copy":{`},
		{`"copy":{`, `"push":{},"copy":{`},
		{`"copy":{`, `"submit":true,"copy":{`},
		{`"copy":{`, `"values":{"name":"input"},"copy":{`},
	} {
		raw := []byte(strings.Replace(view, test.from, test.to, 1))
		if CheckViewJSON(raw) == nil {
			t.Errorf("view accepted %.80s", test.to)
		}
		if _, err := DecodeCheckedStreamViewJSON(raw); err == nil {
			t.Errorf("stream accepted %.80s", test.to)
		}
	}
}
