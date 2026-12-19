package wire

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseContextViewDisplayComponents(t *testing.T) {
	items := []string{
		`{"type":"text","text":"Both options meet the target."}`,
		`{"type":"metric","label":"Latency","value":"12 ms"}`,
		`{"type":"progress","label":"Verification","ratio":0.75}`,
		`{"type":"row","title":"Batch B","subtitle":"Ready"}`,
		`{"type":"chart","kind":"bar","series":[{"points":[{"label":"Batch B","value":12}]}]}`,
		`{"type":"stat_grid","stats":[{"label":"Completed","value":"9 of 12"}]}`,
		`{"type":"markdown","text":"- Batch B finishes first."}`,
		`{"type":"table","columns":[{"title":"Batch"},{"title":"Latency"}],"rows":[["B","12 ms"]]}`,
		`{"type":"empty","title":"No exceptions"}`,
		`{"type":"loading","title":"Checking the last result"}`,
		`{"type":"header","title":"Results","facts":[{"label":"Sample","value":"Trial run"}]}`,
		`{"type":"breadcrumb","crumbs":[{"title":"Report"},{"title":"Results"}]}`,
		`{"type":"code","text":"latency = total / count"}`,
		`{"type":"image","src":{"url":"https://example.com/report.png"},"alt":"Verification diagram"}`,
		`{"type":"grid","tiles":[{"title":"Batch B","value":"12 ms"}]}`,
		`{"type":"carousel","tiles":[{"title":"Batch B","value":"Ready"}]}`,
		`{"type":"graph","visible":true,"nodes":[{"id":"queue","title":"Queue"},{"id":"check","title":"Check"}],"edges":[{"from":"queue","to":"check","label":"Send","tone":"positive"}],"steps":[{"title":"Send for review","nodes":["queue","check"],"edges":[{"from":"queue","to":"check"}]}]}`,
		`{"type":"table","sortable":true,"columns":[{"title":"Batch"}],"rows":[["B"]],"cell_styles":[{"row":0,"col":0,"tone":"positive","badge":{"text":"Ready"}}]}`,
		`{"type":"cell_strip","cells":[{"label":"Batch B","value":"Ready"}]}`,
		`{"type":"matrix_grid","columns":1,"col_labels":["Latency"],"cells":[{"label":"Batch B","value":"12 ms"}]}`,
		`{"type":"diagram","alt":"Verification label","view_box":[0,0,10,10],"nodes":[{"kind":"text","x":1,"y":2,"text":"Verified"}]}`,
		`{"type":"formula","terms":[{"kind":"symbol","text":"x"},{"kind":"op","text":"="},{"kind":"value","text":"12"}]}`,
	}
	want := `{"title":"Pilot results", "fallback":"Batch B was faster at 12 ms.", "sections":[{"items":[` +
		strings.Join(items, ",") + `]}]}`
	view, raw, err := ParseContextView(json.RawMessage(" \n" + want + "\t "))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want || view.Title != "Pilot results" || len(view.Sections[0].Items) != len(items) {
		t.Fatalf("trimmed context or parsed display components differed")
	}
	if err := CheckContextView(view); err != nil {
		t.Fatal(err)
	}
}

