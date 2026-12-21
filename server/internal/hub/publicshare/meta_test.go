package publicshare

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInjectPageMeta(t *testing.T) {
	baseHTML := []byte(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="referrer" content="no-referrer" />
    <meta name="robots" content="noindex, noarchive" />
    <title>Persona</title>
    <meta property="og:title" content="Old default" />
    <meta name="twitter:title" content="Old default" />
  </head>
  <body><main id="viewer"></main></body>
</html>`)

	// Hostile characters and regex $1 sequences must be safely HTML-escaped and kept literal.
	got := string(InjectPageMeta(baseHTML, "  Fix $1 & <script>\"alert\"</script>\n\tnow  "))
	if !strings.Contains(got, `<title>Fix $1 &amp; &lt;script&gt;&#34;alert&#34;&lt;/script&gt; now — Persona</title>`) {
		t.Fatalf("unexpected document title: %s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="Fix $1 &amp; &lt;script&gt;&#34;alert&#34;&lt;/script&gt; now" />`) {
		t.Fatalf("missing escaped og:title: %s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:title" content="Fix $1 &amp; &lt;script&gt;&#34;alert&#34;&lt;/script&gt; now" />`) {
		t.Fatalf("missing escaped twitter:title: %s", got)
	}
	if !strings.Contains(got, `<meta property="og:description" content="A shared read-only conversation on Persona." />`) ||
		!strings.Contains(got, `<meta name="twitter:card" content="summary" />`) ||
		!strings.Contains(got, `<meta name="robots" content="noindex, noarchive" />`) ||
		!strings.Contains(got, `<meta name="referrer" content="no-referrer" />`) {
		t.Fatalf("missing required social/security meta tags: %s", got)
	}
	if strings.Contains(got, "<script>") || strings.Contains(got, "Old default") {
		t.Fatalf("unescaped or duplicate meta remained: %s", got)
	}

	// Empty title falls back cleanly to generic preview metadata.
	fallback := string(InjectPageMeta(baseHTML, "   \n\t "))
	if !strings.Contains(fallback, `<title>Persona</title>`) ||
		!strings.Contains(fallback, `<meta property="og:title" content="Shared conversation" />`) ||
		!strings.Contains(fallback, `<meta name="twitter:title" content="Shared conversation" />`) {
		t.Fatalf("unexpected fallback metadata: %s", fallback)
	}
}

func TestInjectPageMetaUnicodeCaseFold(t *testing.T) {
	baseHTML := []byte(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <title>Persona</title>
  </head>
  <body><main id="viewer"></main></body>
</html>`)

	upperHeadHTML := []byte(`<!doctype html>
<html lang="en">
  <HEAD>
    <meta charset="UTF-8" />
    <title>Persona</title>
  </HEAD>
  <body><main id="viewer"></main></body>
</html>`)

	cases := []struct {
		name     string
		doc      []byte
		title    string
		headTag  string
		wantBody string
	}{
		{
			name:     "expanding_runes_do_not_panic_past_doc_end",
			doc:      baseHTML,
			title:    strings.Repeat("Ⱥ", 60),
			headTag:  "</head>",
			wantBody: `<body><main id="viewer"></main></body>`,
		},
		{
			name:     "expanding_runes_do_not_inject_into_body",
			doc:      baseHTML,
			title:    strings.Repeat("Ⱥ", 10),
			headTag:  "</head>",
			wantBody: `<body><main id="viewer"></main></body>`,
		},
		{
			name:     "shrinking_turkish_dotted_I_does_not_corrupt_title",
			doc:      baseHTML,
			title:    "İstanbul " + strings.Repeat("İ", 20),
			headTag:  "</head>",
			wantBody: `<body><main id="viewer"></main></body>`,
		},
		{
			name:     "shrinking_kelvin_sign_preserves_utf8_and_title",
			doc:      baseHTML,
			title:    strings.Repeat("K", 10),
			headTag:  "</head>",
			wantBody: `<body><main id="viewer"></main></body>`,
		},
		{
			name:     "uppercase_closing_head_tag_with_turkish_I",
			doc:      upperHeadHTML,
			title:    "İstanbul " + strings.Repeat("İ", 15),
			headTag:  "</HEAD>",
			wantBody: `<body><main id="viewer"></main></body>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(InjectPageMeta(tc.doc, tc.title))
			if !utf8.ValidString(got) {
				t.Fatalf("output contains invalid UTF-8: %q", got)
			}
			wantTitle := "<title>" + tc.title + " — Persona</title>"
			if !strings.Contains(got, wantTitle) {
				t.Fatalf("title tag corrupted; want %q in:\n%s", wantTitle, got)
			}
			if !strings.Contains(got, tc.wantBody) {
				t.Fatalf("body corrupted; want %q in:\n%s", tc.wantBody, got)
			}
			ogIdx := strings.Index(got, `<meta property="og:title"`)
			headCloseIdx := strings.Index(got, tc.headTag)
			if ogIdx < 0 || headCloseIdx < 0 || ogIdx > headCloseIdx {
				t.Fatalf("og:title (idx=%d) must be injected before %s (idx=%d):\n%s", ogIdx, tc.headTag, headCloseIdx, got)
			}
			titleCloseIdx := strings.Index(got, "</title>")
			if titleCloseIdx < 0 || ogIdx < titleCloseIdx {
				t.Fatalf("og:title (idx=%d) must appear after </title> (idx=%d):\n%s", ogIdx, titleCloseIdx, got)
			}
		})
	}
}
