package commandgate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"mvdan.cc/sh/v3/syntax"
)

var (
	detachedTimeoutArgRe      = lazyre.New(`^[0-9]+(\.[0-9]+)?[smhd]?$`)
	detachedShellQuoteEscapes = strings.NewReplacer(`'`, `'\''`)
)

// detachedGateCurlFlags mirrors node's gateCurlFlags so detached edited-input
// canonicalization locates the exact body argument of an eligible gate command
// without accepting unknown flags or ambiguous data forms.
var detachedGateCurlFlags = map[string]bool{
	"--url-query":      true,
	"-G":               false,
	"--get":            false,
	"--data-urlencode": true,
	"-d":               true,
	"--data":           true,
	"--data-raw":       true,
	"-o":               true,
	"--output":         true,
	"-i":               false,
	"--include":        false,
	"-m":               true,
	"--max-time":       true,
	"-s":               false,
	"-S":               false,
	"-f":               false,
	"--compressed":     false,
	"-H":               true,
	"--header":         true,
	"--upload":         true,
	"-X":               true,
	"--request":        true,
}

type detachedBashBodyLoc struct {
	stages    [][]string
	bodyArg   int // index inside stages[0]
	bodyValue string
	spanStart int
	spanEnd   int
}

// EditedToolInput substitutes editedText for the single editable text
// field inside raw when raw matches one of the supported editable tool input
// shapes (Bash command gate, MCP gate tool args, or direct top-level JSON text)
// and its existing text strictly equals originalText.
//
// It returns:
//   - displayInput: valid JSON suitable for showing in the detached continuation text
//     (preserves original key order and omits HTML escaping for readability)
//   - canonicalInput: canonical JSON suitable for binding a grant's EditedFingerprint
//
// Any unsupported, ambiguous, dynamic, or mismatched input returns ok=false so
// callers fail closed without minting an EditedFingerprint.
func EditedToolInput(raw json.RawMessage, originalText, editedText string) (displayInput, canonicalInput json.RawMessage, ok bool) {
	if len(bytes.TrimSpace(raw)) == 0 || originalText == "" || editedText == "" || strings.TrimSpace(editedText) == "" || !utf8.ValidString(editedText) {
		return nil, nil, false
	}
	order, fields, ok := decodeUniqueJSONObject(raw)
	if !ok {
		return nil, nil, false
	}
	_, hasCmd := fields["command"]
	_, hasArgs := fields["args"]
	switch {
	case hasCmd && !hasArgs:
		return detachedEditedBashInput(order, fields, originalText, editedText)
	case hasArgs && !hasCmd:
		return detachedEditedGateArgsInput(order, fields, originalText, editedText)
	case !hasCmd && !hasArgs:
		return detachedEditedDirectJSONInput(order, fields, originalText, editedText)
	default:
		return nil, nil, false
	}
}

// CanonicalEditedCandidate canonicalizes a retry's ToolInput for
// matching against a detached grant's EditedFingerprint. Only the single editable JSON
// body (and its shell quoting in Bash commands) is canonicalized; every other
// field, flag, target, argument, and character of the text remains exact.
func CanonicalEditedCandidate(raw json.RawMessage) (json.RawMessage, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false
	}
	order, fields, ok := decodeUniqueJSONObject(raw)
	if !ok {
		return nil, false
	}
	_, hasCmd := fields["command"]
	_, hasArgs := fields["args"]
	switch {
	case hasCmd && !hasArgs:
		var cmd string
		if !decodeStrictJSONString(fields["command"], &cmd) || cmd == "" {
			return nil, false
		}
		loc, ok := locateDetachedBashBody(cmd)
		if !ok {
			return nil, false
		}
		if _, _, _, ok := decodeEditableJSONBody(loc.bodyValue); !ok {
			return nil, false
		}
		canonBody, err := proto.CanonicalJSON(json.RawMessage(loc.bodyValue))
		if err != nil {
			return nil, false
		}
		canonCmd := cmd[:loc.spanStart] + detachedShellQuote(string(canonBody)) + cmd[loc.spanEnd:]
		if !verifyRewrittenBashCommand(loc, canonCmd, string(canonBody)) {
			return nil, false
		}
		return buildCanonicalOuterInput(order, fields, "command", canonCmd)
	case hasArgs && !hasCmd:
		args, ok := decodeStrictJSONStringSlice(fields["args"])
		if !ok {
			return nil, false
		}
		bodyIdx, ok := locateDetachedGateArgsBody(args)
		if !ok {
			return nil, false
		}
		if _, _, _, ok := decodeEditableJSONBody(args[bodyIdx]); !ok {
			return nil, false
		}
		canonBody, err := proto.CanonicalJSON(json.RawMessage(args[bodyIdx]))
		if err != nil {
			return nil, false
		}
		canonArgs := append([]string(nil), args...)
		canonArgs[bodyIdx] = string(canonBody)
		return buildCanonicalOuterInput(order, fields, "args", canonArgs)
	case !hasCmd && !hasArgs:
		if _, _, _, ok := decodeEditableJSONBody(string(raw)); !ok {
			return nil, false
		}
		canon, err := proto.CanonicalJSON(raw)
		if err != nil {
			return nil, false
		}
		return canon, true
	default:
		return nil, false
	}
}

