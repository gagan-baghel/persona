package extmgr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/lark"
)

func TestLarkDocsLinkReadsTheWholeDocxOrWiki(t *testing.T) {
	for _, tc := range []struct{ in, link, kind, token string }{
		{"https://example.feishu.cn/docx/AbC123", "https://example.feishu.cn/docx/AbC123", "docx", "AbC123"},
		// A `#share-…` fragment reads one passage, a query is the page's: neither reaches lark-cli.
		{" https://Example.LarkOffice.com/docx/AbC123?from=im#share-Xyz ", "https://example.larkoffice.com/docx/AbC123", "docx", "AbC123"},
		{"http://example.larksuite.com/wiki/W1/", "https://example.larksuite.com/wiki/W1", "wiki", "W1"},
	} {
		link, kind, token, err := larkDocsLink(tc.in)
		if err != nil || link != tc.link || kind != tc.kind || token != tc.token {
			t.Fatalf("%q: %q %q %q %v", tc.in, link, kind, token, err)
		}
	}
	for _, in := range []string{"https://example.feishu.cn/sheets/S1", "https://example.feishu.cn/base/B1", "https://example.feishu.cn/docs/D1"} {
		if _, _, _, err := larkDocsLink(in); err != errLarkDocsUnsupported {
			t.Fatalf("%q: %v, want unsupported", in, err)
		}
	}
	for _, in := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "https://notfeishu.cn/docx/A1",
		"https://user:@example.feishu.cn/docx/A1", "https://example.feishu.cn/docx/A1/extra", "--profile=other",
		"https://example.com/docx/A1", "https://example.feishu.cn/docx/A%2F1"} {
		if _, _, _, err := larkDocsLink(in); err == nil || err == errLarkDocsUnsupported {
			t.Fatalf("%q: %v, want refused", in, err)
		}
	}
}

// What lark-cli 1.0.100 writes for a docx (`docs +fetch --doc-format xml`), its tags and their nesting.
const larkDocsSampleXML = `<title>Notes &amp; plans</title>` +
	`<callout emoji="x"><p><b>Author: </b><cite type="user" user-id="ou_1" user-name="Example Person"></cite></p>` +
	`<blockquote><p>a quote</p></blockquote></callout>` +
	`<h2>Contents</h2><h7>Deep</h7>` +
	`<ul><li><a href="https://example.feishu.cn/docx/A1#share-B">first</a></li><li>second<ol><li seq="3" seq-marker="3. ">inner</li></ol></li></ul>` +
	`<p>line one<br/>line two <em>em</em> <cite doc-id="D1" file-type="docx" title="Other doc" type="doc"></cite></p><p></p>` +
	`<table><colgroup><col/></colgroup><thead><tr><th><p>H</p></th></tr></thead><tbody><tr><td><p>cell</p></td></tr></tbody></table>` +
	`<grid><column width-ratio="0.5"><img name="image.png" alt="x" src="TOKEN"/></column></grid>` +
	`<hr/><whiteboard token="W1"></whiteboard><pre lang="go"><code>fmt.Println(1)</code></pre><a href="javascript:x()">loose</a>`

