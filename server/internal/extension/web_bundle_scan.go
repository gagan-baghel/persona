package extension

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"golang.org/x/net/html"
)

// The signals the manager's scanner emits, as staticScanFinding.Kind.
const (
	StaticScriptFile             = "script_file"
	StaticScriptElement          = "script_element"
	StaticEventHandler           = "event_handler"
	StaticScriptURL              = "javascript_url"
	StaticDynamicCode            = "dynamic_code"
	StaticExternalURL            = "external_url"
	StaticForm                   = "form"
	StaticPasswordField          = "password_field"
	StaticCredentialAutocomplete = "credential_autocomplete"
	StaticPrivilegedBridge       = "privileged_bridge"
	StaticCrossBundle            = "cross_bundle_reference"
)

type staticScanFinding struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// staticScanReport lists one finding per signal and file in path and kind order.
type staticScanReport struct {
	Findings []staticScanFinding `json:"findings"`
}

const (
	webOther = iota
	webHTML
	webJS
	webWASM
	webSVG
	webCSS
)

const webProbeBytes = 4096

// checkedWebDirs finds directories handled by the standalone shell and surface
// contracts. A surface cannot alias a shell, another surface or a Deno backend.
func checkedWebDirs(m *Manifest, root string) ([]string, error) {
	dirs, err := checkedWebShellDirs(m, root)
	if err != nil {
		return nil, err
	}
	for _, item := range m.WebSurfaces() {
		if err := CheckWebSurfaceFiles(item, root); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(dirs, func(dir string) bool {
			return underFoldedPath(item.Dir, dir) || underFoldedPath(dir, item.Dir)
		}) {
			return nil, fmt.Errorf("web_surface %s: dir %s overlaps another contribution", item.ID, item.Dir)
		}
		if m.Runtime.IsDeno() && underFoldedPath(m.Runtime.Source.Bundle, item.Dir) {
			return nil, webPackageError("overlapping_backend", item.Dir)
		}
		dirs = append(dirs, item.Dir)
	}
	return dirs, nil
}

// checkedWebShellDirs verifies and resolves the directories owned by the existing Web Shell contribution.
func checkedWebShellDirs(m *Manifest, root string) ([]string, error) {
	shells := m.WebShells()
	if len(shells) == 0 {
		return nil, nil
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, shell := range shells {
		if err := CheckWebShellFiles(shell, root); err != nil {
			return nil, err
		}
		dir, err := filepath.EvalSymlinks(filepath.Join(base, filepath.FromSlash(shell.Dir)))
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(base, dir)
		if err == nil && inside(filepath.ToSlash(rel)) {
			dirs = append(dirs, filepath.ToSlash(rel))
		}
	}
	return dirs, nil
}

func scanUndeclaredWebAssets(ctx context.Context, m *Manifest, root string, shells []string) error {
	declared := make(map[string]bool)
	for _, item := range m.WebBundleItems() {
		declared[item.WebBundleDir()] = true
	}
	var backend string
	if m.Runtime.IsDeno() {
		if _, err := CheckSourceBundleIntegrity(root, m.Runtime.Source); err != nil {
			return err
		}
		backend = m.Runtime.Source.Bundle
	}
	program := runsPackagedProcess(m)
	var probe [webProbeBytes]byte
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(name)
		if rel == "." {
			if !d.IsDir() {
				return webPackageError("invalid_path", ".")
			}
			return nil
		}
		if declared[rel] && d.IsDir() {
			return filepath.SkipDir
		}
		// These specific bytes already belong to independent host contracts.
		// Other files in the same extension still go through the package scan.
		if d.IsDir() && slices.Contains(shells, rel) {
			return filepath.SkipDir
		}
		if webTierPath(rel) && !(d.IsDir() && (rel == "web/static" || rel == "web/privileged")) {
			if !d.IsDir() || !slices.ContainsFunc(shells, func(dir string) bool { return underFoldedPath(dir, rel) }) {
				return webPackageError("unlisted_file", rel)
			}
		}
		if d.IsDir() || rel == backend {
			return nil
		}
		byName := webKindByName(rel)
		scripts := program && !underFoldedPath(rel, "web")
		switch byName {
		case webHTML, webWASM:
			return webPackageError("undeclared_asset", rel)
		case webJS:
			if !scripts {
				return webPackageError("undeclared_asset", rel)
			}
		}
		if !d.Type().IsRegular() {
			// Regular targets are scanned at their physical path.
			return nil
		}
		return scanUnlistedWebFile(root, rel, byName, scripts, probe[:])
	})
}

