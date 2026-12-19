package extmgr

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/cliport"
	"github.com/nwverse/persona/server/internal/cliwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// The native document reader on the user's own lark-cli (#22873): a hub without the Lark gateway extension still reads a
// Feishu document for the apps' reader, through the lark-cli on the manager's machine, as its default user, when the
// user taps a document link. It is there wherever lark-cli runs, and brings nothing else of lark-cli (no connector,
// Inbox, knowledge base or assistant tools, no profile set up). Only the read is here; the gateway's other document
// routes (details, comments, media) stay the extension's. When an extension takes the `lark` prefix
// (migratablePrefixes), its route wins and this one is never reached.

// larkDocsFeature is announced while this manager can read a document through lark-cli.
const larkDocsFeature = "lark_docs"

// larkDocsReadRoute is the reader's request (extwire.Routes), with the gateway's path and answer.
const larkDocsReadRoute = "GET /api/v1/lark/raw/documents/read"

// larkDocsTimeout bounds one read: a long document takes lark-cli a few seconds.
var larkDocsTimeout = 30 * time.Second

// larkDocsProbeEvery is how long whether lark-cli runs here holds before it is asked again.
var larkDocsProbeEvery = 10 * time.Minute

const (
	larkDocsMaxNodes  = 20000 // every node, the text runs too: what one answer carries
	larkDocsMaxBlocks = 9000  // block-level nodes: the Android reader refuses a tree past 10 000 (parseLarkDocument)
	larkDocsMaxDepth  = 32    // the readers refuse a tree past 40 levels
)

var (
	larkDocsDomains = []string{"feishu.cn", "larksuite.com", "larkoffice.com"}
	larkDocsPath    = lazyre.New(`^/(docx|wiki)/([A-Za-z0-9]+)/?$`)
	larkDocsOther   = lazyre.New(`^/(docs|doc|sheets|base|mindnotes|slides|file)/[^/]+`)
)

// larkDocsBin is the lark-cli the read runs when lark.cli.bin names none (looked up as that bin is); tests point it at a
// fake.
var larkDocsBin = "lark-cli"

// larkDocsEnabled reports whether documents may be read through lark-cli: the lark module is on.
func (h *Manager) larkDocsEnabled() bool {
	return h != nil && h.cfg != nil && cliport.Available(h.modules())
}

// larkDocsOn reports whether the manager announces lark_docs: enabled, and lark-cli runs here as last found
// (larkDocsProbe). It never waits for lark-cli, nor asks it about its sign-in: a stale answer starts a new probe, whose
// change goes to the hub in a new report.
func (h *Manager) larkDocsOn() bool {
	if !h.larkDocsEnabled() {
		return false
	}
	p := &h.larkDocs
	p.mu.Lock()
	found, stale := p.found, !p.probing && (p.at.IsZero() || time.Since(p.at) > larkDocsProbeEvery)
	if stale {
		p.probing = true
	}
	p.mu.Unlock()
	if stale {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			h.probeLarkDocs(ctx)
		}()
	}
	return found
}

// larkDocsProbe is whether lark-cli runs on the manager's machine (`lark-cli --version`: no sign-in, no network).
type larkDocsProbe struct {
	mu      sync.Mutex
	found   bool
	probing bool
	at      time.Time
}

// probeLarkDocs asks lark-cli for its version and keeps whether it answered.
func (h *Manager) probeLarkDocs(ctx context.Context) {
	_, err := cliport.NewRunner(cliwire.Config{Bin: h.larkDocsCLI(), Timeout: 15 * time.Second}).Version(ctx)
	h.larkDocsFound(err == nil)
}

// larkDocsCLI is the lark-cli the manager's other lark-cli calls run: lark.cli.bin, or larkDocsBin when none is configured.
func (h *Manager) larkDocsCLI() string {
	if c := h.cfg.Lark.CLI; c != nil {
		return cmp.Or(c.Bin, larkDocsBin)
	}
	return larkDocsBin
}

// larkDocsFound keeps whether lark-cli runs here and tells the hub when that changed.
func (h *Manager) larkDocsFound(found bool) {
	p := &h.larkDocs
	p.mu.Lock()
	changed := p.found != found
	p.found, p.probing, p.at = found, false, time.Now()
	p.mu.Unlock()
	if changed {
		h.sendReport()
	}
}