func detachedEditedBashInput(order []string, fields map[string]json.RawMessage, originalText, editedText string) (json.RawMessage, json.RawMessage, bool) {
	var cmd string
	if !decodeStrictJSONString(fields["command"], &cmd) || cmd == "" {
		return nil, nil, false
	}
	loc, ok := locateDetachedBashBody(cmd)
	if !ok {
		return nil, nil, false
	}
	bodyOrder, bodyFields, bodyText, ok := decodeEditableJSONBody(loc.bodyValue)
	if !ok || bodyText != originalText {
		return nil, nil, false
	}
	displayBody, canonBody, ok := replaceEditableJSONBodyText(bodyOrder, bodyFields, editedText)
	if !ok {
		return nil, nil, false
	}
	displayCmd := cmd[:loc.spanStart] + detachedShellQuote(string(displayBody)) + cmd[loc.spanEnd:]
	canonCmd := cmd[:loc.spanStart] + detachedShellQuote(string(canonBody)) + cmd[loc.spanEnd:]
	if !verifyRewrittenBashCommand(loc, displayCmd, string(displayBody)) ||
		!verifyRewrittenBashCommand(loc, canonCmd, string(canonBody)) {
		return nil, nil, false
	}
	displayInput, ok := buildDisplayOuterInput(order, fields, "command", displayCmd)
	if !ok {
		return nil, nil, false
	}
	canonInput, ok := buildCanonicalOuterInput(order, fields, "command", canonCmd)
	if !ok {
		return nil, nil, false
	}
	return displayInput, canonInput, true
}

func detachedEditedGateArgsInput(order []string, fields map[string]json.RawMessage, originalText, editedText string) (json.RawMessage, json.RawMessage, bool) {
	args, ok := decodeStrictJSONStringSlice(fields["args"])
	if !ok {
		return nil, nil, false
	}
	bodyIdx, ok := locateDetachedGateArgsBody(args)
	if !ok {
		return nil, nil, false
	}
	bodyOrder, bodyFields, bodyText, ok := decodeEditableJSONBody(args[bodyIdx])
	if !ok || bodyText != originalText {
		return nil, nil, false
	}
	displayBody, canonBody, ok := replaceEditableJSONBodyText(bodyOrder, bodyFields, editedText)
	if !ok {
		return nil, nil, false
	}
	displayArgs := append([]string(nil), args...)
	displayArgs[bodyIdx] = string(displayBody)
	canonArgs := append([]string(nil), args...)
	canonArgs[bodyIdx] = string(canonBody)
	// Round-trip verify that the rewritten args still uniquely identify the same body slot.
	if gotIdx, ok := locateDetachedGateArgsBody(displayArgs); !ok || gotIdx != bodyIdx {
		return nil, nil, false
	}
	if gotIdx, ok := locateDetachedGateArgsBody(canonArgs); !ok || gotIdx != bodyIdx {
		return nil, nil, false
	}
	displayInput, ok := buildDisplayOuterInput(order, fields, "args", displayArgs)
	if !ok {
		return nil, nil, false
	}
	canonInput, ok := buildCanonicalOuterInput(order, fields, "args", canonArgs)
	if !ok {
		return nil, nil, false
	}
	return displayInput, canonInput, true
}

func detachedEditedDirectJSONInput(order []string, fields map[string]json.RawMessage, originalText, editedText string) (json.RawMessage, json.RawMessage, bool) {
	textRaw, ok := fields["text"]
	if !ok {
		return nil, nil, false
	}
	var current string
	if !decodeStrictJSONString(textRaw, &current) || strings.TrimSpace(current) == "" || current != originalText {
		return nil, nil, false
	}
	return replaceEditableJSONBodyText(order, fields, editedText)
}