// runsPackagedProcess says whether the package carries a process program: the default process runtime on the hub or
// a node program on computers. Such a program already runs arbitrary code with the consent given at install, so
// JavaScript outside the web/ namespace is its code, not a Web asset. A browser can only reach that code through an
// HTML or SVG document, and those stay refused outside declared pages. Static-only and Deno packages run no package
// script besides the verified Deno bundle, so every other script in them stays refused.
func runsPackagedProcess(m *Manifest) bool {
	return (m.Runtime != nil && !m.Runtime.IsDeno()) || m.NodeProgram() != nil
}

// scanUnlistedWebFile sniffs a file outside declared pages. scripts allows content recognized as JavaScript; HTML,
// WebAssembly and scripted SVG are refused either way.
func scanUnlistedWebFile(root, name string, byName int, scripts bool, probe []byte) error {
	file, err := openUnlinkedPackageFile(root, name)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return webPackageError("invalid_path", name)
	}
	head, err := readWebProbe(file, probe)
	if err != nil {
		return err
	}
	kind := sniffWebContent(head)
	switch kind {
	case webJS:
		if !scripts {
			return webPackageError("undeclared_asset", name)
		}
	case webHTML, webWASM:
		return webPackageError("undeclared_asset", name)
	case webSVG:
		byName = webSVG
	}
	if byName != webSVG {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(file, PackageMost+1))
	if err != nil {
		return err
	}
	if len(body) > PackageMost {
		return webPackageError("invalid_path", name)
	}
	scan := webFileScan{name: name, found: map[string]bool{}}
	scan.markup(webText(string(body)))
	if scan.found[StaticScriptElement] || scan.found[StaticEventHandler] || scan.found[StaticScriptURL] {
		return webPackageError("undeclared_asset", name)
	}
	return nil
}

func webKindByName(name string) int {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return webHTML
	case ".js", ".mjs", ".cjs":
		return webJS
	case ".wasm":
		return webWASM
	case ".svg":
		return webSVG
	case ".css":
		return webCSS
	default:
		return webOther
	}
}

const (
	webEncRaw = iota
	webEncUTF16LE
	webEncUTF16BE
)

func utf16Unit(a, b byte, bigEndian bool) uint16 {
	if bigEndian {
		return uint16(a)<<8 | uint16(b)
	}
	return uint16(b)<<8 | uint16(a)
}

func decodeUTF16Chunk(data []byte, bigEndian, eof bool) (string, []byte) {
	n := len(data)
	rem := 0
	if !eof {
		if n%2 == 1 {
			rem = 1
			n--
		}
		if n >= 2 {
			last := utf16Unit(data[n-2], data[n-1], bigEndian)
			if last >= 0xd800 && last <= 0xdbff {
				rem += 2
				n -= 2
			}
		}
	}
	units := make([]uint16, 0, n/2)
	for i := 0; i+1 < n; i += 2 {
		units = append(units, utf16Unit(data[i], data[i+1], bigEndian))
	}
	var out strings.Builder
	out.Grow(len(units))
	for _, r := range utf16.Decode(units) {
		out.WriteRune(r)
	}
	if eof && n%2 == 1 {
		out.WriteRune(utf8.RuneError)
	}
	return out.String(), data[n : n+rem]
}