func (h *Manager) larkDocsRoutes(api *http.ServeMux) {
	api.HandleFunc(larkDocsReadRoute, h.getLarkDocument)
}

// getLarkDocument is GET /api/v1/lark/raw/documents/read?url=&format=json: the document as the gateway's JSON tree.
func (h *Manager) getLarkDocument(w http.ResponseWriter, r *http.Request) {
	if !h.larkDocsEnabled() {
		writeErrCode(w, http.StatusNotFound, "lark_docs_unavailable", errors.New("documents are not read on this hub"))
		return
	}
	switch r.URL.Query().Get("format") {
	case "", "json":
	case "markdown":
		// Its Markdown carries DocxXML the apps would show as is: the apps read the tree instead.
		writeErrCode(w, http.StatusUnprocessableEntity, "DOCUMENT_FORMAT_UNSUPPORTED", errors.New("only format=json is read here"))
		return
	default:
		writeErr(w, http.StatusBadRequest, errors.New("format must be json"))
		return
	}
	link, kind, token, err := larkDocsLink(r.URL.Query().Get("url"))
	if err != nil {
		code := ""
		status := http.StatusBadRequest
		if errors.Is(err, errLarkDocsUnsupported) {
			code, status = "DOCUMENT_FORMAT_UNSUPPORTED", http.StatusUnprocessableEntity
		}
		writeErrCode(w, status, code, err)
		return
	}
	out, err := h.fetchLarkDocument(r.Context(), link)
	if err == nil || cliwire.KindOf(err) == cliwire.KindNotInstalled {
		h.larkDocsFound(err == nil)
	}
	if err != nil {
		status, code := larkDocsFailure(err)
		h.logf("lark docs read: %s", code)
		writeErrCode(w, status, code, errors.New(larkDocsMessage(code)))
		return
	}
	doc, err := larkDocsAnswer(out, link, kind, token)
	if err != nil {
		h.logf("lark docs read: %v", err)
		writeErrCode(w, http.StatusBadGateway, "lark_cli_failed", errors.New(larkDocsMessage("lark_cli_failed")))
		return
	}
	writeJSON(w, doc)
}

var errLarkDocsUnsupported = errors.New("this kind of Feishu document is not read here")

// larkDocsLink is the document [raw] names, as lark-cli reads it whole: an http(s) docx or wiki link on a Feishu / Lark
// domain, without its query or fragment (a `#share-…` fragment would read one passage only).
func larkDocsLink(raw string) (link, kind, token string, err error) {
	u, perr := url.Parse(strings.TrimSpace(raw))
	if perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Hostname() == "" {
		return "", "", "", errors.New("url must be a Feishu document link")
	}
	host := strings.ToLower(u.Hostname())
	ok := false
	for _, d := range larkDocsDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			ok = true
		}
	}
	if !ok {
		return "", "", "", errors.New("url must be a Feishu document link")
	}
	m := larkDocsPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		if larkDocsOther.MatchString(u.EscapedPath()) {
			return "", "", "", errLarkDocsUnsupported
		}
		return "", "", "", errors.New("url must be a Feishu document link")
	}
	return "https://" + host + "/" + m[1] + "/" + m[2], m[1], m[2], nil
}

// fetchLarkDocument runs `docs +fetch` on link as lark-cli's default user and returns its JSON output.
func (h *Manager) fetchLarkDocument(ctx context.Context, link string) ([]byte, error) {
	return cliport.NewRunner(cliwire.Config{Bin: h.larkDocsCLI(), Timeout: larkDocsTimeout}).
		Run(ctx, "docs", "+fetch", "--doc="+link, "--doc-format=xml")
}

