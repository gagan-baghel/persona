package transcript

import (
	"encoding/json"
	"strings"
)

// Codex's bundled visualize plugin references a self-contained HTML fragment in its final reply with a private-use
// marker:
//
//	<U+E200>visualize<U+E202>{"path":"/abs/title.html","mode":"wide"}<U+E201>
//
// The Codex client reads the file and draws it inline (736 px, or 1024 px in wide mode). Persona parses it into a
// visualization item so every client can do the same; without this the marker is invisible and only the bare path
// shows. The bytes stay on the node and are served through the session visualization route after path checks.
const (
	vizStart            = '\ue200'
	vizSep              = '\ue202'
	vizEnd              = '\ue201'
	vizTag              = "visualize"
	personaVisualPrefix = "::persona-visual{"
)

// VisualizationModeWide is the marker's wide mode (up to 1024 px); any other mode or "" is the regular surface.
const VisualizationModeWide = "wide"

// VisualizationRef is one marker worth rendering, in the order it appeared in the message.
type VisualizationRef struct {
	Path  string
	Mode  string
	Title string
}

// SplitVisualizations removes well-formed inline visualization directives (both Codex private-use markers and
// standalone `::persona-visual{file="..." title="..." mode="wide"}` lines outside Markdown code fences) from
// text and returns the remaining prose plus the references in order. Malformed markers or fenced examples are
// kept verbatim in the prose.
func SplitVisualizations(text string) (string, []VisualizationRef) {
	return splitVisualizations(text)
}

// splitVisualizations removes the well-formed visualize markers from text and returns the prose that remains plus
// the references in order. A malformed marker (bad JSON, a missing or relative path, an unknown mode) is kept in the
// text verbatim, so nothing the model wrote is silently dropped.
func splitVisualizations(text string) (string, []VisualizationRef) {
	hasCodex := strings.ContainsRune(text, vizStart)
	hasDirective := strings.Contains(text, personaVisualPrefix)
	if !hasCodex && !hasDirective {
		return text, nil
	}
	var refs []VisualizationRef
	cur := text
	if hasCodex {
		cur, refs = splitCodexVisualizations(cur)
	}
	if hasDirective {
		var dirRefs []VisualizationRef
		cur, dirRefs = splitPersonaVisualDirectives(cur)
		if len(dirRefs) > 0 {
			refs = append(refs, dirRefs...)
		}
	}
	if len(refs) == 0 {
		return text, nil
	}
	clean := strings.TrimSpace(cur)
	// A marker sits on its own line; removing it leaves blank lines behind. Collapse runs of them, never paragraphs.
	for strings.Contains(clean, "\n\n\n") {
		clean = strings.ReplaceAll(clean, "\n\n\n", "\n\n")
	}
	return clean, refs
}

func splitCodexVisualizations(text string) (string, []VisualizationRef) {
	var refs []VisualizationRef
	var b strings.Builder
	b.Grow(len(text))
	for {
		i := strings.IndexRune(text, vizStart)
		if i < 0 {
			b.WriteString(text)
			break
		}
		b.WriteString(text[:i])
		text = text[i+len(string(vizStart)):] // skip the start rune (IndexRune returns a byte index)
		if !strings.HasPrefix(text, vizTag) {
			b.WriteRune(vizStart)
			continue
		}
		rest := text[len(vizTag):]
		if !strings.HasPrefix(rest, string(vizSep)) {
			b.WriteRune(vizStart)
			b.WriteString(vizTag)
			text = rest
			continue
		}
		rest = rest[len(string(vizSep)):] // skip the separator rune
		j := strings.IndexRune(rest, vizEnd)
		if j < 0 { // never closed: leave the partial marker where it was
			b.WriteRune(vizStart)
			b.WriteString(vizTag)
			b.WriteRune(vizSep)
			text = rest
			continue
		}
		raw, after := rest[:j], rest[j+len(string(vizEnd)):]
		ref, ok := parseVisualizationRef(raw)
		if !ok {
			b.WriteRune(vizStart)
			b.WriteString(vizTag)
			b.WriteRune(vizSep)
			b.WriteString(raw)
			b.WriteRune(vizEnd)
			text = after
			continue
		}
		refs = append(refs, ref)
		text = after
	}
	return b.String(), refs
}

