package visiblewrite

import (
	"testing"

	"github.com/nwverse/persona/server/internal/entityref"
)

func TestRenderEntityRefAcrossFormats(t *testing.T) {
	both, err := entityref.NewInternalKey(
		"doc_1",
		entityref.KindDoc(),
		"tok_secret_1234",
		entityref.WithDisplayName("Q4 <Plan> & Notes"),
		entityref.WithDisplayURL("https://docs.example.com/d/1?a=1&b=2"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderEntityRef(both, FormatMarkdown); got != "[Q4 <Plan> & Notes](https://docs.example.com/d/1?a=1&b=2)" {
		t.Fatalf("FormatMarkdown = %q", got)
	}
	if got := RenderEntityRef(both, FormatPlain); got != "Q4 <Plan> & Notes (https://docs.example.com/d/1?a=1&b=2)" {
		t.Fatalf("FormatPlain = %q", got)
	}
	wantHTML := `<a href="https://docs.example.com/d/1?a=1&amp;b=2">Q4 &lt;Plan&gt; &amp; Notes</a>`
	if got := RenderEntityRef(both, FormatHTML); got != wantHTML {
		t.Fatalf("FormatHTML = %q, want %q", got, wantHTML)
	}
	if got := RenderEntityRef(both, FormatXMLFragment); got != wantHTML {
		t.Fatalf("FormatXMLFragment = %q, want %q", got, wantHTML)
	}

	// Internal key with display name only must NEVER leak machine key.
	nameOnlyInternal, err := entityref.NewInternalKey(
		"chat_1",
		entityref.KindChat(),
		"ch_opaque_9999",
		entityref.WithDisplayName("Release Room"),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range AllContentFormats() {
		got := RenderEntityRef(nameOnlyInternal, f)
		if got != "Release Room" {
			t.Errorf("nameOnlyInternal(%s) = %q, want %q", f, got, "Release Room")
		}
	}

	// Human reference with display name only appends human ID when not already present.
	nameOnlyHuman, err := entityref.NewHumanReference(
		"pr_42",
		entityref.KindPR(),
		"!42",
		entityref.WithDisplayName("Fix retry jitter"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderEntityRef(nameOnlyHuman, FormatPlain); got != "Fix retry jitter (!42)" {
		t.Fatalf("nameOnlyHuman(plain) = %q", got)
	}

	// URL only: human_reference vs internal_key.
	urlOnlyInternal, err := entityref.NewInternalKey(
		"doc_2",
		entityref.KindDoc(),
		"tok_opaque_5555",
		entityref.WithDisplayURL("https://docs.example.com/d/2"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderEntityRef(urlOnlyInternal, FormatPlain); got != "unnamed doc (https://docs.example.com/d/2)" {
		t.Fatalf("urlOnlyInternal(plain) = %q", got)
	}
	if got := RenderEntityRef(urlOnlyInternal, FormatHTML); got != `<a href="https://docs.example.com/d/2">unnamed doc</a>` {
		t.Fatalf("urlOnlyInternal(html) = %q", got)
	}

	urlOnlyHuman, err := entityref.NewHumanReference(
		"pr_7",
		entityref.KindPR(),
		"7",
		entityref.WithDisplayURL("https://git.example.com/org/repo/merge_requests/7"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderEntityRef(urlOnlyHuman, FormatPlain); got != "pr 7 (https://git.example.com/org/repo/merge_requests/7)" {
		t.Fatalf("urlOnlyHuman(plain) = %q", got)
	}

	// Neither name nor URL: explicit anti-hallucination fallback.
	bareInternal, err := entityref.NewInternalKey("task_1", entityref.KindTask(), "tk_8888")
	if err != nil {
		t.Fatal(err)
	}
	if got := RenderEntityRef(bareInternal, FormatPlain); got != "unnamed task, id tk_8888" {
		t.Fatalf("bareInternal(plain) = %q", got)
	}
	if got := RenderEntityRef(bareInternal, FormatHTML); got != "unnamed task, id tk_8888" {
		t.Fatalf("bareInternal(html) = %q", got)
	}

	// Invalid Ref renders empty string.
	if got := RenderEntityRef(entityref.Ref{}, FormatPlain); got != "" {
		t.Fatalf("invalid Ref rendered %q, want empty", got)
	}
}

func TestIsSafeHTTPURLRejectsDangerousSchemes(t *testing.T) {
	for _, good := range []string{
		"https://git.example.com/org/repo/merge_requests/295",
		"http://docs.example.com/spec",
	} {
		if !IsSafeHTTPURL(good) {
			t.Errorf("IsSafeHTTPURL(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"data:text/html,<b>hi</b>",
		"file:///etc/passwd",
		"vbscript:msgbox(1)",
		"https://docs.example.com/has space",
		"https://docs.example.com/\u202eabc",
		"https:///missing-host",
		"\nhttps://docs.example.com/leading-newline",
		"https://docs.example.com/trailing-cr\r",
		"https://user:pass@docs.example.com/phish",
		"https://admin@docs.example.com/phish",
	} {
		if IsSafeHTTPURL(bad) {
			t.Errorf("IsSafeHTTPURL(%q) = true, want false", bad)
		}
	}

	// normalizeURLKey canonicalizes scheme/host case while preserving path case.
	if got, want := normalizeURLKey("HTTPS://DOCS.Example.COM/Path/Case/"), "https://docs.example.com/Path/Case"; got != want {
		t.Errorf("normalizeURLKey = %q, want %q", got, want)
	}
	if got := escapeMarkdownText("Release [v1] \\ notes"); got != `Release \[v1\] \\ notes` {
		t.Errorf("escapeMarkdownText = %q", got)
	}
}