func TestLarkDocsTreeConvertsDocxXML(t *testing.T) {
	title, root, partial, err := larkDocsTree(larkDocsSampleXML, "https://example.feishu.cn")
	if err != nil || title != "Notes & plans" || partial {
		t.Fatalf("title %q partial %v err %v", title, partial, err)
	}
	var types []string
	for _, n := range root.Content {
		types = append(types, n.Type)
	}
	want := []string{"callout", "heading", "heading", "bulletList", "paragraph", "table", "columns", "horizontalRule", "whiteboard", "codeBlock", "paragraph"}
	if !slices.Equal(types, want) {
		t.Fatalf("blocks %v, want %v", types, want)
	}
	// The gateway's shapes (iOS FeishuDocRenderer): a callout with its emoji, a person as a user mention.
	callout := root.Content[0].Content
	person := callout[0].Content[1]
	if root.Content[0].Attrs["emoji"] != "x" || callout[0].Type != "paragraph" || person.Type != "mention" ||
		person.Attrs["kind"] != "user" || person.Attrs["label"] != "Example Person" || person.Attrs["userId"] != "ou_1" ||
		callout[0].Content[0].Marks[0].Type != "bold" || callout[1].Type != "blockquote" {
		t.Fatalf("callout: %s", larkDocsJSON(root.Content[0]))
	}
	if root.Content[1].Attrs["level"] != 2 || root.Content[2].Attrs["level"] != 6 {
		t.Fatalf("heading levels: %s %s", larkDocsJSON(root.Content[1]), larkDocsJSON(root.Content[2]))
	}
	list := root.Content[3]
	first := list.Content[0].Content[0].Content[0]
	if first.Text != "first" || first.Marks[0].Type != "link" || first.Marks[0].Attrs["href"] != "https://example.feishu.cn/docx/A1#share-B" {
		t.Fatalf("link: %s", larkDocsJSON(list))
	}
	inner := list.Content[1].Content[1]
	if inner.Type != "orderedList" || inner.Attrs["start"] != 3 || inner.Content[0].Content[0].Content[0].Text != "inner" {
		t.Fatalf("nested list: %s", larkDocsJSON(list))
	}
	p := root.Content[4].Content
	// A reference to another document: a doc mention linking to it on the read document's host.
	if doc := p[len(p)-1]; p[1].Type != "hardBreak" || doc.Type != "mention" || doc.Attrs["kind"] != "doc" ||
		doc.Attrs["label"] != "Other doc" || doc.Attrs["href"] != "https://example.feishu.cn/docx/D1" {
		t.Fatalf("paragraph: %s", larkDocsJSON(root.Content[4]))
	}
	table := root.Content[5]
	if table.Content[0].Content[0].Type != "tableHeader" || table.Content[1].Content[0].Content[0].Content[0].Text != "cell" {
		t.Fatalf("table: %s", larkDocsJSON(table))
	}
	if img := root.Content[6].Content[0].Content[0]; img.Type != "image" || img.Attrs["src"] != nil || img.Attrs["alt"] != "x" {
		t.Fatalf("image (no media route, no src): %s", larkDocsJSON(root.Content[6]))
	}
	if code := root.Content[9]; code.Attrs["language"] != "go" || code.Content[0].Text != "fmt.Println(1)" {
		t.Fatalf("code: %s", larkDocsJSON(code))
	}
	// A script link keeps its text and loses the link.
	if loose := root.Content[10].Content[0]; loose.Text != "loose" || len(loose.Marks) != 0 {
		t.Fatalf("script link: %s", larkDocsJSON(root.Content[10]))
	}
}

func TestLarkDocsTreeStopsAtTheReadersLimits(t *testing.T) {
	// Paragraphs (a block and a text run each) and dividers (a block alone): either way the tree stays within the
	// Android reader's 10 000 blocks (parseLarkDocument), cut and marked partial, so the reader shows what came.
	for _, xml := range []string{strings.Repeat("<p>x</p>", larkDocsMaxNodes), strings.Repeat("<hr/>", larkDocsMaxNodes)} {
		_, root, partial, err := larkDocsTree(xml, "")
		// The document root is a block for the reader too.
		if blocks := larkDocsBlocks(root); err != nil || !partial || blocks != larkDocsMaxBlocks+1 || blocks > 10000 {
			t.Fatalf("%s…: partial %v, %d blocks, err %v", xml[:8], partial, blocks, err)
		}
	}
	deep := strings.Repeat("<blockquote>", 100) + "<p>bottom</p>" + strings.Repeat("</blockquote>", 100)
	_, root, _, err := larkDocsTree(deep, "")
	if err != nil {
		t.Fatal(err)
	}
	depth := 0
	for n := root; len(n.Content) > 0; n = n.Content[0] {
		depth++
	}
	if depth > larkDocsMaxDepth+3 || !strings.Contains(string(larkDocsJSON(root)), "bottom") {
		t.Fatalf("depth %d: %s", depth, larkDocsJSON(root))
	}
}

// larkDocsBlocks counts the nodes the Android reader visits as blocks: all but text runs, mentions and line breaks.
func larkDocsBlocks(n *larkDocsNode) int {
	count := 0
	if n.Type != "text" && n.Type != "mention" && n.Type != "hardBreak" {
		count = 1
	}
	for _, ch := range n.Content {
		count += larkDocsBlocks(ch)
	}
	return count
}

func TestLarkDocsTreeKeepsALineThatIsOnlyAMention(t *testing.T) {
	_, root, _, err := larkDocsTree(`<p><cite type="user" user-id="ou_1" user-name="Example Person"></cite></p>`+
		`<p><cite doc-id="D1" file-type="docx" title="Other doc" type="doc"></cite></p>`, "https://example.feishu.cn")
	if err != nil || len(root.Content) != 2 || root.Content[0].Content[0].Attrs["kind"] != "user" ||
		root.Content[1].Content[0].Attrs["kind"] != "doc" {
		t.Fatalf("%s %v", larkDocsJSON(root), err)
	}
}

func larkDocsJSON(n *larkDocsNode) []byte {
	raw, _ := json.Marshal(n)
	return raw
}