func trimLeadingSpaceBytes(b []byte) []byte {
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			break
		}
		if !unicode.IsSpace(r) {
			break
		}
		b = b[size:]
	}
	return b
}

// readWebProbe detects any initial BOM once, skips leading Unicode whitespace across chunk boundaries
// (including UTF-16 and split multi-byte UTF-8 sequences), and collects up to webProbeBytes of decoded
// non-whitespace content for content sniffing.
func readWebProbe(r io.Reader, probe []byte) (string, error) {
	if len(probe) < 8 {
		probe = make([]byte, webProbeBytes)
	}
	enc := webEncRaw
	first := true
	var carry [4]byte
	carryN := 0
	var out strings.Builder
	for out.Len() < webProbeBytes {
		n, err := io.ReadFull(r, probe)
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			return "", err
		}
		eof := err != nil
		var rawBuf []byte
		if carryN == 0 {
			rawBuf = probe[:n]
		} else {
			rawBuf = make([]byte, carryN+n)
			copy(rawBuf, carry[:carryN])
			copy(rawBuf[carryN:], probe[:n])
			carryN = 0
		}
		if first {
			first = false
			if bytes.HasPrefix(rawBuf, []byte("\x00asm")) {
				return "\x00asm", nil
			}
			switch {
			case bytes.HasPrefix(rawBuf, []byte("\xff\xfe")):
				enc = webEncUTF16LE
				rawBuf = rawBuf[2:]
			case bytes.HasPrefix(rawBuf, []byte("\xfe\xff")):
				enc = webEncUTF16BE
				rawBuf = rawBuf[2:]
			case bytes.HasPrefix(rawBuf, []byte("\xef\xbb\xbf")):
				rawBuf = rawBuf[3:]
			}
		}
		var text string
		if enc == webEncRaw {
			if out.Len() == 0 {
				rawBuf = trimLeadingSpaceBytes(rawBuf)
				if !eof && len(rawBuf) > 0 && len(rawBuf) < utf8.UTFMax && !utf8.FullRune(rawBuf) {
					carryN = copy(carry[:], rawBuf)
					continue
				}
			}
			text = string(rawBuf)
		} else {
			var rem []byte
			text, rem = decodeUTF16Chunk(rawBuf, enc == webEncUTF16BE, eof)
			carryN = copy(carry[:], rem)
			if out.Len() == 0 {
				text = strings.TrimLeftFunc(text, unicode.IsSpace)
			}
		}
		if text != "" {
			out.WriteString(text)
		}
		if eof {
			break
		}
	}
	return out.String(), nil
}

// Decode the BOMs that browsers recognize before tokenizing a text asset.
func webText(s string) string {
	if strings.HasPrefix(s, "\xff\xfe") {
		decoded, _ := decodeUTF16Chunk([]byte(s[2:]), false, true)
		return decoded
	}
	if strings.HasPrefix(s, "\xfe\xff") {
		decoded, _ := decodeUTF16Chunk([]byte(s[2:]), true, true)
		return decoded
	}
	return strings.TrimPrefix(s, "\ufeff")
}

var (
	jsShebang = lazyre.New(`^#![ \t]*(?:[^\s]*/)?(?:env[ \t]+(?:-S[ \t]+)?)?(?:node|nodejs|deno|bun)(?:\s|$)`)
	jsLead    = lazyre.New(`^(?:(?:async\s+)?function\s*[$\w(]|(?:const|let|var)\s+[$\w{\[][^\n;=]*=|(?:import|export)\s*(?:[{'"*]|\s+(?:default|const|let|var|class|function|[\w$]+\s+from)\b)|["']use strict["']\s*;|(?:document|window|globalThis|console)\s*\.|(?:alert|eval|fetch|require)\s*\(|!?\(?function\b|\(\s*\([^)]*\)\s*=>)`)
)

