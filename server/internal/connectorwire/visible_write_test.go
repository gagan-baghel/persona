package connectorwire

import "testing"

func TestValidVisibleFieldPath(t *testing.T) {
	valid := []string{
		"text",
		"subject",
		"payload.body",
		"operations[].text",
		"operations[].nested.content",
		"questions[].options[].label",
		"_private_1.value_2",
	}
	for _, p := range valid {
		if !ValidVisibleFieldPath(p) {
			t.Errorf("ValidVisibleFieldPath(%q) = false, want true", p)
		}
	}
	invalid := []string{
		"",
		".text",
		"text.",
		"a..b",
		"1abc",
		"ops[0].text",
		"ops[][].text",
		"[].text",
		"a.[]",
		"a b",
		"a-b",
		"a$b",
		"a.b.c.d.e.f.g.h.i.j.k.l.m.n.o.p.q", // 17 segments > VisibleFieldPathMaxDepth (16)
	}
	for _, p := range invalid {
		if ValidVisibleFieldPath(p) {
			t.Errorf("ValidVisibleFieldPath(%q) = true, want false", p)
		}
	}
	if got := VisibleFieldRoot("operations[].text"); got != "operations" {
		t.Fatalf("VisibleFieldRoot(operations[].text) = %q, want operations", got)
	}
	if got := VisibleFieldRoot("payload.body"); got != "payload" {
		t.Fatalf("VisibleFieldRoot(payload.body) = %q, want payload", got)
	}
	if got := VisibleFieldRoot("body"); got != "body" {
		t.Fatalf("VisibleFieldRoot(body) = %q, want body", got)
	}
}

func TestCheckVisibleWritePolicies(t *testing.T) {
	ok := []VisibleWritePolicy{
		{
			Action:            "ex_send",
			Audience:          VisibleWriteAudienceHumanExternal,
			Format:            VisibleWriteFormatMarkdown,
			VisibleTextFields: []string{"subject", "payload.body", "operations[].text"},
		},
		{
			Action:   "ex_move",
			Audience: VisibleWriteAudienceOwnerInternal,
		},
	}
	if err := CheckVisibleWritePolicies("ex", ok); err != nil {
		t.Fatalf("valid policies failed: %v", err)
	}

	m := Manifest{VisibleWrites: ok}
	if got, found := m.VisibleWritePolicyFor("ex_send"); !found || !got.Equal(ok[0]) {
		t.Fatalf("VisibleWritePolicyFor(ex_send) = (%+v, %v)", got, found)
	}
	if _, found := m.VisibleWritePolicyFor("ex_unknown"); found {
		t.Fatalf("VisibleWritePolicyFor(ex_unknown) unexpectedly matched")
	}

	bad := [][]VisibleWritePolicy{
		{{Action: "other_send", Audience: VisibleWriteAudienceHumanExternal}},
		{{Action: "ex_*", Audience: VisibleWriteAudienceHumanExternal}},
		{{Action: "ex_send\rbad", Audience: VisibleWriteAudienceHumanExternal}},
		{{Action: "ex_send\x00bad", Audience: VisibleWriteAudienceHumanExternal}},
		{{Action: "ex_send", Audience: "bogus"}},
		{{Action: "ex_send", Audience: VisibleWriteAudienceReadOnly}},
		{{Action: "ex_send", Audience: VisibleWriteAudienceHumanExternal, Format: "rtf"}},
		{{Action: "ex_send", Audience: VisibleWriteAudienceReadOnly, VisibleTextFields: []string{"body"}}},
		{{Action: "ex_send", Audience: VisibleWriteAudienceHumanExternal, VisibleTextFields: []string{"bad[0]"}}},
		{{Action: "ex_send", Audience: VisibleWriteAudienceHumanExternal, VisibleTextFields: []string{"body", "body"}}},
		{
			{Action: "ex_send", Audience: VisibleWriteAudienceHumanExternal},
			{Action: "ex_send", Audience: VisibleWriteAudienceOwnerInternal},
		},
	}
	for i, tc := range bad {
		if err := CheckVisibleWritePolicies("ex", tc); err == nil {
			t.Errorf("case %d (%+v): expected error, got nil", i, tc)
		}
	}
}

func TestCheckHandlePrefixesAndAutolinks(t *testing.T) {
	if err := CheckHandlePrefixes([]string{"ch_", "usr_", "item:", "node-1"}); err != nil {
		t.Fatalf("valid handle prefixes failed: %v", err)
	}
	for _, bad := range [][]string{
		{"a"},
		{"in"},
		{"co"},
		{"re"},
		{"abc123"},
		{"1_bad"},
		{"ch_", "ch_"},
		{"bad space"},
		{"a_aaaaaaaaaaaaaaaaaaaaaaa"}, // 25 > 24
	} {
		if err := CheckHandlePrefixes(bad); err == nil {
			t.Errorf("CheckHandlePrefixes(%q): expected error, got nil", bad)
		}
	}

	if err := CheckAutolinks([]string{"#", "!", "PR", "MR"}); err != nil {
		t.Fatalf("valid autolinks failed: %v", err)
	}
	for _, bad := range [][]string{
		{""},
		{"#", "#"},
		{"has space"},
		{"12345678901234567"}, // 17 > 16
	} {
		if err := CheckAutolinks(bad); err == nil {
			t.Errorf("CheckAutolinks(%q): expected error, got nil", bad)
		}
	}
}