// larkDocsManager is a manager whose lark-cli (larkDocsBin) is a fake running body, its arguments in the returned file.
func larkDocsManager(t *testing.T, body string) (*Manager, string) {
	t.Helper()
	needsLarkCLI(t)
	args := filepath.Join(t.TempDir(), "args")
	bin, _ := fakeLarkCLI(t, `printf '%s\n' "$@" > '`+args+"'\n"+body)
	larkDocsUse(t, bin)
	return newTestManager(t), args
}

func larkDocsUse(t *testing.T, bin string) {
	prev := larkDocsBin
	larkDocsBin = bin
	t.Cleanup(func() { larkDocsBin = prev })
}

func larkDocsGet(h *Manager, query string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/lark/raw/documents/read?"+query, nil))
	return rec
}

func TestLarkDocsReadAnswersTheReadersTree(t *testing.T) {
	out, _ := json.Marshal(map[string]any{"ok": true, "identity": "user", "data": map[string]any{"document": map[string]any{
		"document_id": "DocToken", "revision_id": 3, "content": larkDocsSampleXML}}})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.json"), out, 0o600); err != nil {
		t.Fatal(err)
	}
	h, args := larkDocsManager(t, "cat '"+filepath.Join(dir, "out.json")+"'")
	rec := larkDocsGet(h, "format=json&url="+url.QueryEscape("https://example.feishu.cn/wiki/W1?from=x#share-Y"))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got struct {
		Type, Token, Title, URL string
		Content                 struct{ Type string }
		Outline                 []any
		Partial, IsBase         bool
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "wiki" || got.Token != "DocToken" || got.Title != "Notes & plans" || got.URL != "https://example.feishu.cn/wiki/W1" ||
		got.Content.Type != "doc" || got.Outline == nil || got.Partial || got.IsBase {
		t.Fatalf("answer %+v", got)
	}
	raw, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, want := range []string{"docs", "+fetch", "--doc=https://example.feishu.cn/wiki/W1", "--doc-format=xml", "--as", "user"} {
		if !slices.Contains(argv, want) {
			t.Fatalf("argv %q lacks %q", argv, want)
		}
	}
	if slices.Contains(argv, "--profile") {
		t.Fatalf("lark-cli's default identity reads, no profile named: %q", argv)
	}
}

func TestLarkDocsReadKeepsLarkCLIsOutputToItself(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
		status           int
	}{
		{"signed out", `echo '{"ok":false,"error":{"type":"authentication","subtype":"not_logged_in","message":"t-EXAMPLE-SECRET-TOKEN"}}' >&2; exit 1`,
			"lark_not_logged_in", http.StatusBadGateway},
		{"no permission", `echo '{"ok":false,"error":{"type":"permission","subtype":"permission_denied","message":"/home/example/.lark-cli"}}' >&2; exit 1`,
			"lark_missing_permission", http.StatusForbidden},
		{"failed", `echo 'the reply text itself' >&2; exit 3`, "lark_cli_failed", http.StatusBadGateway},
		{"not a document", `echo '{"ok":true,"data":{}}'`, "lark_cli_failed", http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := larkDocsManager(t, tc.body)
			rec := larkDocsGet(h, "url="+url.QueryEscape("https://example.feishu.cn/docx/A1"))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
			for _, secret := range inboxSendSecrets {
				if strings.Contains(rec.Body.String(), secret) {
					t.Fatalf("answer carries %q: %s", secret, rec.Body)
				}
			}
		})
	}
}

func TestLarkDocsReadTimesOut(t *testing.T) {
	prev := larkDocsTimeout
	larkDocsTimeout = 300 * time.Millisecond
	t.Cleanup(func() { larkDocsTimeout = prev })
	h, _ := larkDocsManager(t, "sleep 5")
	start := time.Now()
	rec := larkDocsGet(h, "url="+url.QueryEscape("https://example.feishu.cn/docx/A1"))
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "lark_cli_timeout") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("waited %v for a 300ms timeout", time.Since(start))
	}
}

