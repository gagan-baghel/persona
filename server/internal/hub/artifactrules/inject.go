package artifactrules

import (
	"bytes"

	"golang.org/x/net/html"

	"github.com/nwverse/persona/server/internal/pageruntime"
)

// The page runtime (#26565; docs/server/web-publishing.md "Page storage"): every text/html file of a published page
// or preview gets one inline <script> right after its real <head> (before the first element other than <html> when
// there is none), so it runs before any of the page's own scripts. It gives the page window.persona.storage and keeps
// pages on the shared publishing origin from overwriting each other's browser storage by prefixing names with the
// page's namespace. Every network level's script-src already allows 'unsafe-inline', so the CSP does not change.

// InjectRuntime inserts the page runtime (server/internal/pageruntime) into one HTML file of a page with
// namespace ns under basePath ("/s/<token>/" or "/p/<preview_token>/"). The namespace of a published page follows its
// stable artifact id (pageruntime.Namespace), so a page republished under a new link keeps what it stored in the
// browser; a preview's (pageruntime.PreviewNamespace) never shares browser storage with the published page.
func InjectRuntime(doc []byte, ns, basePath string, preview bool) []byte {
	return InjectHeadScript(doc, []byte(pageruntime.InlineScript(ns, basePath, preview)))
}

// InjectHeadScript returns doc with script inserted at HeadInsertAt.
func InjectHeadScript(doc, script []byte) []byte {
	at := HeadInsertAt(doc)
	out := make([]byte, 0, len(doc)+len(script))
	out = append(out, doc[:at]...)
	out = append(out, script...)
	return append(out, doc[at:]...)
}

// HeadInsertAt is the byte offset just after the document's first <head> start tag, or, when an element other
// than <html> or non-blank text comes first, the offset of that token. Doctypes, comments (a "<head>" inside a
// comment included), blank text and a byte-order mark are skipped. An empty or comment-only document gets it at its end.
func HeadInsertAt(doc []byte) int {
	z := html.NewTokenizer(bytes.NewReader(doc))
	off := 0
	for {
		tt := z.Next()
		start := off
		off += len(z.Raw())
		switch tt {
		case html.ErrorToken:
			return min(start, len(doc))
		case html.DoctypeToken, html.CommentToken:
			continue
		case html.TextToken:
			if len(bytes.TrimSpace(bytes.ReplaceAll(z.Raw(), []byte("\ufeff"), nil))) == 0 {
				continue
			}
			return start
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "html":
				continue
			case "head":
				return off
			}
			return start
		default: // an end tag before any content
			return start
		}
	}
}
