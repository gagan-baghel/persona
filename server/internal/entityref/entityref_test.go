package entityref

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClosedEnumsRoundTripAndValidation(t *testing.T) {
	t.Run("IDRole", func(t *testing.T) {
		for _, tc := range []struct {
			raw  string
			want IDRole
			str  string
		}{
			{"internal_key", IDRoleInternalKey(), "internal_key"},
			{"  HUMAN_REFERENCE ", IDRoleHumanReference(), "human_reference"},
		} {
			got, ok := ParseIDRole(tc.raw)
			if !ok || got != tc.want || got.String() != tc.str || !got.Valid() {
				t.Fatalf("ParseIDRole(%q) = (%v, %v), want %v", tc.raw, got, ok, tc.want)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("Marshal(%v): %v", got, err)
			}
			var decoded IDRole
			if err := json.Unmarshal(b, &decoded); err != nil || decoded != tc.want {
				t.Fatalf("Unmarshal(%s) = (%v, %v), want %v", b, decoded, err, tc.want)
			}
		}

		if !IDRoleInternalKey().IsInternalKey() || IDRoleInternalKey().IsHumanReference() {
			t.Fatal("IDRoleInternalKey predicates mismatched")
		}
		if !IDRoleHumanReference().IsHumanReference() || IDRoleHumanReference().IsInternalKey() {
			t.Fatal("IDRoleHumanReference predicates mismatched")
		}

		var zero IDRole
		if zero.Valid() || zero.String() != "" {
			t.Fatalf("zero IDRole should be invalid: %+v", zero)
		}
		if _, err := json.Marshal(zero); err == nil {
			t.Fatal("expected error marshaling zero IDRole")
		}
		for _, bad := range []string{`null`, `""`, `"unknown"`, `123`} {
			var decoded IDRole
			if err := json.Unmarshal([]byte(bad), &decoded); err == nil {
				t.Fatalf("expected error unmarshaling IDRole %s", bad)
			}
		}
	})

	t.Run("EntityKind", func(t *testing.T) {
		kinds := AllEntityKinds()
		if len(kinds) != 11 {
			t.Fatalf("expected 11 declared entity kinds, got %d", len(kinds))
		}
		seen := make(map[string]bool, len(kinds))
		for _, k := range kinds {
			if !k.Valid() || k.String() == "" || seen[k.String()] {
				t.Fatalf("invalid or duplicate EntityKind: %v (%q)", k, k.String())
			}
			seen[k.String()] = true
			parsed, ok := ParseEntityKind(" " + strings.ToUpper(k.String()) + " ")
			if !ok || parsed != k {
				t.Fatalf("ParseEntityKind(%q) = (%v, %v), want %v", k.String(), parsed, ok, k)
			}
			b, err := json.Marshal(k)
			if err != nil {
				t.Fatalf("Marshal(%v): %v", k, err)
			}
			var decoded EntityKind
			if err := json.Unmarshal(b, &decoded); err != nil || decoded != k {
				t.Fatalf("Unmarshal(%s) = (%v, %v), want %v", b, decoded, err, k)
			}
		}

		var zero EntityKind
		if zero.Valid() || zero.String() != "" {
			t.Fatal("zero EntityKind should be invalid")
		}
		if _, err := json.Marshal(zero); err == nil {
			t.Fatal("expected error marshaling zero EntityKind")
		}
		for _, bad := range []string{`null`, `""`, `"bogus"`, `42`} {
			var decoded EntityKind
			if err := json.Unmarshal([]byte(bad), &decoded); err == nil {
				t.Fatalf("expected error unmarshaling EntityKind %s", bad)
			}
		}
	})

	t.Run("ProvenanceSource", func(t *testing.T) {
		for _, src := range []ProvenanceSource{SourceConnector(), SourceKB(), SourceTool()} {
			if !src.Valid() || src.String() == "" {
				t.Fatalf("invalid ProvenanceSource: %v", src)
			}
			parsed, ok := ParseProvenanceSource(strings.ToUpper(src.String()))
			if !ok || parsed != src {
				t.Fatalf("ParseProvenanceSource(%q) = (%v, %v), want %v", src.String(), parsed, ok, src)
			}
			b, err := json.Marshal(src)
			if err != nil {
				t.Fatalf("Marshal(%v): %v", src, err)
			}
			var decoded ProvenanceSource
			if err := json.Unmarshal(b, &decoded); err != nil || decoded != src {
				t.Fatalf("Unmarshal(%s) = (%v, %v), want %v", b, decoded, err, src)
			}
		}
		var zero ProvenanceSource
		if zero.Valid() || zero.String() != "" {
			t.Fatal("zero ProvenanceSource should be invalid")
		}
		if _, err := json.Marshal(zero); err == nil {
			t.Fatal("expected error marshaling zero ProvenanceSource")
		}
		for _, bad := range []string{`null`, `""`, `"external"`, `true`} {
			var decoded ProvenanceSource
			if err := json.Unmarshal([]byte(bad), &decoded); err == nil {
				t.Fatalf("expected error unmarshaling ProvenanceSource %s", bad)
			}
		}
	})
}