func sniffWebContent(body string) int {
	if strings.HasPrefix(body, "\x00asm") {
		return webWASM
	}
	head := strings.TrimSpace(body)
	if strings.HasPrefix(head, "<") {
		// Look past XML headers and comments so a normal SVG is not mistaken for HTML.
		if kind := sniffWebMarkup(head); kind != webOther {
			return kind
		}
		// A closed leading comment alone is common in Markdown and config files.
		if strings.HasPrefix(head, "<!--") && strings.Contains(head, "-->") {
			return webOther
		}
	}
	media := http.DetectContentType([]byte(body))
	if strings.HasPrefix(media, "text/html;") {
		return webHTML
	}
	if !strings.HasPrefix(media, "text/plain;") {
		return webOther
	}
	if jsShebang.MatchString(head) || jsLead.MatchString(jsAfterComments(head)) {
		return webJS
	}
	return webOther
}

func sniffWebMarkup(head string) int {
	tokens := html.NewTokenizer(strings.NewReader(head))
	sawContent := false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return webOther
		case html.DoctypeToken:
			if strings.EqualFold(strings.TrimSpace(string(tokens.Text())), "html") {
				return webHTML
			}
		case html.TextToken:
			if strings.TrimSpace(string(tokens.Text())) != "" {
				sawContent = true
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			tag := localWebName(token.Data)
			if !sawContent {
				sawContent = true
				if tag == "svg" {
					return webSVG
				}
				if isLeadingHTMLTag(tag) {
					return webHTML
				}
			}
			if isExecutableMarkupTag(tag) || hasExecutableMarkupAttr(token.Attr) {
				return webHTML
			}
		}
	}
}

func isLeadingHTMLTag(tag string) bool {
	switch tag {
	case "html", "head", "body", "script", "iframe", "style", "link", "meta", "title", "base",
		"main", "section", "article", "header", "footer", "nav", "aside", "div", "span", "p", "a",
		"img", "picture", "figure", "figcaption", "form", "input", "button", "label", "select",
		"textarea", "fieldset", "table", "thead", "tbody", "tr", "td", "th", "ul", "ol", "li",
		"dl", "dt", "dd", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "blockquote", "hr", "br",
		"b", "i", "u", "em", "strong", "font", "details", "summary", "dialog", "video", "audio",
		"canvas", "object", "embed", "template", "noscript", "frameset", "frame", "marquee", "math":
		return true
	}
	return false
}

func isExecutableMarkupTag(tag string) bool {
	switch tag {
	case "script", "iframe", "object", "embed", "frameset", "frame", "applet", "base", "meta",
		"link", "style", "form", "template", "noscript", "svg", "math":
		return true
	}
	return false
}

func hasExecutableMarkupAttr(attrs []html.Attribute) bool {
	for _, attr := range attrs {
		key := localWebName(attr.Key)
		if strings.HasPrefix(key, "on") && len(key) > 2 || key == "srcdoc" {
			return true
		}
		switch key {
		case "src", "href", "action", "formaction", "poster", "data", "to", "from":
			scheme, _, ok := strings.Cut(normalizeWebURL(attr.Val), ":")
			if ok && (strings.EqualFold(scheme, "javascript") || strings.EqualFold(scheme, "data")) {
				return true
			}
		}
	}
	return false
}

func jsAfterComments(s string) string {
	for {
		switch {
		case strings.HasPrefix(s, "//"):
			_, s, _ = strings.Cut(s, "\n")
		case strings.HasPrefix(s, "/*"):
			_, s, _ = strings.Cut(s, "*/")
		default:
			return s
		}
		s = strings.TrimSpace(s)
	}
}