// larkDocsFailure is the status and code for a failed read; the CLI's own output never leaves here.
func larkDocsFailure(err error) (int, string) {
	switch cliwire.KindOf(err) {
	case cliwire.KindNotInstalled, cliwire.KindUnsupportedVersion:
		return http.StatusServiceUnavailable, "lark_cli_unavailable"
	case cliwire.KindNotLoggedIn, cliwire.KindExpired:
		return http.StatusBadGateway, "lark_not_logged_in"
	case cliwire.KindMissingPermission:
		return http.StatusForbidden, "lark_missing_permission"
	case cliwire.KindRateLimited:
		return http.StatusTooManyRequests, "lark_rate_limited"
	case cliwire.KindTimeout:
		return http.StatusGatewayTimeout, "lark_cli_timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout, "lark_cli_timeout"
	}
	return http.StatusBadGateway, "lark_cli_failed"
}

func larkDocsMessage(code string) string {
	switch code {
	case "lark_cli_unavailable":
		return "lark-cli is not available on the hub"
	case "lark_not_logged_in":
		return "lark-cli is not signed in to Feishu"
	case "lark_missing_permission":
		return "lark-cli may not read this document"
	case "lark_rate_limited":
		return "Feishu is rate limiting lark-cli"
	case "lark_cli_timeout":
		return "lark-cli took too long to read the document"
	}
	return "lark-cli could not read the document"
}