func locateDetachedGateArgsBody(args []string) (int, bool) {
	if len(args) < 3 {
		return -1, false
	}
	relIdx, ok := detachedGateBodyArgIndex(args[2:])
	if !ok {
		return -1, false
	}
	bodyIdx := 2 + relIdx
	bodyVal := args[bodyIdx]
	matches := 0
	for _, a := range args {
		if a == bodyVal {
			matches++
		}
	}
	if matches != 1 {
		return -1, false
	}
	return bodyIdx, true
}

func locateDetachedBashBody(cmd string) (detachedBashBodyLoc, bool) {
	tree, err := syntax.NewParser().Parse(strings.NewReader(cmd), "")
	if err != nil || len(tree.Stmts) != 1 {
		return detachedBashBodyLoc{}, false
	}
	var calls []*syntax.CallExpr
	var walk func(*syntax.Stmt) bool
	walk = func(st *syntax.Stmt) bool {
		if st.Background || st.Coprocess || st.Negated || len(st.Redirs) != 0 {
			return false
		}
		switch c := st.Cmd.(type) {
		case *syntax.CallExpr:
			calls = append(calls, c)
			return true
		case *syntax.BinaryCmd:
			return c.Op == syntax.Pipe && walk(c.X) && walk(c.Y)
		}
		return false
	}
	if !walk(tree.Stmts[0]) || len(calls) == 0 {
		return detachedBashBodyLoc{}, false
	}
	stages := make([][]string, len(calls))
	for i, c := range calls {
		if len(c.Assigns) != 0 || len(c.Args) == 0 {
			return detachedBashBodyLoc{}, false
		}
		words := make([]string, len(c.Args))
		for j, arg := range c.Args {
			val, dynamic := detachedShellWord(arg, false)
			if dynamic {
				return detachedBashBodyLoc{}, false
			}
			words[j] = val
		}
		stages[i] = words
	}
	words := stages[0]
	offset := 0
	if words[0] == "timeout" && len(words) > 2 && detachedTimeoutArgRe.MatchString(words[1]) {
		offset = 2
		words = words[2:]
	}
	if len(words) < 4 {
		return detachedBashBodyLoc{}, false
	}
	relIdx, ok := detachedGateBodyArgIndex(words[3:])
	if !ok {
		return detachedBashBodyLoc{}, false
	}
	bodyArg := offset + 3 + relIdx
	bodyWord := calls[0].Args[bodyArg]
	bodyVal, dynamic := detachedShellWord(bodyWord, true)
	if dynamic {
		return detachedBashBodyLoc{}, false
	}
	start, end := int(bodyWord.Pos().Offset()), int(bodyWord.End().Offset())
	if start < 0 || end < start || end > len(cmd) {
		return detachedBashBodyLoc{}, false
	}
	// Match editableLarkCall's uniqueness check across the entire statement.
	matchCount := 0
	syntax.Walk(tree.Stmts[0], func(node syntax.Node) bool {
		if w, ok := node.(*syntax.Word); ok {
			val, dyn := detachedShellWord(w, false)
			if !dyn && val == bodyVal {
				matchCount++
			}
		}
		return true
	})
	if matchCount != 1 {
		return detachedBashBodyLoc{}, false
	}
	return detachedBashBodyLoc{
		stages:    stages,
		bodyArg:   bodyArg,
		bodyValue: bodyVal,
		spanStart: start,
		spanEnd:   end,
	}, true
}

func verifyRewrittenBashCommand(orig detachedBashBodyLoc, rewrittenCmd, wantBody string) bool {
	got, ok := locateDetachedBashBody(rewrittenCmd)
	if !ok || len(got.stages) != len(orig.stages) || got.bodyArg != orig.bodyArg || got.bodyValue != wantBody {
		return false
	}
	for i := range orig.stages {
		if len(got.stages[i]) != len(orig.stages[i]) {
			return false
		}
		for j := range orig.stages[i] {
			if i == 0 && j == orig.bodyArg {
				continue
			}
			if got.stages[i][j] != orig.stages[i][j] {
				return false
			}
		}
	}
	return true
}