var (
	externalWebURL = lazyre.New(`(?i)(?:\b(?:https?|wss?)://|(?:^|[\s"'=(,])//)[a-z0-9\[]`)
	dynamicJS      = lazyre.New(`\b(?:eval\s*\(|new\s+Function\s*\(|WebAssembly\b)`)
	bridgeJS       = lazyre.New(`(?i)\b(?:persona(?:Privileged)?Bridge|__persona_bridge__|persona:action)\b|\bpersona\s*(?:\.\s*(?:actions?|callAction|invokeAction|call|invoke|rpc)\b|\[\s*["'](?:actions?|callAction|invokeAction|call|invoke|rpc)["']\s*\])`)
	cssReference   = lazyre.New(`(?i)(?:@import\s+)?url\(\s*([^)]+)\)|@import\s+(["'][^"']+["'])`)
	jsReference    = lazyre.New(`(?:(?:^|[}\s*])from\s*|\bimport\s*(?:\(\s*)?|\b(?:fetch|new\s+URL)\s*\(\s*)(["'][^"'\r\n]+["'])`)
)

type webFileScan struct {
	dir, name string
	found     map[string]bool
	listed    map[string]int
}

func scanWebFile(dir, name, b string, listed map[string]int) []staticScanFinding {
	byName := webKindByName(name)
	var probe [webProbeBytes]byte
	head, _ := readWebProbe(strings.NewReader(b), probe[:])
	byContent := sniffWebContent(head)
	scan := webFileScan{dir: dir, name: name, found: map[string]bool{}, listed: listed}
	var text string
	decoded := false
	decode := func() string {
		if !decoded {
			text = webText(b)
			decoded = true
		}
		return text
	}
	if byName == webJS || byContent == webJS {
		scan.found[StaticScriptFile] = true
		scan.script(decode())
	}
	if byName == webWASM || byContent == webWASM {
		scan.found[StaticDynamicCode] = true
	}
	if byName == webHTML || byName == webSVG || byContent == webHTML || byContent == webSVG {
		scan.markup(decode())
	}
	if byName == webCSS {
		scan.css(decode())
	}
	if strings.EqualFold(path.Ext(name), ".json") {
		scan.network(b)
	}
	var findings []staticScanFinding
	for _, kind := range slices.Sorted(maps.Keys(scan.found)) {
		findings = append(findings, staticScanFinding{Path: name, Kind: kind})
	}
	return findings
}

const maxMarkupDepth = 8

func (s webFileScan) markup(body string) {
	s.markupDepth(body, 0)
}

func (s webFileScan) markupDepth(body string, depth int) {
	if bridgeJS.MatchString(body) {
		s.found[StaticPrivilegedBridge] = true
	}
	tokens := html.NewTokenizer(strings.NewReader(body))
	var section string
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return
		case html.TextToken:
			switch section {
			case "script":
				s.script(string(tokens.Text()))
			case "style":
				s.css(string(tokens.Text()))
			}
		case html.EndTagToken:
			section = ""
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			tag := localWebName(token.Data)
			switch tag {
			case "script":
				s.found[StaticScriptElement] = true
				section = tag
			case "style":
				section = tag
			case "form":
				s.found[StaticForm] = true
			}
			for _, attr := range token.Attr {
				key := localWebName(attr.Key)
				switch {
				case strings.HasPrefix(key, "on") && len(key) > 2:
					s.found[StaticEventHandler] = true
					s.script(attr.Val)
				case tag == "input" && key == "type" && strings.EqualFold(strings.TrimSpace(attr.Val), "password"):
					s.found[StaticPasswordField] = true
				case key == "autocomplete" && credentialAutocomplete(attr.Val):
					s.found[StaticCredentialAutocomplete] = true
				case key == "style":
					s.css(attr.Val)
				case key == "srcdoc":
					// srcdoc itself creates an executable HTML document.
					s.found[StaticScriptElement] = true
					if depth < maxMarkupDepth {
						s.markupDepth(attr.Val, depth+1)
					} else {
						s.script(attr.Val)
					}
				case key == "srcset":
					for candidate := range strings.SplitSeq(attr.Val, ",") {
						if fields := strings.Fields(candidate); len(fields) > 0 {
							s.referenceDepth(fields[0], depth, false)
						}
					}
				case key == "values" && (tag == "animate" || tag == "set"):
					for value := range strings.SplitSeq(attr.Val, ";") {
						s.referenceDepth(value, depth, false)
					}
				case key == "href" && strings.HasPrefix(attr.Val, "#") && (tag == "a" || tag == "use" || webKindByName(s.name) == webSVG):
					continue
				case key == "src" || key == "href" || key == "action" || key == "formaction" || key == "poster" ||
					key == "data" && tag == "object" || (key == "to" || key == "from") && strings.Contains(attr.Val, ":"):
					s.referenceDepth(attr.Val, depth, tag == "script" && key == "src")
				case attr.Key != "xmlns" && !strings.HasPrefix(attr.Key, "xmlns:"):
					s.network(attr.Val)
				}
			}
		}
	}
}