// splitPersonaVisualDirectives extracts standalone `::persona-visual{file="..." title="..." mode="wide"}` lines
// outside Markdown fenced code blocks. Malformed directives and fenced code examples stay verbatim.
func splitPersonaVisualDirectives(text string) (string, []VisualizationRef) {
	lines := strings.Split(text, "\n")
	var (
		out       []string
		refs      []VisualizationRef
		fenceChar byte
		fenceLen  int
	)
	for _, line := range lines {
		cleanLine := strings.TrimSuffix(line, "\r")
		if ch, n := markdownFenceMarker(cleanLine); n >= 3 {
			if fenceLen == 0 {
				fenceChar, fenceLen = ch, n
			} else if ch == fenceChar && n >= fenceLen && isClosingFence(cleanLine, ch, n) {
				fenceChar, fenceLen = 0, 0
			}
			out = append(out, line)
			continue
		}
		if fenceLen == 0 {
			trimmed := strings.TrimSpace(cleanLine)
			if strings.HasPrefix(trimmed, personaVisualPrefix) && strings.HasSuffix(trimmed, "}") {
				inner := trimmed[len(personaVisualPrefix) : len(trimmed)-1]
				if ref, ok := parsePersonaVisualDirective(inner); ok {
					refs = append(refs, ref)
					continue
				}
			}
		}
		out = append(out, line)
	}
	if len(refs) == 0 {
		return text, nil
	}
	return strings.Join(out, "\n"), refs
}

func markdownFenceMarker(line string) (byte, int) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0
	}
	ch := line[i]
	n := 0
	for i+n < len(line) && line[i+n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	if ch == '`' && strings.IndexByte(line[i+n:], '`') >= 0 {
		return 0, 0
	}
	return ch, n
}

func isClosingFence(line string, ch byte, n int) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < n {
		return false
	}
	for i := range len(trimmed) {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func hasVisualExt(p string) bool {
	low := strings.ToLower(p)
	return strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") || strings.HasSuffix(low, ".svg")
}

func parsePersonaVisualDirective(inner string) (VisualizationRef, bool) {
	var (
		ref      VisualizationRef
		seenFile bool
		seenMode bool
		seenName bool
	)
	i := 0
	for i < len(inner) {
		for i < len(inner) && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i >= len(inner) {
			break
		}
		keyStart := i
		for i < len(inner) && inner[i] >= 'a' && inner[i] <= 'z' {
			i++
		}
		key := inner[keyStart:i]
		if key == "" || i >= len(inner) || inner[i] != '=' {
			return VisualizationRef{}, false
		}
		i++ // '='
		if i >= len(inner) || inner[i] != '"' {
			return VisualizationRef{}, false
		}
		i++ // opening '"'
		var val strings.Builder
		closed := false
		for i < len(inner) {
			c := inner[i]
			if c == '"' {
				i++
				closed = true
				break
			}
			if c == '\\' {
				i++
				if i >= len(inner) || (inner[i] != '"' && inner[i] != '\\') {
					return VisualizationRef{}, false
				}
				val.WriteByte(inner[i])
				i++
				continue
			}
			if c < 0x20 || c == 0x7f {
				return VisualizationRef{}, false
			}
			val.WriteByte(c)
			i++
		}
		if !closed {
			return VisualizationRef{}, false
		}
		if i < len(inner) && inner[i] != ' ' && inner[i] != '\t' {
			return VisualizationRef{}, false
		}
		s := val.String()
		switch key {
		case "file":
			if seenFile {
				return VisualizationRef{}, false
			}
			seenFile = true
			ref.Path = s
		case "mode":
			if seenMode {
				return VisualizationRef{}, false
			}
			seenMode = true
			ref.Mode = s
		case "title":
			if seenName {
				return VisualizationRef{}, false
			}
			seenName = true
			ref.Title = s
		default:
			return VisualizationRef{}, false
		}
	}
	if ref.Path == "" || !isAbsVisualizationPath(ref.Path) || !hasVisualExt(ref.Path) {
		return VisualizationRef{}, false
	}
	if ref.Mode != "" && ref.Mode != VisualizationModeWide {
		return VisualizationRef{}, false
	}
	if len(ref.Title) > 256 {
		return VisualizationRef{}, false
	}
	return ref, true
}

// isAbsVisualizationPath reports whether p is an absolute path on either Unix (/...) or Windows (drive C:\... / C:/...
// or UNC \\server\share\...), independent of the host OS parsing the transcript.
func isAbsVisualizationPath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0] | 0x20
		return 'a' <= c && c <= 'z'
	}
	tail, ok := strings.CutPrefix(p, `\\`)
	if !ok {
		return false
	}
	parts := strings.FieldsFunc(tail, func(r rune) bool { return r == '\\' || r == '/' })
	return len(parts) >= 2 && !strings.ContainsAny(tail[:1], `\/`)
}

// parseVisualizationRef decodes one marker's JSON object. It accepts only an absolute path and the known modes.
func parseVisualizationRef(raw string) (VisualizationRef, bool) {
	var v struct {
		Path  string `json:"path"`
		Mode  string `json:"mode"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return VisualizationRef{}, false
	}
	if v.Path == "" || !isAbsVisualizationPath(v.Path) {
		return VisualizationRef{}, false
	}
	if v.Mode != "" && v.Mode != VisualizationModeWide {
		return VisualizationRef{}, false
	}
	if v.Title != "" && len(v.Title) > 256 {
		return VisualizationRef{}, false
	}
	return VisualizationRef{Path: v.Path, Mode: v.Mode, Title: v.Title}, true
}