func detachedGateBodyArgIndex(rest []string) (int, bool) {
	if len(rest) == 0 {
		return -1, false
	}
	start := 0
	bodyIdx := -1
	hasData := false
	if strings.HasPrefix(rest[0], "{") {
		bodyIdx = 0
		start = 1
		hasData = true
	} else if strings.HasPrefix(rest[0], "[") || strings.HasPrefix(rest[0], "@") {
		return -1, false
	}
	for i := start; i < len(rest); i++ {
		f := rest[i]
		name, val, inline := strings.Cut(f, "=")
		if strings.HasPrefix(f, "-X") && len(f) > 2 {
			name, val, inline = "-X", f[2:], true
		}
		takes, known := detachedGateCurlFlags[name]
		if !known {
			return -1, false
		}
		valIdx := -1
		if takes && !inline {
			if i+1 >= len(rest) {
				return -1, false
			}
			i++
			val = rest[i]
			valIdx = i
		}
		switch name {
		case "-G", "--get", "--upload":
			return -1, false
		case "-d", "--data", "--data-raw", "--data-urlencode":
			if hasData || inline || valIdx < 0 {
				return -1, false
			}
			if (name == "-d" || name == "--data") && strings.HasPrefix(val, "@") {
				return -1, false
			}
			if name == "--data-urlencode" && strings.Contains(val, "@") {
				return -1, false
			}
			hasData = true
			bodyIdx = valIdx
		}
	}
	if !hasData || bodyIdx < 0 {
		return -1, false
	}
	return bodyIdx, true
}

// detachedShellWord evaluates a static shell word identically to node's
// executionWord. When strictBody is true, unquoted shell glob/brace/tilde
// characters are also rejected as dynamic so body quoting cannot expand at
// runtime.
func detachedShellWord(word *syntax.Word, strictBody bool) (value string, dynamic bool) {
	var out strings.Builder
	var walkParts func(parts []syntax.WordPart, inDblQuotes bool)
	walkParts = func(parts []syntax.WordPart, inDblQuotes bool) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				if writeDetachedUnescapedLit(&out, p.Value, inDblQuotes, strictBody) {
					dynamic = true
				}
			case *syntax.SglQuoted:
				if p.Dollar || inDblQuotes {
					dynamic = true
					continue
				}
				out.WriteString(p.Value)
			case *syntax.DblQuoted:
				if p.Dollar || inDblQuotes {
					dynamic = true
					continue
				}
				walkParts(p.Parts, true)
			default:
				dynamic = true
			}
		}
	}
	if word != nil {
		walkParts(word.Parts, false)
	}
	return out.String(), dynamic
}

func writeDetachedUnescapedLit(out *strings.Builder, s string, inDblQuotes, strictBody bool) (dynamic bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			if i+1 >= len(s) {
				return true
			}
			next := s[i+1]
			if next == '\n' {
				i++
				continue
			}
			if !inDblQuotes || next == '"' || next == '\\' || next == '$' || next == '`' {
				out.WriteByte(next)
				i++
				continue
			}
		}
		if strictBody {
			if s[i] == '$' {
				return true
			}
			if !inDblQuotes {
				switch s[i] {
				case '*', '?', '[', ']', '{', '}', ',', '~', '^', '#', '=', '!':
					return true
				}
			}
		}
		out.WriteByte(s[i])
	}
	return false
}

func detachedShellQuote(s string) string {
	return "'" + detachedShellQuoteEscapes.Replace(s) + "'"
}

const maxDetachedJSONDepth = 128

// validateUniqueJSONKeys recursively verifies that raw contains exactly one
// complete JSON value and that no JSON object at any nesting depth (including
// inside arrays) has duplicate keys.
func validateUniqueJSONKeys(raw json.RawMessage) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !validateUniqueJSONValue(dec, 0) {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

func validateUniqueJSONValue(dec *json.Decoder, depth int) bool {
	if depth > maxDetachedJSONDepth {
		return false
	}
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]struct{}{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return false
			}
			name, ok := key.(string)
			if !ok {
				return false
			}
			if _, dup := seen[name]; dup {
				return false
			}
			seen[name] = struct{}{}
			if !validateUniqueJSONValue(dec, depth+1) {
				return false
			}
		}
		end, err := dec.Token()
		return err == nil && end == json.Delim('}')
	case json.Delim('['):
		for dec.More() {
			if !validateUniqueJSONValue(dec, depth+1) {
				return false
			}
		}
		end, err := dec.Token()
		return err == nil && end == json.Delim(']')
	case json.Delim('}'), json.Delim(']'):
		return false
	default:
		return true
	}
}