func localWebName(s string) string {
	return s[strings.LastIndexByte(s, ':')+1:]
}

func credentialAutocomplete(value string) bool {
	for _, token := range strings.Fields(strings.ToLower(value)) {
		switch token {
		case "username", "password", "current-password", "new-password", "one-time-code", "webauthn":
			return true
		}
		if strings.HasPrefix(token, "cc-") {
			return true
		}
	}
	return false
}

func (s webFileScan) script(code string) {
	if dynamicJS.MatchString(code) {
		s.found[StaticDynamicCode] = true
	}
	if !s.found[StaticPrivilegedBridge] && bridgeJS.MatchString(code) {
		s.found[StaticPrivilegedBridge] = true
	}
	s.network(code)
	for code != "" && s.dir != "" && !s.found[StaticCrossBundle] {
		match := jsReference.FindStringSubmatchIndex(code)
		if match == nil {
			break
		}
		s.reference(code[match[2]+1 : match[3]-1])
		code = code[match[1]:]
	}
}

func (s webFileScan) css(code string) {
	s.network(code)
	for code != "" && !s.found[StaticCrossBundle] {
		match := cssReference.FindStringSubmatchIndex(code)
		if match == nil {
			break
		}
		i := 2
		if match[i] < 0 {
			i = 4
		}
		ref := strings.Trim(strings.TrimSpace(code[match[i]:match[i+1]]), "\"'")
		if code[match[0]] == '@' || !strings.HasPrefix(ref, "#") {
			s.reference(ref)
		}
		code = code[match[1]:]
	}
}

func (s webFileScan) network(text string) {
	if !s.found[StaticExternalURL] && externalWebURL.MatchString(text) {
		s.found[StaticExternalURL] = true
	}
}

// normalizeWebURL mirrors WHATWG URL preprocessing: trim leading/trailing C0 controls and space
// and remove ASCII tab and newline characters anywhere in the URL.
func normalizeWebURL(raw string) string {
	trimmed := strings.TrimFunc(raw, func(r rune) bool {
		return r <= 0x20 || unicode.IsSpace(r)
	})
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, trimmed)
}

func (s webFileScan) reference(raw string) {
	s.referenceDepth(raw, 0, false)
}

func (s webFileScan) listedReference(raw string) bool {
	const pathMost = 4096
	if len(raw) > pathMost {
		return false
	}
	dir, _ := path.Split(s.name)
	parts := slices.DeleteFunc(strings.Split(raw, "/"), func(part string) bool { return part == "." })
	resolved := dir + strings.Join(parts, "/")
	_, listed := s.listed[resolved]
	return listed && len(resolved) <= pathMost
}