func TestLarkDocsReadRefusesWhatItCannotRead(t *testing.T) {
	h, args := larkDocsManager(t, "echo should-not-run")
	for _, tc := range []struct {
		query, code string
		status      int
	}{
		{"format=markdown&url=" + url.QueryEscape("https://example.feishu.cn/docx/A1"), "DOCUMENT_FORMAT_UNSUPPORTED", http.StatusUnprocessableEntity},
		{"url=" + url.QueryEscape("https://example.feishu.cn/sheets/S1"), "DOCUMENT_FORMAT_UNSUPPORTED", http.StatusUnprocessableEntity},
		{"url=" + url.QueryEscape("https://example.com/docx/A1"), "", http.StatusBadRequest},
		{"format=html&url=" + url.QueryEscape("https://example.feishu.cn/docx/A1"), "", http.StatusBadRequest},
	} {
		rec := larkDocsGet(h, tc.query)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
			t.Fatalf("%s: %d %s", tc.query, rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(args); err == nil {
		t.Fatal("lark-cli ran for a refused request")
	}
}

// larkDocsFakeCLI is a lark-cli that answers --version and prints out (a docs +fetch answer) otherwise, each call's
// arguments a line of the returned file.
func larkDocsFakeCLI(t *testing.T, out string) (bin, calls string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.json"), []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	calls = filepath.Join(dir, "calls")
	bin, _ = fakeLarkCLI(t, `echo "$*" >> '`+calls+`'
case "$*" in *--version*) echo "lark-cli version 1.0.100" ;; *) cat '`+filepath.Join(dir, "out.json")+`' ;; esac`)
	return bin, calls
}

const larkDocsSmallAnswer = `{"ok":true,"data":{"document":{"document_id":"A1","content":"<title>T</title><p>body</p>"}}}`

// lark_docs follows whether lark-cli runs here (its version, never its sign-in); the chats' features stay the Lark
// gateway extension's.
func TestLarkDocsFeatureFollowsLarkCLI(t *testing.T) {
	needsLarkCLI(t)
	h := newTestManager(t)
	larkDocsUse(t, "lark-cli-not-installed-for-this-test")
	h.probeLarkDocs(t.Context())
	if slices.Contains(h.features(), larkDocsFeature) {
		t.Fatal("lark_docs without lark-cli")
	}
	if rec := larkDocsGet(h, "url="+url.QueryEscape("https://example.feishu.cn/docx/A1")); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "lark_cli_unavailable") {
		t.Fatalf("without lark-cli: %d %s", rec.Code, rec.Body)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	bin, _ := fakeLarkCLI(t, `echo "$*" >> '`+calls+`'; echo "lark-cli version 1.0.100"`)
	larkDocsUse(t, bin)
	h.probeLarkDocs(t.Context())
	got := h.features()
	if !slices.Contains(got, larkDocsFeature) || slices.Contains(got, "lark") || slices.Contains(got, "lark_attachments") {
		t.Fatalf("features %v", got)
	}
	if raw, _ := os.ReadFile(calls); strings.TrimSpace(string(raw)) != "--version" {
		t.Fatalf("the probe ran %q", raw)
	}
}

// A configured lark.cli.bin (a command name or an absolute path) is the lark-cli lark_docs probes and reads with, as the
// manager's other lark-cli calls do.
func TestLarkDocsRunsTheConfiguredLarkCLI(t *testing.T) {
	needsLarkCLI(t)
	h := newTestManager(t)
	larkDocsUse(t, "lark-cli-not-installed-for-this-test")
	bin, calls := larkDocsFakeCLI(t, larkDocsSmallAnswer)
	h.cfg.Lark.CLI = &lark.CLIConfig{Bin: bin}
	h.probeLarkDocs(t.Context())
	if !slices.Contains(h.features(), larkDocsFeature) {
		t.Fatalf("features %v without the configured lark-cli", h.features())
	}
	if rec := larkDocsGet(h, "format=json&url="+url.QueryEscape("https://example.feishu.cn/docx/A1")); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"title":"T"`) {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	if raw, _ := os.ReadFile(calls); !strings.Contains(string(raw), "docs +fetch") {
		t.Fatalf("the configured lark-cli ran %q", raw)
	}
}

func TestLarkDocsTreeKeepsAnUnlinkableReferenceAsText(t *testing.T) {
	// No host to link on, or a kind of file it has no path for: the title as text.
	for _, tc := range []struct{ xml, origin string }{
		{`<p><cite doc-id="D1" file-type="docx" title="Other doc" type="doc"></cite></p>`, ""},
		{`<p><cite doc-id="D1" file-type="unknown" title="Other doc" type="doc"></cite></p>`, "https://example.feishu.cn"},
	} {
		_, root, _, err := larkDocsTree(tc.xml, tc.origin)
		if n := root.Content[0].Content[0]; err != nil || n.Type != "text" || n.Text != "Other doc" {
			t.Fatalf("%s: %s %v", tc.xml, larkDocsJSON(root), err)
		}
	}
	if got := larkDocsOrigin("https://example.feishu.cn/wiki/W1?from=x"); got != "https://example.feishu.cn" {
		t.Fatalf("origin %q", got)
	}
}
