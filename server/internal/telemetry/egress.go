package telemetry

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/errreport"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// TextMost is the most characters of free text that leave in one record.
const TextMost = 256

// Unlisted is the name a span leaves with when its own is not on the allowlist: it is still counted and timed, and
// the name is never sent.
const Unlisted = "unlisted"

// Egress holds what telemetry sends: names and keys only from the allowlist, values only of their key's kind, free
// text only scrubbed. A nil *Egress lets no attribute and no text through.
type Egress struct {
	scrub *errreport.Scrubber
}

// NewEgress hides these machine names, host names and user names wherever a value or free text could hold them
// (errreport.NewScrubber).
func NewEgress(names ...string) *Egress {
	return &Egress{scrub: errreport.NewScrubber(names...)}
}

var (
	// a route template as a program's mux has it, its method first or not (HTTP: what an extension relays, extmgr's
	// httpRoute): segments of lowercase words, versions and {params} (":id" as the web app writes one), never an id (no
	// digits but a version's), or "/"
	routeShape = lazyre.New(`^(?:(?:GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS|HTTP) )?(?:(?:/(?:[a-z][a-z._-]*|v[0-9]+|\{[A-Za-z_][A-Za-z0-9_]*(?:\.\.\.)?\}|:id))+/?|/)$`)
	token      = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	instanceID = lazyre.New(`^[0-9a-f]{16,32}$`)
	// a URL as scrubbing leaves it (scheme://<host>/path): the whole of it goes
	urlWord = lazyre.New(`\b[A-Za-z][A-Za-z0-9+.-]{1,15}://\S*`)
	// what is left of a path once scrubbed: any word with a slash or a backslash in it
	pathWord = lazyre.New(`[^\s"'()\[\]{}<>,;=]*[/\\][^\s"'()\[\]{}<>,;=]*`)
	// a run of text outside ASCII: words in the user's language, never the code's
	nonASCII = lazyre.New(`[^\x00-\x7f]+(?:[\s\p{P}]*[^\x00-\x7f]+)*`)
	// long numbers: phone numbers, account and chat ids
	longNumber = lazyre.New(`\+?\d[\d-]{6,}`)
	// a bracketed word, which is how a log line names a computer ("[<id>] relay …")
	bracketWord = lazyre.New(`\[[^\[\]\n]{1,64}\]`)
	// what a bracket may hold and still leave: a process tag, errreport's marker, a number, a placeholder already there,
	// or an error code a host name cannot be (host names have no "_")
	keptBracket = lazyre.New(`^(?:slot [a-z0-9]+|reported|[0-9]+|<[a-z]+>|[a-z]+(?:_[a-z]+)+|[A-Z][A-Z0-9]*_[A-Z0-9_]+|E[A-Z]{2,})$`)
	// the request id a hub request line starts with (http.go: "[%s] GET …"); a hex word anywhere else may be a computer
	requestLineID = lazyre.New(`^\[[0-9a-fA-F-]{4,32}\] (?:GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS) `)
)

// SpanName is the name a span leaves with: its own when the allowlist has it or it is a route template
// ("GET /api/v1/agents/{id}"), Unlisted otherwise.
func (e *Egress) SpanName(name string) string {
	if spanNames[name] || e.route(name) && strings.Contains(name, " ") {
		return name
	}
	return Unlisted
}

// webSpanName is the name one of the web app's spans (web.go) leaves with: a page's type, an operation's name, a
// request's method and route template, long_frame; Unlisted otherwise.
func (e *Egress) webSpanName(name string) string {
	if name == webLongFrame || e.route(name) && strings.Contains(name, " ") ||
		e != nil && (webFits(kindPage, name) || webFits(kindOp, name)) && e.scrub.Text(name) == name {
		return name
	}
	return Unlisted
}

// route says whether v is a route template or a short word naming one (what a push or a bus frame went by), and
// names no machine.
func (e *Egress) route(v string) bool {
	return e != nil && (routeShape.MatchString(v) || token.MatchString(v)) && e.scrub.Text(v) == v
}

// String says whether the attribute key = v may leave: key is on the allowlist, v fits its kind, and a value that is
// not one of a closed set or an id names no machine.
func (e *Egress) String(name, v string) bool {
	k, ok := keys[name]
	if !ok || e == nil || !k.fits(v) {
		return false
	}
	return k.kind == kindEnum || k.kind == kindID || e.scrub.Text(v) == v
}

// fits says whether v has the shape of k's kind: one of its closed set, a route template, a short word, an id, or one
// of the web app's names (web.go).
func (k key) fits(v string) bool {
	switch k.kind {
	case kindEnum:
		return slices.Contains(k.values, v)
	case kindRoute:
		return routeShape.MatchString(v) || token.MatchString(v)
	case kindToken:
		return token.MatchString(v)
	case kindID:
		return instanceID.MatchString(v)
	}
	return webFits(k.kind, v)
}

// Int says whether an integer attribute key may leave.
func (e *Egress) Int(name string) bool { return e.is(name, kindInt) }

// Float says whether a number attribute key may leave.
func (e *Egress) Float(name string) bool { return e.is(name, kindFloat) }

// Bool says whether a boolean attribute key may leave.
func (e *Egress) Bool(name string) bool { return e.is(name, kindBool) }

func (e *Egress) is(name string, kind int) bool { return e != nil && keys[name].kind == kind }

// Text is free text (a log line) as it may leave: scrubbed as an error report's message is, then without URLs, paths,
// text outside ASCII and long numbers, every bracketed word that may name a computer (bracketed), and at most TextMost
// characters.
func (e *Egress) Text(s string) string {
	if e == nil {
		return ""
	}
	s = e.scrub.Message(s)
	s = bracketed(s)
	s = urlWord.ReplaceAllString(s, "<url>")
	s = pathWord.ReplaceAllString(s, "<path>")
	s = nonASCII.ReplaceAllString(s, "<text>")
	s = longNumber.ReplaceAllString(s, "<n>")
	if utf8.RuneCountInString(s) > TextMost {
		s = string([]rune(s)[:TextMost-1]) + "…"
	}
	return s
}

// bracketed is s with every bracketed word that may name a computer as [<machine>]: one the name list does not have
// is caught by its brackets, rather too much than a name. A request line's id, a process tag ([slot a]), errreport's
// [reported], a number, a placeholder or an error code stays.
func bracketed(s string) string {
	kept := requestLineID.FindString(s)
	return kept + bracketWord.ReplaceAllStringFunc(s[len(kept):], func(m string) string {
		if keptBracket.MatchString(m[1 : len(m)-1]) {
			return m
		}
		return "[<machine>]"
	})
}