func decodeUniqueJSONObject(raw json.RawMessage) ([]string, map[string]json.RawMessage, bool) {
	if !validateUniqueJSONKeys(raw) {
		return nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, nil, false
	}
	order := []string{}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		name, ok := key.(string)
		if _, dup := fields[name]; !ok || dup {
			return nil, nil, false
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, nil, false
		}
		order = append(order, name)
		fields[name] = val
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, false
	}
	return order, fields, true
}

func decodeEditableJSONBody(body string) ([]string, map[string]json.RawMessage, string, bool) {
	order, fields, ok := decodeUniqueJSONObject(json.RawMessage(body))
	if !ok {
		return nil, nil, "", false
	}
	textRaw, present := fields["text"]
	if !present {
		return nil, nil, "", false
	}
	var text string
	if !decodeStrictJSONString(textRaw, &text) || strings.TrimSpace(text) == "" {
		return nil, nil, "", false
	}
	return order, fields, text, true
}

func decodeStrictJSONString(raw json.RawMessage, out *string) bool {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(out); err != nil {
		return false
	}
	var extra json.RawMessage
	return dec.Decode(&extra) == io.EOF
}

func decodeStrictJSONStringSlice(raw json.RawMessage) ([]string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return nil, false
	}
	var out []string
	for dec.More() {
		var elem json.RawMessage
		if err := dec.Decode(&elem); err != nil {
			return nil, false
		}
		var s string
		if !decodeStrictJSONString(elem, &s) {
			return nil, false
		}
		out = append(out, s)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return out, true
}

func marshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func encodeOrderedJSONObject(order []string, fields map[string]json.RawMessage) (json.RawMessage, bool) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range order {
		if i > 0 {
			buf.WriteByte(',')
		}
		keyBytes, err := marshalJSONNoEscape(k)
		if err != nil {
			return nil, false
		}
		buf.Write(keyBytes)
		buf.WriteByte(':')
		var valBuf bytes.Buffer
		if err := json.Compact(&valBuf, fields[k]); err != nil {
			return nil, false
		}
		buf.Write(valBuf.Bytes())
	}
	buf.WriteByte('}')
	return json.RawMessage(buf.Bytes()), true
}

func replaceEditableJSONBodyText(order []string, fields map[string]json.RawMessage, editedText string) (displayBody, canonBody json.RawMessage, ok bool) {
	textBytes, err := marshalJSONNoEscape(editedText)
	if err != nil {
		return nil, nil, false
	}
	updated := make(map[string]json.RawMessage, len(fields))
	for k, v := range fields {
		updated[k] = v
	}
	updated["text"] = textBytes
	displayBody, ok = encodeOrderedJSONObject(order, updated)
	if !ok {
		return nil, nil, false
	}
	canonBody, err = proto.CanonicalJSON(displayBody)
	if err != nil {
		return nil, nil, false
	}
	return displayBody, canonBody, true
}

func buildDisplayOuterInput(order []string, fields map[string]json.RawMessage, key string, val any) (json.RawMessage, bool) {
	encoded, err := marshalJSONNoEscape(val)
	if err != nil {
		return nil, false
	}
	updated := make(map[string]json.RawMessage, len(fields))
	for k, v := range fields {
		updated[k] = v
	}
	updated[key] = encoded
	if !slices.Contains(order, key) {
		return nil, false
	}
	return encodeOrderedJSONObject(order, updated)
}

func buildCanonicalOuterInput(order []string, fields map[string]json.RawMessage, key string, val any) (json.RawMessage, bool) {
	encoded, err := json.Marshal(val)
	if err != nil {
		return nil, false
	}
	updated := make(map[string]json.RawMessage, len(fields))
	for k, v := range fields {
		updated[k] = v
	}
	updated[key] = encoded
	raw, ok := encodeOrderedJSONObject(order, updated)
	if !ok {
		return nil, false
	}
	canon, err := proto.CanonicalJSON(raw)
	if err != nil {
		return nil, false
	}
	return canon, true
}

// WrapEditedExecutionError appends the owner's approved edited_text notice to a
// downstream execution error while preserving the underlying error chain (%w).
func WrapEditedExecutionError(err error, editedText string) error {
	if err == nil {
		return nil
	}
	notice := proto.EditedExecutionErrorNotice(editedText)
	if notice == "" {
		return err
	}
	return fmt.Errorf("%w\n\n%s", err, notice)
}