// larkDocsAnswer is the gateway's `documents/read?format=json` answer for lark-cli's output.
func larkDocsAnswer(out []byte, link, kind, token string) (*larkDocsDocument, error) {
	var res struct {
		OK   *bool `json:"ok"`
		Data struct {
			Document *struct {
				Content    string `json:"content"`
				DocumentID string `json:"document_id"`
			} `json:"document"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, errors.New("invalid docs +fetch output")
	}
	if (res.OK != nil && !*res.OK) || res.Data.Document == nil {
		return nil, errors.New("docs +fetch returned no document")
	}
	title, root, partial, err := larkDocsTree(res.Data.Document.Content, larkDocsOrigin(link))
	if err != nil {
		return nil, err
	}
	if id := res.Data.Document.DocumentID; id != "" {
		token = id
	}
	return &larkDocsDocument{Type: kind, Token: token, Title: title, URL: link, Content: root, Outline: []struct{}{},
		Partial: partial}, nil
}

// larkDocsDocument is the gateway's document answer: lark-cli has no outline, so it is always empty, and a docx or a
// wiki page is never a Base.
type larkDocsDocument struct {
	Type    string        `json:"type"`
	Token   string        `json:"token"`
	Title   string        `json:"title"`
	URL     string        `json:"url"`
	Content *larkDocsNode `json:"content"`
	Outline []struct{}    `json:"outline"`
	Partial bool          `json:"partial"`
	IsBase  bool          `json:"isBase"`
}

// larkDocsNode is one node of the reader's ProseMirror-style tree.
type larkDocsNode struct {
	Type    string          `json:"type"`
	Attrs   map[string]any  `json:"attrs,omitempty"`
	Content []*larkDocsNode `json:"content,omitempty"`
	Marks   []larkDocsMark  `json:"marks,omitempty"`
	Text    string          `json:"text,omitempty"`
}

type larkDocsMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// larkDocsElement is one DocxXML element: its children are *larkDocsElement or string.
type larkDocsElement struct {
	name     string
	attrs    map[string]string
	children []any
}

func (e *larkDocsElement) attr(k string) string { return e.attrs[k] }

// larkDocsParse reads DocxXML (HTML-like: unclosed void elements, HTML entities) into its elements.
func larkDocsParse(content string) (*larkDocsElement, error) {
	d := xml.NewDecoder(strings.NewReader("<root>" + content + "</root>"))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	var root *larkDocsElement // the <root> wrapped around the content
	var stack []*larkDocsElement
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("invalid document XML")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := &larkDocsElement{name: strings.ToLower(t.Name.Local), attrs: map[string]string{}}
			for _, a := range t.Attr {
				e.attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			if root == nil {
				root = e
			} else if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.children = append(top.children, e)
			}
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.children = append(top.children, string(bytes.Clone(t)))
			}
		}
	}
	if root == nil {
		return nil, errors.New("invalid document XML")
	}
	return root, nil
}

// larkDocsTree is the document's title and its tree; partial when it was cut to the readers' limits.
func larkDocsTree(content, origin string) (title string, root *larkDocsNode, partial bool, err error) {
	parsed, err := larkDocsParse(content)
	if err != nil {
		return "", nil, false, err
	}
	c := &larkDocsConv{origin: origin}
	var body []any
	for _, ch := range parsed.children {
		if e, ok := ch.(*larkDocsElement); ok && e.name == "title" {
			if title == "" {
				title = strings.TrimSpace(larkDocsText(e))
			}
			continue
		}
		body = append(body, ch)
	}
	root = &larkDocsNode{Type: "doc", Content: c.blocks(body, 0)}
	if root.Content == nil {
		root.Content = []*larkDocsNode{}
	}
	return title, root, c.cut, nil
}

type larkDocsConv struct {
	nodes      int
	blockCount int
	cut        bool
	// origin is the read document's scheme and host, which a reference to another document links on.
	origin string
}

// larkDocsOrigin is link's scheme and host ("" when it has none).
func larkDocsOrigin(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// larkDocsPaths is the link path of each kind of document a reference names (its `file-type`).
var larkDocsPaths = map[string]string{"docx": "docx", "doc": "docs", "wiki": "wiki", "sheet": "sheets", "bitable": "base",
	"mindnote": "mindnotes", "slides": "slides"}

// room counts one more node, false (and the tree partial) past the limit.
func (c *larkDocsConv) room() bool {
	if c.nodes >= larkDocsMaxNodes {
		c.cut = true
		return false
	}
	c.nodes++
	return true
}

// roomBlock counts one more block-level node (a node of its own for the readers, unlike a text run), false (and the
// tree partial) past either limit.
func (c *larkDocsConv) roomBlock() bool {
	if c.blockCount >= larkDocsMaxBlocks {
		c.cut = true
		return false
	}
	if !c.room() {
		return false
	}
	c.blockCount++
	return true
}

var larkDocsInline = map[string]bool{"b": true, "strong": true, "i": true, "em": true, "u": true, "del": true, "s": true,
	"strike": true, "a": true, "span": true, "code": true, "cite": true, "br": true, "sub": true, "sup": true, "mark": true,
	"font": true, "text": true, "equation": true}

// blocks converts a run of DocxXML children to block nodes: loose text and inline elements become a paragraph.
func (c *larkDocsConv) blocks(children []any, depth int) []*larkDocsNode {
	var out []*larkDocsNode
	var inline []any
	flush := func() {
		if len(inline) == 0 {
			return
		}
		if p := c.paragraph(inline, depth); p != nil {
			out = append(out, p)
		}
		inline = nil
	}
	for _, ch := range children {
		e, ok := ch.(*larkDocsElement)
		if !ok || larkDocsInline[e.name] {
			inline = append(inline, ch)
			continue
		}
		flush()
		out = append(out, c.block(e, depth)...)
	}
	flush()
	return out
}

// paragraph is a paragraph of inline content, or nil when it has no text.
func (c *larkDocsConv) paragraph(inline []any, depth int) *larkDocsNode {
	content := c.inline(inline, nil, depth)
	empty := true
	for _, n := range content {
		if n.Type != "hardBreak" && (n.Type != "text" || strings.TrimSpace(n.Text) != "") {
			empty = false
		}
	}
	if empty || !c.roomBlock() {
		return nil
	}
	return &larkDocsNode{Type: "paragraph", Content: content}
}

func (c *larkDocsConv) block(e *larkDocsElement, depth int) []*larkDocsNode {
	if depth >= larkDocsMaxDepth {
		// Too deep for the readers: the rest of the branch as one paragraph of its text.
		if p := c.paragraph([]any{larkDocsText(e)}, depth); p != nil {
			return []*larkDocsNode{p}
		}
		return nil
	}
	container := func(typ string, attrs map[string]any) []*larkDocsNode {
		if !c.roomBlock() {
			return nil
		}
		return []*larkDocsNode{{Type: typ, Attrs: attrs, Content: c.blocks(e.children, depth+1)}}
	}
	switch e.name {
	case "p":
		if p := c.paragraph(e.children, depth); p != nil {
			return []*larkDocsNode{p}
		}
		return nil
	case "h1", "h2", "h3", "h4", "h5", "h6", "h7", "h8", "h9":
		level, _ := strconv.Atoi(e.name[1:])
		content := c.inline(e.children, nil, depth)
		if len(content) == 0 || !c.roomBlock() {
			return nil
		}
		return []*larkDocsNode{{Type: "heading", Attrs: map[string]any{"level": min(level, 6)}, Content: content}}
	case "ul", "ol":
		if !c.roomBlock() {
			return nil
		}
		list := &larkDocsNode{Type: "bulletList"}
		if e.name == "ol" {
			list.Type, list.Attrs = "orderedList", map[string]any{"start": 1}
		}
		for i, ch := range e.children {
			li, ok := ch.(*larkDocsElement)
			if !ok || li.name != "li" {
				continue
			}
			if i == 0 || len(list.Content) == 0 {
				if n, err := strconv.Atoi(li.attr("seq")); err == nil && list.Attrs != nil && n > 0 {
					list.Attrs["start"] = n
				}
			}
			if !c.roomBlock() {
				break
			}
			list.Content = append(list.Content, &larkDocsNode{Type: "listItem", Content: c.blocks(li.children, depth+2)})
		}
		return []*larkDocsNode{list}
	case "li":
		return container("listItem", nil)
	case "blockquote", "quote":
		return container("blockquote", nil)
	case "callout":
		// The gateway's callout (iOS FeishuDocRenderer): its emoji, and its colors where lark-cli gives them.
		attrs := map[string]any{}
		for key, name := range map[string]string{"emoji": "emoji", "backgroundColor": "background-color",
			"borderColor": "border-color", "color": "text-color"} {
			if v := e.attr(name); v != "" {
				attrs[key] = v
			}
		}
		return container("callout", attrs)
	case "grid":
		return container("columns", nil)
	case "column":
		return container("column", nil)
	case "table":
		if !c.roomBlock() {
			return nil
		}
		table := &larkDocsNode{Type: "table"}
		c.tableRows(e, table, depth+1)
		return []*larkDocsNode{table}
	case "hr":
		if !c.roomBlock() {
			return nil
		}
		return []*larkDocsNode{{Type: "horizontalRule"}}
	case "pre":
		if !c.roomBlock() {
			return nil
		}
		lang := firstNonEmpty(e.attr("lang"), e.attr("language"))
		for _, ch := range e.children {
			if code, ok := ch.(*larkDocsElement); ok && code.name == "code" {
				lang = firstNonEmpty(lang, code.attr("lang"), code.attr("language"))
			}
		}
		n := &larkDocsNode{Type: "codeBlock", Attrs: map[string]any{"language": lang}}
		if text := larkDocsText(e); text != "" {
			n.Content = []*larkDocsNode{{Type: "text", Text: text}}
		}
		return []*larkDocsNode{n}
	case "img", "image":
		// The picture itself is the gateway's media route, which lark-cli has no part of: the readers show the caption.
		if !c.roomBlock() {
			return nil
		}
		return []*larkDocsNode{{Type: "image", Attrs: map[string]any{"caption": e.attr("caption"), "alt": e.attr("alt")}}}
	case "colgroup", "col", "title":
		return nil
	case "div", "section", "fragment", "excerpt", "body":
		return c.blocks(e.children, depth)
	}
	// Anything else (a whiteboard, a sheet, a Base, a synced block): its text, which the readers show as unsupported.
	if !c.roomBlock() {
		return nil
	}
	n := &larkDocsNode{Type: e.name}
	if text := strings.TrimSpace(larkDocsText(e)); text != "" {
		n.Content = []*larkDocsNode{{Type: "text", Text: text}}
	}
	return []*larkDocsNode{n}
}

// tableRows adds e's rows (under thead / tbody or directly) to table, a header cell as tableHeader.
func (c *larkDocsConv) tableRows(e *larkDocsElement, table *larkDocsNode, depth int) {
	for _, ch := range e.children {
		el, ok := ch.(*larkDocsElement)
		if !ok {
			continue
		}
		switch el.name {
		case "thead", "tbody", "tfoot":
			c.tableRows(el, table, depth)
		case "tr":
			if !c.roomBlock() {
				return
			}
			row := &larkDocsNode{Type: "tableRow"}
			for _, cell := range el.children {
				td, ok := cell.(*larkDocsElement)
				if !ok || (td.name != "td" && td.name != "th") || !c.roomBlock() {
					continue
				}
				typ := "tableCell"
				if td.name == "th" {
					typ = "tableHeader"
				}
				row.Content = append(row.Content, &larkDocsNode{Type: typ, Content: c.blocks(td.children, depth+2)})
			}
			table.Content = append(table.Content, row)
		}
	}
}

// inline converts inline DocxXML to text nodes with their marks; a block element met inline gives its text.
func (c *larkDocsConv) inline(children []any, marks []larkDocsMark, depth int) []*larkDocsNode {
	var out []*larkDocsNode
	for _, ch := range children {
		if s, ok := ch.(string); ok {
			if s != "" && c.room() {
				out = append(out, &larkDocsNode{Type: "text", Text: s, Marks: marks})
			}
			continue
		}
		e := ch.(*larkDocsElement)
		mark := ""
		var attrs map[string]any
		switch e.name {
		case "br":
			if c.room() {
				out = append(out, &larkDocsNode{Type: "hardBreak"})
			}
			continue
		case "cite":
			out = append(out, c.cite(e, marks)...)
			continue
		case "b", "strong":
			mark = "bold"
		case "i", "em":
			mark = "italic"
		case "u":
			mark = "underline"
		case "del", "s", "strike":
			mark = "strike"
		case "code":
			mark = "code"
		case "a":
			if href := e.attr("href"); strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "http://") {
				mark, attrs = "link", map[string]any{"href": href}
			}
		}
		next := marks
		if mark != "" {
			next = append(append([]larkDocsMark(nil), marks...), larkDocsMark{Type: mark, Attrs: attrs})
		}
		if depth >= larkDocsMaxDepth {
			if text := larkDocsText(e); text != "" && c.room() {
				out = append(out, &larkDocsNode{Type: "text", Text: text, Marks: next})
			}
			continue
		}
		out = append(out, c.inline(e.children, next, depth+1)...)
	}
	return out
}

// cite is a mention of a person or a reference to another document, as the gateway's `mention` (iOS FeishuDocsInline):
// kind "user" with userId and the name, kind "doc" with the title and its link.
func (c *larkDocsConv) cite(e *larkDocsElement, marks []larkDocsMark) []*larkDocsNode {
	if !c.room() {
		return nil
	}
	if name := e.attr("user-name"); e.attr("type") == "user" && name != "" {
		attrs := map[string]any{"kind": "user", "label": name}
		if id := e.attr("user-id"); id != "" {
			attrs["userId"] = id
		}
		return []*larkDocsNode{{Type: "mention", Attrs: attrs, Marks: marks}}
	}
	text := firstNonEmpty(e.attr("title"), strings.TrimSpace(larkDocsText(e)))
	if text == "" {
		c.nodes--
		return nil
	}
	path, id := larkDocsPaths[e.attr("file-type")], e.attr("doc-id")
	if e.attr("type") != "doc" || path == "" || id == "" || c.origin == "" {
		return []*larkDocsNode{{Type: "text", Text: text, Marks: marks}}
	}
	attrs := map[string]any{"kind": "doc", "label": text, "href": c.origin + "/" + path + "/" + url.PathEscape(id)}
	return []*larkDocsNode{{Type: "mention", Attrs: attrs, Marks: marks}}
}

// larkDocsText is all the text below e.
func larkDocsText(e *larkDocsElement) string {
	var b strings.Builder
	var walk func(*larkDocsElement, int)
	walk = func(e *larkDocsElement, depth int) {
		if depth > 200 {
			return
		}
		for _, ch := range e.children {
			switch v := ch.(type) {
			case string:
				b.WriteString(v)
			case *larkDocsElement:
				if v.name == "br" {
					b.WriteByte('\n')
					continue
				}
				if v.name == "cite" {
					b.WriteString(firstNonEmpty(v.attr("title"), v.attr("user-name")))
				}
				walk(v, depth+1)
			}
		}
	}
	walk(e, 0)
	return b.String()
}