func TestParseContextViewLimits(t *testing.T) {
	base := `{"fallback":"Summary","sections":[]}`
	atLimit := base + strings.Repeat(" ", ContextViewMost-len(base))
	if _, raw, err := ParseContextView(json.RawMessage(atLimit)); err != nil || string(raw) != base {
		t.Fatalf("at 32 KiB: got (%q, %v)", raw, err)
	}
	atFallbackLimit := `{"fallback":"` + strings.Repeat("é", StringMost) + `","sections":[]}`
	if _, _, err := ParseContextView(json.RawMessage(atFallbackLimit)); err != nil {
		t.Fatalf("at 2000 Unicode characters: %v", err)
	}
	for name, raw := range map[string]string{
		"absent":              "",
		"whitespace":          " \t",
		"null":                "null",
		"malformed":           `{"fallback":"Summary","sections":[]`,
		"missing fallback":    `{"sections":[]}`,
		"blank fallback":      `{"fallback":" \t","sections":[]}`,
		"non-text fallback":   `{"fallback":{"text":"Summary"},"sections":[]}`,
		"long fallback":       `{"fallback":"` + strings.Repeat("é", StringMost+1) + `","sections":[]}`,
		"over 32 KiB":         atLimit + " ",
		"component shorthand": `{"type":"text","text":"Evidence","fallback":"Summary"}`,
		"invalid UI schema":   `{"fallback":"Summary","sections":[{"items":[{"type":"table","columns":[{"title":"Option"}],"rows":[["A","B"]]}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if view, canon, err := ParseContextView(json.RawMessage(raw)); err == nil || view != nil || canon != nil {
				t.Fatalf("invalid context was accepted: errors=%v", err)
			}
		})
	}
}

func TestParseContextViewAcceptsOnlyPersistableJSON(t *testing.T) {
	for _, fallback := range []string{`Ready \uD83D\uDE80`, `Literal \\u0000`, "Ready �"} {
		raw := json.RawMessage(`{"fallback":"` + fallback + `","sections":[]}`)
		if _, got, err := ParseContextView(raw); err != nil || string(got) != string(raw) {
			t.Errorf("persistable text %q got (%q, %v)", fallback, got, err)
		}
	}
	for _, fixture := range []struct{ fallback, errorPart string }{
		{`NUL \u0000`, "NUL"},
		{`Unpaired lead \uD83D`, "UTF-16"},
		{`Unpaired trail \uDE80`, "UTF-16"},
		{`Wrong pair \uD83D\u0041`, "UTF-16"},
		{"Invalid UTF-8 \xff", "UTF-8"},
	} {
		raw := json.RawMessage(`{"fallback":"` + fixture.fallback + `","sections":[]}`)
		if _, _, err := ParseContextView(raw); err == nil || !strings.Contains(err.Error(), fixture.errorPart) {
			t.Errorf("want error containing %q, got %v", fixture.errorPart, err)
		}
	}
}

func TestParseContextViewAcceptsOnlyPersistableNumbers(t *testing.T) {
	for _, tc := range []struct{ number, errorPart string }{
		{"1e-300", ""},
		{"-1E-16383", ""},
		{"1.0e-16382", ""},
		{"0.0e-16382", ""},
		{"0e+1073741823", ""},
		{"1e-16384", "numeric scale"},
		{"1.0e-16383", "numeric scale"},
		{"0e-16384", "numeric scale"},
		{"0e1073741824", "numeric exponent"},
		{"0e9999999999999999999", "numeric exponent"},
	} {
		t.Run(tc.number, func(t *testing.T) {
			const prefix = `{"fallback":"Sample range.","sections":[{"items":[{"type":"chart","kind":"bar","series":[{"points":[{"label":"Sample","value":`
			const suffix = `}]}]}]}]}`
			raw := json.RawMessage(prefix + tc.number + suffix)
			_, canonical, err := ParseContextView(raw)
			if tc.errorPart == "" {
				if err != nil || !bytes.Equal(canonical, raw) {
					t.Fatalf("expected original number in canonical JSON, got (%q, %v)", canonical, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.errorPart) {
				t.Fatalf("want error containing %q, got %v", tc.errorPart, err)
			}
		})
	}
}

func TestParseContextViewRefusesInteractiveFeatures(t *testing.T) {
	const empty = `{"fallback":"Summary","sections":[]`
	item := func(component string) string {
		return `{"fallback":"Summary","sections":[{"items":[` + component + `]}]}`
	}
	for _, tc := range []struct {
		name, raw, errorPart string
	}{
		{"html", item(`{"type":"html","html":"<p>Evidence</p>"}`), "html"},
		{"field", item(`{"type":"field","kind":"text","name":"note","label":"Note"}`), "field"},
		{"button", item(`{"type":"button","title":"Choose A","action":{"id":"choose","reply":"A"}}`), "actions"},
		{"segmented", item(`{"type":"segmented","name":"option","value":"A","choices":[{"value":"A"},{"value":"B"}],"action":{"id":"choose","reply":"A"}}`), "actions"},
		{"control bar", item(`{"type":"control_bar","kind":"slider","bind":"option","min":1,"max":3,"step":1}`), "control_bar"},
		{"divider", item(`{"type":"divider"}`), "divider"},
		{"link component", item(`{"type":"link","title":"Evidence","url":"https://example.com/report"}`), "link"},
		{"unknown component", item(`{"type":"future"}`), "future"},
		{"pages", empty + `,"pages":{"detail":{"sections":[]}}}`, "pages"},
		{"model", empty + `,"model":{"choice":1}}`, "model"},
		{"graph model", item(`{"type":"graph","nodes":[{"id":"queue","title":"Queue"}],"mo\u0064el":null}`), "model"},
		{"refresh", empty + `,"refresh_after":30}`, "refresh_after"},
		{"extension state", empty + `,"state":"state"}`, "state"},
		{"review metadata", empty + `,"needs_look":true}`, "needs_look"},
		{"row reply", item(`{"type":"row","title":"Choose A","action":{"id":"choose","reply":"A"}}`), "actions"},
		{"open", item(`{"type":"row","title":"Open","action":{"id":"open","open":"https://example.com/report"}}`), "actions"},
		{"pop", item(`{"type":"row","title":"Back","action":{"id":"back","pop":true}}`), "actions"},
		{"push", `{"fallback":"Summary","sections":[{"items":[{"type":"row","title":"Details","action":{"id":"detail","push":{"page":"detail"}}}]}],"pages":{"detail":{"sections":[]}}}`, "pages"},
		{"set", item(`{"type":"row","title":"Choose A","action":{"id":"choose","set":{"selection":"A"}}}`), "actions"},
		{"confirm", item(`{"type":"row","title":"Choose A","action":{"id":"choose","reply":"A","confirm":"Choose A?"}}`), "actions"},
		{"submit", item(`{"type":"row","title":"Choose A","action":{"id":"choose","reply":"A","submit":true}}`), "actions"},
		{"nested action", item(`{"type":"grid","tiles":[{"title":"Choose A","action":{"id":"choose","reply":"A"}}]}`), "actions"},
		{"graph action", item(`{"type":"graph","nodes":[{"id":"queue","title":"Queue","action":{"id":"choose","reply":"A"}}]}`), "actions"},
		{"unknown action slot", item(`{"type":"cell_strip","cells":[{"label":"Choose A","action":{"id":"choose","reply":"A"}}]}`), "actions"},
		{"section action", `{"fallback":"Summary","sections":[{"items":[],"link":{"title":"Details","action":{"id":"detail","open":"https://example.com/report"}}}]}`, "actions"},
		{"model binding", item(`{"type":"text","text":{"$expr":["get","choice"]}}`), "$expr"},
		{"literal binding", item(`{"type":"cell_strip","cells":[{"label":{"$expr":["concat","Batch"," A"]}}]}`), "$expr"},
		{"section visibility", `{"fallback":"Summary","sections":[{"visible":{"$expr":["not",false]},"items":[]}]}`, "$expr"},
		{"graph visibility", item(`{"type":"graph","visible":{"$expr":["not",false]},"nodes":[{"id":"queue","title":"Queue"}]}`), "$expr"},
		{"table badge binding", item(`{"type":"table","columns":[{"title":"Batch"}],"rows":[["B"]],"cell_styles":[{"row":0,"col":0,"badge":{"text":{"$expr":["concat","Ready"," now"]}}}]}`), "$expr"},
		{"nested binding", item(`{"type":"diagram","alt":"Result","view_box":[0,0,10,10],"nodes":[{"kind":"group","children":[{"kind":"text","x":1,"y":1,"text":{"$expr":["get","result"]}}]}]}`), "$expr"},
		{"repeated type", item(`{"type":"html","t\u0079pe":"text","text":"Report"}`), "repeated field"},
		{"folded field", `{"fallback":"Summary","sections":[{"items":[{"type":"divider"}]}],"\u017fections":[]}`, "repeated field"},
		{"mixed shapes", empty + `,"type":"text","text":"Report"}`, "sections[].items"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseContextView(json.RawMessage(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.errorPart) {
				t.Fatalf("want error containing %q, got %v", tc.errorPart, err)
			}
		})
	}
}

func TestCheckContextViewRefusesTypedNestedBinding(t *testing.T) {
	raw := json.RawMessage(`{"fallback":"Summary","sections":[{"items":[{"type":"formula","terms":[{"kind":"group","children":[{"kind":"symbol","text":{"$expr":["get","parameter"]}}]}]}]}]}`)
	view, err := ParseAssistantView(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckContextView(view); err == nil || !strings.Contains(err.Error(), "$expr") {
		t.Fatalf("typed check missed formula binding: %v", err)
	}
	if err := CheckContextView(nil); err == nil {
		t.Fatal("accepted nil view")
	}
}

func TestContextViewText(t *testing.T) {
	raw := json.RawMessage(`{
		"title":"Pilot results",
		"fallback":"  Batch B was faster.  ",
		"sections":[{
			"title":"Measurements",
			"footer":"Survey complete",
			"items":[
				{"type":"metric","label":"Latency","value":"12 ms"},
				{"type":"text","text":"Beta\u0020result"},
				{"type":"table","caption":"Final comparison","columns":[{"title":"Batch"}],"rows":[["Batch B"]]},
				{"type":"chart","kind":"bar","series":[{"points":[{"label":"First run","value":12.5}]}]},
				{"type":"image","src":{"url":"https://example.com/report.png"},"alt":"Summary picture"},
				{"type":"diagram","alt":"Verification label","view_box":[0,0,10,10],"nodes":[{"kind":"text","x":1,"y":2,"text":"Verified"}]},
				{"type":"formula","terms":[{"kind":"symbol","text":"distance","sub":"total"}]}
			]
		}]
	}`)
	_, contextView, err := ParseContextView(raw)
	if err != nil {
		t.Fatalf("fixture is invalid: %v", err)
	}
	if got := ContextViewFallback(contextView); got != "Batch B was faster." {
		t.Fatalf("fallback = %q", got)
	}
	text := ContextViewPolicyText(contextView)
	wantPrefix := "Pilot results\nBatch B was faster.\n"
	if !strings.HasPrefix(text, wantPrefix) {
		t.Errorf("policy text = %q, want prefix %q", text, wantPrefix)
	}
	for _, want := range []string{"Measurements", "Survey complete", "Latency", "12 ms", "Beta result", "Final comparison", "Batch B", "First run", "12.5", "Summary picture", "Verified", "distance", "total"} {
		if !strings.Contains(text, want+"\n") && !strings.HasSuffix(text, want) {
			t.Errorf("policy text omits %q: %q", want, text)
		}
	}
	for _, raw := range []ContextViewJSON{nil, ContextViewJSON(`null`), ContextViewJSON(`{}`), ContextViewJSON(`false`), ContextViewJSON(`{"fallback":"Summary"`), ContextViewJSON(`{"fallback":17} trailing`), ContextViewJSON(strings.Repeat(" ", ContextViewMost+1))} {
		if fallback, text := ContextViewFallback(raw), ContextViewPolicyText(raw); fallback != "" || text != "" {
			t.Errorf("fallback = %q, policy text = %q; want empty", fallback, text)
		}
	}
}

func TestContextViewTextAfterStorageExpandsJSON(t *testing.T) {
	const prefix = `{"fallback":"One region completed.","sections":[{"items":[{"type":"markdown","text":"`
	const middle = `"},{"type":"markdown","text":"`
	const suffix = `"}]}]}`
	first := strings.Repeat("x", 16_000)
	last := strings.Repeat("y", ContextViewMost-len(prefix+first+middle+suffix)-1) + "z"
	submitted := json.RawMessage(prefix + first + middle + last + suffix)
	if _, _, err := ParseContextView(submitted); err != nil {
		t.Fatal(err)
	}
	var stored bytes.Buffer
	if err := json.Indent(&stored, submitted, "", " "); err != nil {
		t.Fatal(err)
	}
	if stored.Len() <= ContextViewMost {
		t.Fatal("fixture did not grow past the admission limit")
	}
	if got := ContextViewFallback(stored.Bytes()); got != "One region completed." {
		t.Errorf("stored fallback = %q", got)
	}
	if got := ContextViewPolicyText(stored.Bytes()); !strings.Contains(got, last) {
		t.Error("stored evidence text was lost")
	}
}