func TestRefJSONContractAndNullability(t *testing.T) {
	t.Run("full ref matches spec keys, preserves ampersands, and round-trips", func(t *testing.T) {
		ref, err := NewRef(
			"entity_1",
			KindCluster(),
			"501410382",
			IDRoleInternalKey(),
			WithDisplayName("  Prod Cluster  "),
			WithDisplayURL("  https://ops.example.com/clusters/501410382?env=prod&view=1  "),
			WithProvenance(SourceConnector(), "tenant-a&workspace-1"),
		)
		if err != nil {
			t.Fatalf("NewRef: %v", err)
		}
		if ref.Ref() != "entity_1" || ref.Kind() != KindCluster() || ref.MachineKey() != "501410382" ||
			ref.Role() != IDRoleInternalKey() || !ref.HasDisplayName() || ref.DisplayName() != "Prod Cluster" ||
			!ref.HasDisplayURL() || ref.DisplayURL() != "https://ops.example.com/clusters/501410382?env=prod&view=1" ||
			!ref.HasProvenance() || ref.ProvenanceSource() != SourceConnector() || ref.ProvenanceScope() != "tenant-a&workspace-1" {
			t.Fatalf("unexpected getters on Ref: %+v", ref)
		}

		// Direct MarshalJSON must not HTML-escape '&' to '\u0026'.
		directRaw, err := ref.MarshalJSON()
		if err != nil {
			t.Fatalf("ref.MarshalJSON: %v", err)
		}
		if !strings.Contains(string(directRaw), "?env=prod&view=1") ||
			!strings.Contains(string(directRaw), `"scope":"tenant-a&workspace-1"`) ||
			strings.Contains(string(directRaw), `\u0026`) {
			t.Fatalf("MarshalJSON HTML-escaped ampersand: %s", directRaw)
		}

		raw, err := json.Marshal(ref)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatalf("Unmarshal map: %v", err)
		}
		if obj["ref"] != "entity_1" || obj["kind"] != "cluster" || obj["id_role"] != "internal_key" {
			t.Fatalf("unexpected top-level wire keys: %s", raw)
		}
		disp := obj["display"].(map[string]any)
		if disp["name"] != "Prod Cluster" || disp["url"] != "https://ops.example.com/clusters/501410382?env=prod&view=1" {
			t.Fatalf("unexpected display wire object: %s", raw)
		}
		mach := obj["machine"].(map[string]any)
		if mach["id"] != "501410382" {
			t.Fatalf("unexpected machine wire object: %s", raw)
		}
		prov := obj["provenance"].(map[string]any)
		if prov["source"] != "connector" || prov["scope"] != "tenant-a&workspace-1" {
			t.Fatalf("unexpected provenance wire object: %s", raw)
		}

		var roundTripped Ref
		if err := json.Unmarshal(raw, &roundTripped); err != nil {
			t.Fatalf("Unmarshal Ref: %v", err)
		}
		if roundTripped != ref {
			t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", roundTripped, ref)
		}
	})

	t.Run("absent display fields serialize explicitly as JSON null", func(t *testing.T) {
		ref, err := NewInternalKey("entity_2", KindTicket(), "849201736")
		if err != nil {
			t.Fatalf("NewInternalKey: %v", err)
		}
		if ref.HasDisplayName() || ref.HasDisplayURL() || ref.HasProvenance() {
			t.Fatalf("expected absent display and provenance: %+v", ref)
		}
		raw, err := json.Marshal(ref)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		want := `{"ref":"entity_2","kind":"ticket","display":{"name":null,"url":null},"machine":{"id":"849201736"},"id_role":"internal_key"}`
		if string(raw) != want {
			t.Fatalf("wire JSON mismatch:\ngot  %s\nwant %s", raw, want)
		}

		var decoded Ref
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if decoded != ref {
			t.Fatalf("decoded mismatch: %+v != %+v", decoded, ref)
		}
	})

	t.Run("unmarshal accepts missing display, null provenance, or whitespace-only display values", func(t *testing.T) {
		inputs := []string{
			`{"ref":"e1","kind":"doc","machine":{"id":"doc-1001"},"id_role":"internal_key"}`,
			`{"ref":"e1","kind":"doc","display":{},"machine":{"id":"doc-1001"},"id_role":"internal_key","provenance":null}`,
			`{"ref":"e1","kind":"doc","display":{"name":"   ","url":"   "},"machine":{"id":"doc-1001"},"id_role":"internal_key"}`,
		}
		for _, in := range inputs {
			var decoded Ref
			if err := json.Unmarshal([]byte(in), &decoded); err != nil {
				t.Fatalf("Unmarshal(%s): %v", in, err)
			}
			if decoded.HasDisplayName() || decoded.HasDisplayURL() || decoded.HasProvenance() {
				t.Fatalf("expected absent display/provenance for %s, got %+v", in, decoded)
			}
		}
	})

	t.Run("normalizeDisplayName collapses whitespace and unicode line/paragraph separators", func(t *testing.T) {
		ref, err := NewInternalKey("e1", KindDoc(), "doc-1001", WithDisplayName("a \n b\u2028c\u2029 d   e"))
		if err != nil {
			t.Fatalf("NewInternalKey: %v", err)
		}
		if got := ref.DisplayName(); got != "a b c d e" {
			t.Fatalf("DisplayName() = %q, want %q", got, "a b c d e")
		}
	})
}

func TestRefValidationFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		fn   func() (Ref, error)
	}{
		{"empty ref", func() (Ref, error) { return NewRef(" ", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"control char in ref", func() (Ref, error) { return NewRef("e\n1", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"space in ref", func() (Ref, error) { return NewRef("entity 1", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"comma delimiter in ref", func() (Ref, error) { return NewRef("e1,kind=doc", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"bracket delimiter in ref", func() (Ref, error) { return NewRef("e1]fake", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"equals delimiter in ref", func() (Ref, error) { return NewRef("e1=fake", KindCluster(), "501410382", IDRoleInternalKey()) }},
		{"invalid kind", func() (Ref, error) { return NewRef("e1", EntityKind{}, "501410382", IDRoleInternalKey()) }},
		{"empty machine key", func() (Ref, error) { return NewRef("e1", KindCluster(), "  ", IDRoleInternalKey()) }},
		{"control char in machine key", func() (Ref, error) { return NewRef("e1", KindCluster(), "5014\t10382", IDRoleInternalKey()) }},
		{"invalid role", func() (Ref, error) { return NewRef("e1", KindCluster(), "501410382", IDRole{}) }},
		{"javascript URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("javascript:alert(1)"))
		}},
		{"uppercase javascript URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("JAVASCRIPT:alert(1)"))
		}},
		{"data URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("data:text/html,<script>x</script>"))
		}},
		{"file URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("file:///etc/passwd"))
		}},
		{"relative URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("/clusters/501410382"))
		}},
		{"scheme-relative URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("//ops.example.com/clusters/1"))
		}},
		{"missing host URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https:///only-path"))
		}},
		{"trailing backslash URL", func() (Ref, error) {
			return NewInternalKey("e1", KindCluster(), "501410382", WithDisplayURL(`https://ops.example.com/clusters/501410382\`))
		}},
		{"authority confusion backslash URL", func() (Ref, error) {
			return NewInternalKey("e1", KindCluster(), "501410382", WithDisplayURL(`https://evil.example\@good.example/path`))
		}},
		{"angle bracket URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https://ops.example.com/<tag>"))
		}},
		{"double quote URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL(`https://ops.example.com/"q"`))
		}},
		{"backtick URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https://ops.example.com/`q`"))
		}},
		{"newline in URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https://ops.example.com/c/1\nfoo"))
		}},
		{"trailing newline in URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https://ops.example.com/c/1\n"))
		}},
		{"space in URL", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithDisplayURL("https://ops.example.com/a b"))
		}},
		{"invalid provenance source", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithProvenance(ProvenanceSource{}, "ws"))
		}},
		{"control char in provenance scope", func() (Ref, error) {
			return NewInternalKey("e1", KindDoc(), "doc-1", WithProvenance(SourceKB(), "ws\n1"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.fn(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	t.Run("unmarshal invalid payloads including empty or malformed provenance", func(t *testing.T) {
		badJSON := []string{
			`null`,
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"}}`,                                                                         // missing id_role
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"bogus"}`,                                                       // bad id_role
			`{"ref":"e1","kind":"unknown","machine":{"id":"501410382"},"id_role":"internal_key"}`,                                                // bad kind
			`{"ref":"e1","kind":"cluster","display":{"url":"javascript:alert(1)"},"machine":{"id":"501410382"},"id_role":"internal_key"}`,        // unsafe url
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"internal_key","provenance":{}}`,                                // empty provenance object
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"internal_key","provenance":{"source":""}}`,                     // empty provenance source
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"internal_key","provenance":{"source":null}}`,                   // null provenance source
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"internal_key","provenance":{"scope":"tenant-1"}}`,              // scope without source
			`{"ref":"e1","kind":"cluster","machine":{"id":"501410382"},"id_role":"internal_key","provenance":{"source":"unknown","scope":"ws"}}`, // unknown source
		}
		for _, raw := range badJSON {
			var decoded Ref
			if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
				t.Fatalf("expected error unmarshaling %s", raw)
			}
		}
	})
}

func TestRefDisplayFirstProjections(t *testing.T) {
	t.Run("name and url escapes markdown cleanly", func(t *testing.T) {
		ref, err := NewInternalKey(
			"entity_1",
			KindCluster(),
			"501410382",
			WithDisplayName("Prod [EU]\nCluster"),
			WithDisplayURL("https://ops.example.com/wiki/Cluster_(eu)/501410382"),
		)
		if err != nil {
			t.Fatal(err)
		}
		want := `[Prod \[EU\] Cluster](https://ops.example.com/wiki/Cluster_%28eu%29/501410382)`
		if got := ref.ProjectHuman(); got != want {
			t.Fatalf("ProjectHuman() = %q, want %q", got, want)
		}
		// Defense-in-depth backslash encoding in escapeMarkdownURL.
		if got := escapeMarkdownURL(`https://ops.example.com/a\b(c)`); got != `https://ops.example.com/a%5Cb%28c%29` {
			t.Fatalf("escapeMarkdownURL() = %q", got)
		}
	})

	t.Run("name only escapes markdown link and image injection", func(t *testing.T) {
		linkInject, err := NewInternalKey("e1", KindDoc(), "doc-1001", WithDisplayName("[click](javascript:alert(1))"))
		if err != nil {
			t.Fatal(err)
		}
		if got := linkInject.ProjectHuman(); got != `\[click\](javascript:alert(1))` {
			t.Fatalf("ProjectHuman() = %q", got)
		}

		imgInject, err := NewInternalKey("e2", KindDoc(), "doc-1002", WithDisplayName("![pixel](https://evil.example/t.png)"))
		if err != nil {
			t.Fatal(err)
		}
		if got := imgInject.ProjectHuman(); got != `!\[pixel\](https://evil.example/t.png)` {
			t.Fatalf("ProjectHuman() = %q", got)
		}
	})

	t.Run("name only internal_key never appends machine id and strips leaky ref alias from context line", func(t *testing.T) {
		ref, err := NewInternalKey("entity_1", KindCluster(), "501410382", WithDisplayName("Prod Cluster"))
		if err != nil {
			t.Fatal(err)
		}
		if got := ref.ProjectHuman(); got != "Prod Cluster" {
			t.Fatalf("ProjectHuman() = %q, want %q", got, "Prod Cluster")
		}
		ctxLine := ref.ProjectContextLine()
		if ctxLine != "- Prod Cluster [ref=entity_1, kind=cluster]" {
			t.Fatalf("ProjectContextLine() = %q", ctxLine)
		}
		if strings.Contains(ctxLine, "501410382") {
			t.Fatalf("ProjectContextLine leaked internal key: %q", ctxLine)
		}

		// Defense-in-depth: if a caller constructed an internal_key Ref whose ref alias embeds
		// machineKey, ProjectContextLine omits ref=... whenever a display name or URL is present.
		leakyAliasRef, err := NewInternalKey("cluster:501410382", KindCluster(), "501410382", WithDisplayName("Prod Cluster"))
		if err != nil {
			t.Fatal(err)
		}
		safeCtx := leakyAliasRef.ProjectContextLine()
		if safeCtx != "- Prod Cluster [kind=cluster]" {
			t.Fatalf("ProjectContextLine() = %q, want %q", safeCtx, "- Prod Cluster [kind=cluster]")
		}
		if strings.Contains(safeCtx, "501410382") {
			t.Fatalf("ProjectContextLine leaked machine key via alias: %q", safeCtx)
		}
	})

	t.Run("name only human_reference deduplicates only on standalone token boundary", func(t *testing.T) {
		cases := []struct {
			name    string
			kind    EntityKind
			key     string
			display string
			want    string
		}{
			{"append when absent", KindPR(), "#1234", "Fix auth timeout", "Fix auth timeout (#1234)"},
			{"omit when exact token present", KindPR(), "#1234", "PR #1234: Fix auth timeout", "PR #1234: Fix auth timeout"},
			{"do not dedup #123 against #1234", KindPR(), "#123", "Backport #1234 fix", "Backport #1234 fix (#123)"},
			{"do not dedup 123 against 1234", KindTask(), "123", "Release 1234", "Release 1234 (123)"},
			{"do not dedup ISSUE-42 against ISSUE-420", KindIssue(), "ISSUE-42", "Fix ISSUE-420 regression", "Fix ISSUE-420 regression (ISSUE-42)"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ref, err := NewHumanReference("ref_1", tc.kind, tc.key, WithDisplayName(tc.display))
				if err != nil {
					t.Fatal(err)
				}
				if got := ref.ProjectHuman(); got != tc.want {
					t.Fatalf("ProjectHuman() = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("url only", func(t *testing.T) {
		internalRef, err := NewInternalKey("c1", KindCluster(), "501410382", WithDisplayURL("https://ops.example.com/clusters/501410382"))
		if err != nil {
			t.Fatal(err)
		}
		if got := internalRef.ProjectHuman(); got != "[unnamed cluster](https://ops.example.com/clusters/501410382)" {
			t.Fatalf("internal URL-only ProjectHuman() = %q", got)
		}

		humanRef, err := NewHumanReference("issue_1", KindIssue(), "ISSUE-42", WithDisplayURL("https://ops.example.com/issues/ISSUE-42"))
		if err != nil {
			t.Fatal(err)
		}
		if got := humanRef.ProjectHuman(); got != "[issue ISSUE-42](https://ops.example.com/issues/ISSUE-42)" {
			t.Fatalf("human URL-only ProjectHuman() = %q", got)
		}
	})

	t.Run("neither name nor url anti-hallucination fallback", func(t *testing.T) {
		internalRef, err := NewInternalKey("c1", KindCluster(), "501410382")
		if err != nil {
			t.Fatal(err)
		}
		if got := internalRef.ProjectHuman(); got != "unnamed cluster, id 501410382" {
			t.Fatalf("internal fallback ProjectHuman() = %q, want %q", got, "unnamed cluster, id 501410382")
		}

		humanRef, err := NewHumanReference("issue_1", KindIssue(), "ISSUE-42")
		if err != nil {
			t.Fatal(err)
		}
		if got := humanRef.ProjectHuman(); got != "issue ISSUE-42" {
			t.Fatalf("human fallback ProjectHuman() = %q, want %q", got, "issue ISSUE-42")
		}
	})

	t.Run("ProjectToolLine quotes delimiter-bearing metadata and ProjectMachine stays compact", func(t *testing.T) {
		ref, err := NewInternalKey(
			"entity_1",
			KindService(),
			"svc-88412",
			WithDisplayName("Billing API"),
			WithDisplayURL("https://ops.example.com/services/svc-88412"),
			WithProvenance(SourceConnector(), "tenant-a&prod"),
		)
		if err != nil {
			t.Fatal(err)
		}
		toolLine := ref.ProjectToolLine()
		wantTool := "- [Billing API](https://ops.example.com/services/svc-88412) [ref=entity_1, kind=service, id_role=internal_key, machine_id=svc-88412, source=connector, scope=tenant-a&prod]"
		if toolLine != wantTool {
			t.Fatalf("ProjectToolLine() =\n%q\nwant:\n%q", toolLine, wantTool)
		}

		delimRef, err := NewInternalKey(
			"entity_delim",
			KindService(),
			"svc-1], fake=true",
			WithDisplayName("Edge API"),
			WithProvenance(SourceTool(), "ws, role=admin"),
		)
		if err != nil {
			t.Fatal(err)
		}
		wantDelim := `- Edge API [ref=entity_delim, kind=service, id_role=internal_key, machine_id="svc-1], fake=true", source=tool, scope="ws, role=admin"]`
		if got := delimRef.ProjectToolLine(); got != wantDelim {
			t.Fatalf("ProjectToolLine() with delimiters =\n%q\nwant:\n%q", got, wantDelim)
		}

		mach := ref.ProjectMachine()
		wantMach := `{"ref":"entity_1","kind":"service","machine":{"id":"svc-88412"},"id_role":"internal_key","provenance":{"source":"connector","scope":"tenant-a&prod"}}`
		if mach != wantMach {
			t.Fatalf("ProjectMachine() =\n%s\nwant:\n%s", mach, wantMach)
		}
		if strings.Contains(mach, "Billing API") || strings.Contains(mach, `"display"`) {
			t.Fatalf("ProjectMachine should omit display fields: %s", mach)
		}
	})
}

func TestHandoffPayloadFormattingAndRoundTrip(t *testing.T) {
	namedCluster, err := NewInternalKey(
		"cluster_prod",
		KindCluster(),
		"501410382",
		WithDisplayName("Production Cluster"),
		WithDisplayURL("https://ops.example.com/clusters/501410382?env=prod&view=1"),
		WithProvenance(SourceConnector(), "ops/prod"),
	)
	if err != nil {
		t.Fatal(err)
	}
	unnamedTicket, err := NewInternalKey(
		"ticket_internal",
		KindTicket(),
		"849201736",
		WithProvenance(SourceTool(), "triage"),
	)
	if err != nil {
		t.Fatal(err)
	}
	prRef, err := NewHumanReference(
		"pr_fix",
		KindPR(),
		"#1234",
		WithDisplayName("Fix retry backoff"),
		WithDisplayURL("https://git.example.com/org/repo/pull/1234"),
		WithProvenance(SourceTool(), "repo"),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("human aggregator omits unnamed internal key and machine consumer preserves unescaped query URLs", func(t *testing.T) {
		input := []Ref{namedCluster, unnamedTicket, prRef, namedCluster} // identical duplicate deduplicated
		h, err := NewHandoff("  Production Cluster rolled out cleanly after merging the retry fix.  ", input)
		if err != nil {
			t.Fatalf("NewHandoff: %v", err)
		}
		// Mutating caller slice must not affect payload.
		input[0] = unnamedTicket
		if len(h.Refs()) != 3 || h.Refs()[0] != namedCluster {
			t.Fatalf("defensive clone or deduplication failed: %+v", h.Refs())
		}

		humanOut := h.FormatForHumanAggregator()
		if !strings.Contains(humanOut, "Links / References:") ||
			!strings.Contains(humanOut, "- [Production Cluster](https://ops.example.com/clusters/501410382?env=prod&view=1)") ||
			!strings.Contains(humanOut, "- [Fix retry backoff](https://git.example.com/org/repo/pull/1234)") {
			t.Fatalf("human aggregator missing display-first links:\n%s", humanOut)
		}
		if strings.Contains(humanOut, "849201736") {
			t.Fatalf("human aggregator leaked unnamed internal key:\n%s", humanOut)
		}

		machineOut := h.FormatForMachineConsumer()
		if !strings.Contains(machineOut, "Entity Refs (JSON):") ||
			!strings.Contains(machineOut, `"id": "501410382"`) ||
			!strings.Contains(machineOut, `"id": "849201736"`) ||
			!strings.Contains(machineOut, `"url": "https://ops.example.com/clusters/501410382?env=prod&view=1"`) ||
			!strings.Contains(machineOut, `"scope": "ops/prod"`) {
			t.Fatalf("machine consumer missing structured refs:\n%s", machineOut)
		}
		if strings.Contains(machineOut, `\u0026`) {
			t.Fatalf("machine consumer HTML-escaped ampersand:\n%s", machineOut)
		}

		directRaw, err := h.MarshalJSON()
		if err != nil {
			t.Fatalf("h.MarshalJSON: %v", err)
		}
		if !strings.Contains(string(directRaw), "?env=prod&view=1") || strings.Contains(string(directRaw), `\u0026`) {
			t.Fatalf("HandoffPayload.MarshalJSON HTML-escaped ampersand: %s", directRaw)
		}

		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatalf("Marshal HandoffPayload: %v", err)
		}
		var decoded HandoffPayload
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("Unmarshal HandoffPayload: %v", err)
		}
		if decoded.HumanSummary() != h.HumanSummary() || len(decoded.Refs()) != len(h.Refs()) {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", decoded, h)
		}
	})

	t.Run("machine consumer closes unclosed summary fence and uses dynamic backtick fence", func(t *testing.T) {
		backtickRef, err := NewInternalKey(
			"doc_fence",
			KindDoc(),
			"doc-7001",
			WithDisplayName("Guide with ``` snippet"),
		)
		if err != nil {
			t.Fatal(err)
		}
		h, err := NewHandoff("Log excerpt:\n```text\nunclosed output", []Ref{backtickRef})
		if err != nil {
			t.Fatal(err)
		}
		out := h.FormatForMachineConsumer()
		if !strings.Contains(out, "unclosed output\n```\n\nEntity Refs (JSON):\n````json\n") ||
			!strings.HasSuffix(out, "\n````") {
			t.Fatalf("machine consumer did not close summary fence or expand JSON fence:\n%s", out)
		}

		tildeH, err := NewHandoff("Log excerpt:\n~~~text\nunclosed tilde", []Ref{namedCluster})
		if err != nil {
			t.Fatal(err)
		}
		tildeOut := tildeH.FormatForMachineConsumer()
		if !strings.Contains(tildeOut, "unclosed tilde\n~~~\n\nEntity Refs (JSON):\n```json\n") {
			t.Fatalf("machine consumer did not close tilde fence cleanly:\n%s", tildeOut)
		}
	})

	t.Run("human aggregator transparently falls back when no ref has display name or URL", func(t *testing.T) {
		h, err := NewHandoff("Escalated incident for follow-up.", []Ref{unnamedTicket})
		if err != nil {
			t.Fatal(err)
		}
		humanOut := h.FormatForHumanAggregator()
		want := "Escalated incident for follow-up.\n\nLinks / References:\n- unnamed ticket, id 849201736"
		if humanOut != want {
			t.Fatalf("human fallback mismatch:\ngot:\n%s\nwant:\n%s", humanOut, want)
		}
	})

	t.Run("empty refs omits links section in human view and serializes empty JSON array", func(t *testing.T) {
		h, err := NewHandoff("No external resources touched.", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.FormatForHumanAggregator(); got != "No external resources touched." {
			t.Fatalf("unexpected human output for empty refs: %q", got)
		}
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"refs":[]`) {
			t.Fatalf("expected non-null empty refs array in JSON: %s", raw)
		}
	})

	t.Run("rejects empty summary, invalid ref, and conflicting duplicate alias", func(t *testing.T) {
		if _, err := NewHandoff("   \n\t ", nil); err == nil {
			t.Fatal("expected error for empty summary")
		}
		if _, err := NewHandoff("Summary", []Ref{{}}); err == nil {
			t.Fatal("expected error for invalid ref")
		}
		conflicting, err := NewInternalKey("cluster_prod", KindCluster(), "999999999")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := NewHandoff("Summary", []Ref{namedCluster, conflicting}); err == nil {
			t.Fatal("expected error for conflicting duplicate ref alias")
		}
	})
}

func TestValidateNoInternalKeyLeak(t *testing.T) {
	clusterRef, _ := NewInternalKey("c1", KindCluster(), "501410382", WithDisplayName("Prod Cluster"), WithDisplayURL("https://ops.example.com/clusters/501410382"))
	shortNumRef, _ := NewInternalKey("c2", KindCluster(), "5014", WithDisplayName("Staging Cluster"))
	tinyRef, _ := NewInternalKey("c3", KindTask(), "42", WithDisplayName("Tiny Task"))
	chatRef, _ := NewInternalKey("ch1", KindChat(), "ch_987654", WithDisplayName("Ops Chat"))
	prRef, _ := NewHumanReference("pr1", KindPR(), "#1234", WithDisplayName("Fix retry"))

	cases := []struct {
		name     string
		summary  string
		refs     []Ref
		wantRefs []string
	}{
		{
			name:     "clean summary with URL containing internal key",
			summary:  "Restarted [Prod Cluster](https://ops.example.com/clusters/501410382) and merged PR #1234.",
			refs:     []Ref{clusterRef, prRef},
			wantRefs: nil,
		},
		{
			name:     "clean summary with bare URL and parenthesized wiki URL",
			summary:  "Details at https://ops.example.com/wiki/Cluster_(501410382)/status and step 42 done.",
			refs:     []Ref{clusterRef, tinyRef},
			wantRefs: nil,
		},
		{
			name:     "clean summary ignores closed fenced code blocks backtick and tilde",
			summary:  "Completed rollout.\n```json\n{\"cluster_id\":\"501410382\"}\n```\n~~~text\nch_987654\n~~~",
			refs:     []Ref{clusterRef, chatRef},
			wantRefs: nil,
		},
		{
			name:     "detects single-line tilde and backtick spans instead of opening unclosed fence",
			summary:  "~~~501410382~~~\nFollowed by ch_987654.",
			refs:     []Ref{clusterRef, chatRef},
			wantRefs: []string{"c1", "ch1"},
		},
		{
			name:     "detects leak inside single-line triple backticks",
			summary:  "```501410382```",
			refs:     []Ref{clusterRef},
			wantRefs: []string{"c1"},
		},
		{
			name:     "fails closed on unclosed backtick fence through EOF",
			summary:  "Summary:\n```text\nlog\nRestarted 501410382",
			refs:     []Ref{clusterRef},
			wantRefs: []string{"c1"},
		},
		{
			name:     "fails closed on unclosed tilde fence through EOF",
			summary:  "Summary:\n~~~text\nlog\nNotified ch_987654",
			refs:     []Ref{chatRef},
			wantRefs: []string{"ch1"},
		},
		{
			name:     "no false match when digits appear inside larger number or identifier",
			summary:  "Processed 1501499 rows across pre_ch_987654 and ch_98765499.",
			refs:     []Ref{shortNumRef, chatRef},
			wantRefs: nil,
		},
		{
			name:     "detects English prose leak and inline backtick leak",
			summary:  "Restarted cluster `501410382` and notified ch_987654.",
			refs:     []Ref{clusterRef, chatRef},
			wantRefs: []string{"c1", "ch1"},
		},
		{
			name:     "detects leak inside markdown link label even when URL is ignored",
			summary:  "Check [501410382](https://ops.example.com/clusters/501410382) now.",
			refs:     []Ref{clusterRef},
			wantRefs: []string{"c1"},
		},
		{
			name:     "detects CJK-adjacent numeric and alphanumeric leaks",
			summary:  "集群501410382已恢复，已同步到群ch_987654。",
			refs:     []Ref{clusterRef, chatRef},
			wantRefs: []string{"c1", "ch1"},
		},
		{
			name:     "detects CJK leak immediately after fullwidth comma following URL",
			summary:  "查看https://ops.example.com/clusters/501410382，501410382已恢复。",
			refs:     []Ref{clusterRef},
			wantRefs: []string{"c1"},
		},
		{
			name:     "detects later standalone match after earlier embedded number",
			summary:  "Handled 1501499 requests before draining 5014.",
			refs:     []Ref{shortNumRef},
			wantRefs: []string{"c2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := NewHandoff(tc.summary, tc.refs)
			if err != nil {
				t.Fatalf("NewHandoff: %v", err)
			}
			leaked := h.ValidateNoInternalKeyLeak()
			if len(leaked) != len(tc.wantRefs) {
				t.Fatalf("ValidateNoInternalKeyLeak() returned %d refs (%+v), want %v", len(leaked), leaked, tc.wantRefs)
			}
			for i, wantAlias := range tc.wantRefs {
				if leaked[i].Ref() != wantAlias {
					t.Fatalf("leaked[%d].Ref() = %q, want %q", i, leaked[i].Ref(), wantAlias)
				}
			}
		})
	}
}