func (s webFileScan) referenceDepth(raw string, depth int, isScriptSrc bool) {
	value := normalizeWebURL(raw)
	scheme, code, hasScheme := strings.Cut(value, ":")
	if hasScheme && strings.EqualFold(scheme, "javascript") {
		s.found[StaticScriptURL] = true
		s.script(code)
		if decoded := decodePercentPermissive(code); decoded != code {
			s.script(decoded)
		}
		return
	}
	if hasScheme && strings.EqualFold(scheme, "data") {
		s.dataURL(code, depth, isScriptSrc)
		return
	}
	s.network(value)
	if s.dir == "" || s.found[StaticCrossBundle] {
		return
	}
	normalized := strings.ReplaceAll(value, "\\", "/")
	if s.listed != nil {
		if hasURLSchemePrefix(normalized) || strings.HasPrefix(normalized, "//") {
			s.found[StaticExternalURL] = true
		} else if !s.listedReference(raw) {
			s.found[StaticCrossBundle] = true
		}
		return
	}
	var p string
	if u, err := url.Parse(normalized); err == nil {
		if u.IsAbs() || u.Host != "" || u.Path == "" {
			return
		}
		p = u.Path
	} else {
		// Fall back when a relative or rooted URL contains an invalid percent escape
		// (browsers still resolve ".." segments around malformed escapes).
		if strings.HasPrefix(normalized, "//") || hasURLSchemePrefix(normalized) {
			return
		}
		pathPart := normalized
		if i := strings.IndexAny(pathPart, "?#"); i >= 0 {
			pathPart = pathPart[:i]
		}
		p = decodePercentPermissive(pathPart)
		if p == "" {
			return
		}
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(p, "/") {
		full := strings.TrimPrefix(path.Clean(p), "/")
		if webTierPath(full) && full != s.dir && !strings.HasPrefix(full, s.dir+"/") {
			s.found[StaticCrossBundle] = true
		}
		return
	}
	resolved := path.Join(path.Dir(s.name), p)
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		s.found[StaticCrossBundle] = true
	}
}

func (s webFileScan) dataURL(rest string, depth int, isScriptSrc bool) {
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return
	}
	if len(payload) > PackageMost {
		payload = payload[:PackageMost]
	}
	parts := strings.Split(meta, ";")
	mediaType := strings.ToLower(strings.TrimSpace(parts[0]))
	isBase64 := false
	for _, part := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(part), "base64") {
			isBase64 = true
		}
	}
	var decoded string
	if isBase64 {
		cleaned := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
				return -1
			}
			return r
		}, decodePercentPermissive(payload))
		if b, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
			decoded = string(b)
		} else if b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
			decoded = string(b)
		} else {
			return
		}
	} else {
		decoded = decodePercentPermissive(payload)
	}
	decoded = webText(decoded)
	switch {
	case isScriptMediaType(mediaType) || (isScriptSrc && (mediaType == "" || mediaType == "text/plain")):
		s.script(decoded)
	case mediaType == "application/wasm":
		s.found[StaticDynamicCode] = true
	case mediaType == "text/css":
		s.css(decoded)
	case isMarkupMediaType(mediaType):
		if depth < maxMarkupDepth {
			s.markupDepth(decoded, depth+1)
		} else {
			s.script(decoded)
		}
	default:
		switch sniffWebContent(decoded) {
		case webHTML, webSVG:
			if depth < maxMarkupDepth {
				s.markupDepth(decoded, depth+1)
			} else {
				s.script(decoded)
			}
		case webWASM:
			s.found[StaticDynamicCode] = true
		}
	}
}

func isScriptMediaType(mediaType string) bool {
	switch mediaType {
	case "text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript",
		"application/x-javascript", "text/javascript1.0", "text/javascript1.1", "text/javascript1.2",
		"text/javascript1.3", "text/javascript1.4", "text/javascript1.5", "text/jscript", "text/livescript":
		return true
	}
	return strings.HasSuffix(mediaType, "+javascript")
}

func isMarkupMediaType(mediaType string) bool {
	switch mediaType {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		return true
	}
	return false
}

func hasURLSchemePrefix(s string) bool {
	scheme, _, ok := strings.Cut(s, ":")
	if !ok || scheme == "" {
		return false
	}
	for i := range len(scheme) {
		c := scheme[i]
		if i == 0 && !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func decodePercentPermissive(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := fromHex(s[i+1])
			lo, ok2 := fromHex(s[i+2])
			if ok1 && ok2 {
				out.WriteByte(hi<<4 | lo)
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}
