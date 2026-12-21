package larkgateport

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/shellcmd"
	"mvdan.cc/sh/v3/syntax"
)

const (
	maxGateDocRefBytes     = 512
	maxRawDocRefScanBytes  = 4096
	maxDocTokenBytes       = 128
	maxPostToolJSONObjects = 64
	maxPostToolDocCommands = 16
)

// DocWriteObservation is an immutable, zero-body summary of an observed CLI document write.
type DocWriteObservation struct {
	command string
	method  string
	path    string
	docRef  string
}

func (o DocWriteObservation) Command() string { return o.command }
func (o DocWriteObservation) Method() string  { return o.method }
func (o DocWriteObservation) Path() string    { return o.path }
func (o DocWriteObservation) DocRef() string  { return o.docRef }

type jsonString struct{ val string }

func (s *jsonString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '"' {
		return nil
	}
	var v string
	if json.Unmarshal(b, &v) == nil {
		s.val = v
	}
	return nil
}

type jsonOptionalInt struct {
	set bool
	val int
}

func (n *jsonOptionalInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil
	}
	var v int
	if json.Unmarshal(b, &v) == nil {
		n.set = true
		n.val = v
	}
	return nil
}

type jsonOptionalBool struct {
	set bool
	val bool
}

func (flag *jsonOptionalBool) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil
	}
	var v bool
	if json.Unmarshal(b, &v) == nil {
		flag.set = true
		flag.val = v
	}
	return nil
}

type jsonHasError struct{ flagged bool }

func (e *jsonHasError) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("false")) {
		return nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if json.Unmarshal(trimmed, &s) == nil && strings.TrimSpace(s) != "" {
			e.flagged = true
		}
	case '{':
		if len(trimmed) >= 2 && trimmed[len(trimmed)-1] == '}' && len(bytes.TrimSpace(trimmed[1:len(trimmed)-1])) == 0 {
			return nil
		}
		e.flagged = true
	case '[':
		if len(trimmed) >= 2 && trimmed[len(trimmed)-1] == ']' && len(bytes.TrimSpace(trimmed[1:len(trimmed)-1])) == 0 {
			return nil
		}
		e.flagged = true
	default:
		var num float64
		if json.Unmarshal(trimmed, &num) == nil {
			e.flagged = num != 0
		} else {
			e.flagged = true
		}
	}
	return nil
}

type gateMsgFields struct {
	Snake jsonString `json:"message_id"`
	Camel jsonString `json:"messageId"`
}

type gateMsgEnvelope struct {
	Data gateMsgFields `json:"data"`
	gateMsgFields
}

// ExtractGateMessageRef extracts the first non-empty message id among data.message_id,
// data.messageId, message_id, and messageId from a JSON response body (or "" if invalid/absent).
func ExtractGateMessageRef(respBody []byte) string {
	var env gateMsgEnvelope
	if !decodeJSONObjectRelaxed(respBody, &env) {
		return ""
	}
	for _, cand := range []jsonString{env.Data.Snake, env.Data.Camel, env.Snake, env.Camel} {
		if strings.TrimSpace(cand.val) != "" {
			return proto.CleanMessageRef(cand.val)
		}
	}
	return ""
}

type gateDocNested struct {
	DocumentToken jsonString `json:"document_id"`
}

type gateDocData struct {
	Document      gateDocNested `json:"document"`
	DocumentToken jsonString    `json:"document_id"`
	DocToken      jsonString    `json:"doc_token"`
	URL           jsonString    `json:"url"`
}

type gateDocRespEnvelope struct {
	Code          jsonOptionalInt  `json:"code"`
	Ok            jsonOptionalBool `json:"ok"`
	Success       jsonOptionalBool `json:"success"`
	ErrFlag       jsonHasError     `json:"error"`
	Data          gateDocData      `json:"data"`
	DocumentToken jsonString       `json:"document_id"`
	DocToken      jsonString       `json:"doc_token"`
	URL           jsonString       `json:"url"`
}

func (env gateDocRespEnvelope) hasFailure() bool {
	return (env.Code.set && env.Code.val != 0) ||
		(env.Ok.set && !env.Ok.val) ||
		(env.Success.set && !env.Success.val) ||
		env.ErrFlag.flagged
}

func (env gateDocRespEnvelope) docRef() string {
	for _, cand := range []jsonString{
		env.Data.Document.DocumentToken,
		env.Data.DocumentToken,
		env.Data.DocToken,
	} {
		if ref := sanitizeDocRefTokenOrURL(cand.val); ref != "" {
			return ref
		}
	}
	if ref := sanitizeDocURL(env.Data.URL.val); ref != "" {
		return ref
	}
	for _, cand := range []jsonString{env.DocumentToken, env.DocToken} {
		if ref := sanitizeDocRefTokenOrURL(cand.val); ref != "" {
			return ref
		}
	}
	return sanitizeDocURL(env.URL.val)
}

type gateDocReqEnvelope struct {
	URL           jsonString `json:"url"`
	DocToken      jsonString `json:"doc_token"`
	DocumentToken jsonString `json:"document_id"`
	DocURL        jsonString `json:"doc_url"`
	FileToken     jsonString `json:"file_token"`
	FileFormat    jsonString `json:"file_type"`
}

// ExtractGateDocRef extracts a sanitized document reference (URL with query/fragment stripped, or
// clean document token) strictly for document-like write routes (open-apis/docx/, open-apis/doc/,
// docx/, docs/, documents/). It performs zero IO and never returns raw document body text.
func ExtractGateDocRef(routePath string, reqBody, respBody []byte) string {
	if !isDocumentWriteRoute(routePath) || isDocumentConvertUtilityRoute(routePath) {
		return ""
	}
	ref, failed := extractDocRefFromRespJSON(respBody)
	if failed {
		return ""
	}
	if ref != "" {
		return ref
	}
	if ref := extractDocRefFromReqJSON(reqBody); ref != "" {
		return ref
	}
	return extractDocRefFromRoutePath(routePath)
}

func extractDocRefFromRespJSON(respBody []byte) (ref string, failed bool) {
	var env gateDocRespEnvelope
	if !decodeJSONObjectRelaxed(respBody, &env) {
		return "", false
	}
	if env.hasFailure() {
		return "", true
	}
	return env.docRef(), false
}

func extractDocRefFromReqJSON(reqBody []byte) string {
	var env gateDocReqEnvelope
	if !decodeJSONObjectRelaxed(reqBody, &env) {
		return ""
	}
	if ref := sanitizeDocURL(env.URL.val); ref != "" {
		return ref
	}
	for _, cand := range []jsonString{env.DocToken, env.DocumentToken} {
		if ref := sanitizeDocRefTokenOrURL(cand.val); ref != "" {
			return ref
		}
	}
	if ref := sanitizeDocURL(env.DocURL.val); ref != "" {
		return ref
	}
	var prefix string
	switch strings.ToLower(strings.TrimSpace(env.FileFormat.val)) {
	case "doc":
		prefix = "feishu:docs/"
	case "docx":
		prefix = "feishu:docx/"
	case "wiki":
		prefix = "feishu:wiki/"
	}
	if prefix != "" {
		return normalizeTypedFileToken(env.FileToken.val, prefix)
	}
	return ""
}

func normalizeTypedFileToken(raw, prefix string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRawDocRefScanBytes || !utf8.ValidString(s) || hasControlOrSpace(s) {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "feishu:") {
		return sanitizeDocRefTokenOrURL(s)
	}
	if kind, rest, ok := strings.Cut(s, "/"); ok {
		switch strings.ToLower(kind) {
		case "docs", "docx", "wiki":
			if tok := cleanDocPathToken(rest); tok != "" {
				return "feishu:" + strings.ToLower(kind) + "/" + tok
			}
			return ""
		}
		return ""
	}
	if tok := cleanDocPathToken(s); tok != "" && len(prefix)+len(tok) <= maxGateDocRefBytes {
		return prefix + tok
	}
	return ""
}

func isDocumentWriteRoute(routePath string) bool {
	segs, ok := parseSafeRouteSegments(routePath)
	if !ok {
		return false
	}
	first := strings.ToLower(segs[0])
	switch first {
	case "open-apis":
		return len(segs) >= 2 && (strings.EqualFold(segs[1], "docx") || strings.EqualFold(segs[1], "doc"))
	case "docx", "docs", "documents":
		return true
	}
	return false
}

func isDocumentConvertUtilityRoute(routePath string) bool {
	segs, ok := parseSafeRouteSegments(routePath)
	if !ok {
		return true
	}
	if len(segs) >= 6 && strings.EqualFold(segs[0], "open-apis") &&
		(strings.EqualFold(segs[1], "docx") || strings.EqualFold(segs[1], "doc")) &&
		strings.EqualFold(segs[3], "documents") &&
		strings.EqualFold(segs[4], "blocks") &&
		strings.EqualFold(segs[5], "convert") {
		return true
	}
	if len(segs) >= 4 && strings.EqualFold(segs[0], "open-apis") &&
		(strings.EqualFold(segs[1], "docx") || strings.EqualFold(segs[1], "doc")) &&
		strings.EqualFold(segs[3], "convert") {
		return true
	}
	return false
}

func extractDocRefFromRoutePath(routePath string) string {
	segs, ok := parseSafeRouteSegments(routePath)
	if !ok || len(segs) < 2 {
		return ""
	}
	if strings.EqualFold(segs[0], "open-apis") && len(segs) >= 3 {
		if strings.EqualFold(segs[1], "docx") {
			for i := 2; i < len(segs); i++ {
				if strings.EqualFold(segs[i], "documents") {
					if i+1 < len(segs) {
						return cleanDocPathToken(segs[i+1])
					}
					return ""
				}
			}
			return ""
		}
		if strings.EqualFold(segs[1], "doc") {
			for i := 2; i < len(segs); i++ {
				if strings.EqualFold(segs[i], "documents") {
					if i+1 < len(segs) {
						return cleanDocPathToken(segs[i+1])
					}
					return ""
				}
			}
			if len(segs) >= 4 {
				return cleanDocPathToken(segs[3])
			}
			return ""
		}
		return ""
	}
	first := strings.ToLower(segs[0])
	if first == "docx" || first == "docs" || first == "documents" {
		return cleanDocPathToken(segs[1])
	}
	return ""
}

func parseSafeRouteSegments(rawPath string) ([]string, bool) {
	if rawPath == "" || !utf8.ValidString(rawPath) || strings.ContainsAny(rawPath, "#\\") {
		return nil, false
	}
	for _, r := range rawPath {
		if unicode.IsControl(r) {
			return nil, false
		}
	}
	beforeQuery, _, _ := strings.Cut(rawPath, "?")
	if hasControlOrSpace(beforeQuery) {
		return nil, false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(beforeQuery, "/"), "/")
	if trimmed == "" {
		return nil, false
	}
	rawSegs := strings.Split(trimmed, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, rawSeg := range rawSegs {
		if rawSeg == "" || rawSeg == "." || rawSeg == ".." {
			return nil, false
		}
		unesc, err := url.PathUnescape(rawSeg)
		if err != nil || unesc == "" || unesc == "." || unesc == ".." || strings.ContainsAny(unesc, "/\\") {
			return nil, false
		}
		for _, r := range unesc {
			if unicode.IsControl(r) {
				return nil, false
			}
		}
		segs = append(segs, unesc)
	}
	return segs, true
}

func cleanDocPathToken(raw string) string {
	if isReservedDocSegment(raw) {
		return ""
	}
	return cleanGateDocToken(raw)
}

func sanitizeDocRefTokenOrURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRawDocRefScanBytes || !utf8.ValidString(s) || hasControlOrSpace(s) {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
		return sanitizeDocURL(s)
	}
	if strings.HasPrefix(strings.ToLower(s), "feishu:") {
		rest := s[len("feishu:"):]
		kind, tok, ok := strings.Cut(rest, "/")
		kind = strings.ToLower(kind)
		if ok && (kind == "docx" || kind == "docs" || kind == "wiki") {
			if clean := cleanDocPathToken(tok); clean != "" && len("feishu:")+len(kind)+1+len(clean) <= maxGateDocRefBytes {
				return "feishu:" + kind + "/" + clean
			}
		}
		return ""
	}
	return cleanDocPathToken(s)
}

func sanitizeDocURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRawDocRefScanBytes || !utf8.ValidString(s) || hasControlOrSpace(s) {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	u.Scheme = scheme
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	out := u.String()
	if len(out) > maxGateDocRefBytes || hasControlOrSpace(out) {
		return ""
	}
	return out
}

func cleanGateDocToken(raw string) string {
	if raw == "" || len(raw) > maxDocTokenBytes || len(raw) > maxGateDocRefBytes {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return ""
		}
	}
	return raw
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func isReservedDocSegment(seg string) bool {
	switch strings.ToLower(strings.TrimSpace(seg)) {
	case "v1", "v2", "v3", "v4",
		"space", "spaces", "settings", "blocks", "create", "documents",
		"convert", "nodes", "get_node", "edit", "new", "list", "search",
		"batch_update", "content", "meta", "raw_content",
		"comments", "comment", "replies", "reply", "resolve", "share", "password", "table", "update",
		"export", "import", "permissions", "copy", "move", "download":
		return true
	}
	return false
}

func decodeJSONObjectRelaxed(raw []byte, dst any) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return false
	}
	_ = json.Unmarshal(trimmed, dst)
	return true
}

// --- PostToolUse observe-only CLI document write observer (zero IO) ---

type postToolBashInput struct {
	Command jsonString `json:"command"`
	Cmd     jsonString `json:"cmd"`
}

type postToolBashResponse struct {
	ExitCode        jsonOptionalInt  `json:"exit_code"`
	ExitCodeCamel   jsonOptionalInt  `json:"exitCode"`
	ReturnCode      jsonOptionalInt  `json:"returnCode"`
	ReturnCodeSnake jsonOptionalInt  `json:"return_code"`
	Code            jsonOptionalInt  `json:"code"`
	Interrupted     jsonOptionalBool `json:"interrupted"`
	Failed          jsonOptionalBool `json:"is_error"`
	FailedCamel     jsonOptionalBool `json:"isError"`
	Ok              jsonOptionalBool `json:"ok"`
	Success         jsonOptionalBool `json:"success"`
	Stdout          jsonString       `json:"stdout"`
	Output          jsonString       `json:"output"`
	Content         jsonString       `json:"content"`
	ErrFlag         jsonHasError     `json:"error"`
}

// ObservePostToolDocWrite inspects a PostToolUse shell tool invocation for a succeeded
// `lark-cli docs +create` or `lark-cli docs +update` call and returns its first sanitized document
// reference. It never opens or reads any local file (such as `--content @path`), skips failures
// and `--dry-run`, and returns false when no document reference can be extracted.
func ObservePostToolDocWrite(toolName string, toolInput, toolResponse []byte) (DocWriteObservation, bool) {
	obs, _ := observePostToolDocWrites(toolName, toolInput, toolResponse)
	if len(obs) == 0 {
		return DocWriteObservation{}, false
	}
	return obs[0], true
}

// PostToolDocWriteEvent builds an observe-only proto.LarkSent event for the first succeeded
// `lark-cli docs +create/+update` command in a PostToolUse invocation.
func PostToolDocWriteEvent(toolName string, toolInput, toolResponse []byte, sessionID string) (sent proto.LarkSent, ok, missingRef bool) {
	events, noRef := PostToolDocWriteEvents(toolName, toolInput, toolResponse, sessionID)
	if len(events) == 0 {
		return proto.LarkSent{}, false, noRef
	}
	return events[0], true, false
}

// PostToolDocWriteEvents builds observe-only proto.LarkSent events for all succeeded, deduplicated
// `lark-cli docs +create/+update` commands in a PostToolUse invocation (capped at
// maxPostToolDocCommands). missingRef is true when at least one matched command had no extractable
// document reference.
func PostToolDocWriteEvents(toolName string, toolInput, toolResponse []byte, sessionID string) (events []proto.LarkSent, missingRef bool) {
	obs, noRef := observePostToolDocWrites(toolName, toolInput, toolResponse)
	if len(obs) == 0 {
		return nil, noRef
	}
	sid := strings.TrimSpace(sessionID)
	events = make([]proto.LarkSent, 0, len(obs))
	for _, o := range obs {
		events = append(events, proto.LarkSent{
			Command:    o.command,
			Method:     o.method,
			Path:       o.path,
			SessionID:  sid,
			DocRef:     o.docRef,
			LetThrough: proto.LarkLetThrough{Kind: proto.LarkThroughObserve},
		})
	}
	return events, noRef
}

type matchedCLIDocWrite struct {
	subcmd  string
	flagDoc string
}

func observePostToolDocWrites(toolName string, toolInput, toolResponse []byte) (obs []DocWriteObservation, missingRef bool) {
	if !isShellExecTool(toolName) || !bytes.Contains(toolInput, []byte("lark-cli")) {
		return nil, false
	}
	var in postToolBashInput
	if !decodeJSONObjectRelaxed(toolInput, &in) {
		return nil, false
	}
	cmd := strings.TrimSpace(in.Command.val)
	if cmd == "" {
		cmd = strings.TrimSpace(in.Cmd.val)
	}
	if cmd == "" || !strings.Contains(cmd, "lark-cli") {
		return nil, false
	}
	matches := findLarkCLIDocWrites(cmd)
	if len(matches) == 0 {
		return nil, false
	}
	respRef, failed := inspectPostToolResponse(toolResponse)
	if failed {
		return nil, false
	}
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		ref := sanitizeDocRefTokenOrURL(m.flagDoc)
		// Only borrow a single response ref when unambiguous (one matched command).
		if ref == "" && len(matches) == 1 {
			ref = respRef
		}
		if ref == "" {
			missingRef = true
			continue
		}
		key := m.subcmd + "\x00" + ref
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		obs = append(obs, DocWriteObservation{
			command: "lark-cli",
			method:  http.MethodPost,
			path:    "/docs/" + m.subcmd,
			docRef:  ref,
		})
		if len(obs) >= maxPostToolDocCommands {
			break
		}
	}
	return obs, missingRef
}

func isShellExecTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "bash", "shell", "shell_command", "exec_command":
		return true
	}
	return false
}

func findLarkCLIDocWrites(cmd string) []matchedCLIDocWrite {
	var out []matchedCLIDocWrite
	tree, err := syntax.NewParser().Parse(strings.NewReader(cmd), "")
	if err == nil && tree != nil {
		syntax.Walk(tree, func(node syntax.Node) bool {
			if len(out) >= maxPostToolDocCommands*2 {
				return false
			}
			call, isCall := node.(*syntax.CallExpr)
			if !isCall || len(call.Args) == 0 {
				return true
			}
			words := make([]string, len(call.Args))
			for i, arg := range call.Args {
				val, dynamic, _ := shellcmd.DecodeWord(arg, nil)
				if !dynamic {
					words[i] = val
				}
			}
			if sc, doc, matched := matchLarkCLIDocWriteArgs(words); matched {
				out = append(out, matchedCLIDocWrite{subcmd: sc, flagDoc: doc})
			}
			return true
		})
		return out
	}
	for _, chunk := range splitBasicShellCommands(cmd) {
		if len(out) >= maxPostToolDocCommands*2 {
			break
		}
		if sc, doc, matched := matchLarkCLIDocWriteArgs(chunk); matched {
			out = append(out, matchedCLIDocWrite{subcmd: sc, flagDoc: doc})
		}
	}
	return out
}

func isDocRefFlag(name string) bool {
	switch name {
	case "--doc", "--doc-id", "--doc-url", "--doc-token", "--document":
		return true
	}
	return false
}

func matchLarkCLIDocWriteArgs(words []string) (subcmd, flagDoc string, ok bool) {
	words = stripCommandWrappers(words)
	if len(words) < 3 || !isLarkCLIBinary(words[0]) {
		return "", "", false
	}
	var positional []string
	var urlFlag string
	var dryRun bool
	for i := 1; i < len(words); i++ {
		w := words[i]
		if w == "" {
			continue
		}
		if w == "--" {
			break
		}
		if strings.HasPrefix(w, "-") {
			if name, val, hasEq := strings.Cut(w, "="); hasEq {
				switch {
				case isDocRefFlag(name):
					if !strings.HasPrefix(val, "@") {
						flagDoc = val
					}
				case name == "--url":
					if !strings.HasPrefix(val, "@") {
						urlFlag = val
					}
				case name == "--dry-run":
					dryRun = !strings.EqualFold(strings.TrimSpace(val), "false") && strings.TrimSpace(val) != "0"
				}
				continue
			}
			if w == "--dry-run" {
				dryRun = true
				continue
			}
			if isDocRefFlag(w) {
				if i+1 < len(words) {
					i++
					if !strings.HasPrefix(words[i], "@") {
						flagDoc = words[i]
					}
				}
				continue
			}
			if w == "--url" {
				if i+1 < len(words) {
					i++
					if !strings.HasPrefix(words[i], "@") {
						urlFlag = words[i]
					}
				}
				continue
			}
			if larkCLIFlagTakesValue(w) && i+1 < len(words) {
				i++
			}
			continue
		}
		positional = append(positional, w)
	}
	if dryRun || len(positional) < 2 {
		return "", "", false
	}
	if positional[0] == "docs" && (positional[1] == "+create" || positional[1] == "+update") {
		if positional[1] == "+update" && flagDoc == "" && urlFlag != "" {
			flagDoc = urlFlag
		}
		return positional[1], flagDoc, true
	}
	return "", "", false
}

func stripCommandWrappers(words []string) []string {
	for len(words) > 0 {
		w := words[0]
		if w == "" {
			return nil
		}
		if strings.Contains(w, "=") && !strings.HasPrefix(w, "=") && !strings.HasPrefix(w, "-") {
			words = words[1:]
			continue
		}
		switch w {
		case "env", "command", "nohup":
			words = words[1:]
		case "timeout":
			if len(words) < 3 {
				return nil
			}
			words = words[2:]
		default:
			return words
		}
	}
	return words
}

func isLarkCLIBinary(word string) bool {
	if word == "" || strings.HasPrefix(word, "-") {
		return false
	}
	clean := strings.TrimPrefix(word, "=")
	return path.Base(strings.ReplaceAll(clean, "\\", "/")) == "lark-cli"
}

func larkCLIFlagTakesValue(flag string) bool {
	switch flag {
	case "--title", "--markdown", "--content", "--text", "--xml", "--mode",
		"--data", "--json", "--params", "--values", "--fields",
		"--profile", "--config", "--format", "--as", "--output",
		"--folder", "--folder-token", "--wiki-node", "--parent",
		"--doc", "--doc-id", "--doc-url", "--document", "--doc-token", "--url", "--account", "--tenant",
		"--env", "--host", "--file", "--block", "--block-id",
		"-p", "-c", "-f", "-o":
		return true
	}
	return false
}

func splitBasicShellCommands(cmd string) [][]string {
	var commands [][]string
	var words []string
	var cur strings.Builder
	var quote byte
	inWord := false
	flushWord := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	flushCmd := func() {
		flushWord()
		if len(words) > 0 {
			commands = append(commands, words)
			words = nil
		}
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if quote == '"' && c == '\\' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case ';', '\n':
			flushCmd()
		case '&', '|':
			if i+1 < len(cmd) && cmd[i+1] == c {
				i++
			}
			flushCmd()
		case ' ', '\t', '\r':
			flushWord()
		case '\'', '"':
			quote = c
			inWord = true
		case '\\':
			inWord = true
			if i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
			}
		default:
			inWord = true
			cur.WriteByte(c)
		}
	}
	flushCmd()
	return commands
}

func inspectPostToolResponse(raw []byte) (docRef string, failed bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil {
			return "", false
		}
		return inspectPostToolText(text)
	}
	if trimmed[0] == '{' {
		var env postToolBashResponse
		if !decodeJSONObjectRelaxed(trimmed, &env) {
			return "", false
		}
		if (env.ExitCode.set && env.ExitCode.val != 0) ||
			(env.ExitCodeCamel.set && env.ExitCodeCamel.val != 0) ||
			(env.ReturnCode.set && env.ReturnCode.val != 0) ||
			(env.ReturnCodeSnake.set && env.ReturnCodeSnake.val != 0) ||
			(env.Code.set && env.Code.val != 0) ||
			(env.Interrupted.set && env.Interrupted.val) ||
			(env.Failed.set && env.Failed.val) ||
			(env.FailedCamel.set && env.FailedCamel.val) ||
			(env.Ok.set && !env.Ok.val) ||
			(env.Success.set && !env.Success.val) ||
			env.ErrFlag.flagged {
			return "", true
		}
		var foundRef string
		for _, text := range []jsonString{env.Stdout, env.Output, env.Content} {
			if strings.TrimSpace(text.val) == "" {
				continue
			}
			ref, innerFailed := inspectPostToolText(text.val)
			if innerFailed {
				return "", true
			}
			if foundRef == "" && ref != "" {
				foundRef = ref
			}
		}
		if foundRef != "" {
			return foundRef, false
		}
		return extractDocRefFromRespJSON(trimmed)
	}
	return inspectPostToolText(string(trimmed))
}

func inspectPostToolText(text string) (docRef string, failed bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "Error:") || hasNonZeroExitLine(trimmed) {
		return "", true
	}
	var firstRef string
	for pos, objects := 0, 0; pos < len(trimmed) && objects < maxPostToolJSONObjects; {
		rel := strings.IndexByte(trimmed[pos:], '{')
		if rel < 0 {
			break
		}
		start := pos + rel
		dec := json.NewDecoder(strings.NewReader(trimmed[start:]))
		var env gateDocRespEnvelope
		err := dec.Decode(&env)
		var typeErr *json.UnmarshalTypeError
		if err != nil && !errors.As(err, &typeErr) {
			pos = start + 1
			continue
		}
		objects++
		if env.hasFailure() {
			return "", true
		}
		if firstRef == "" {
			firstRef = env.docRef()
		}
		adv := int(dec.InputOffset())
		if adv <= 0 {
			adv = 1
		}
		pos = start + adv
	}
	if firstRef != "" {
		return firstRef, false
	}
	if ref := scanTextForDocURL(trimmed); ref != "" {
		return ref, false
	}
	return scanTextForDocPath(trimmed), false
}

func hasNonZeroExitLine(text string) bool {
	for _, prefix := range []string{"Exit code ", "exit code ", "exit status "} {
		idx := 0
		for idx < len(text) {
			pos := strings.Index(text[idx:], prefix)
			if pos < 0 {
				break
			}
			start := idx + pos + len(prefix)
			if start < len(text) && text[start] >= '1' && text[start] <= '9' {
				return true
			}
			idx = start
		}
	}
	return false
}

func scanTextForDocURL(text string) string {
	n := len(text)
	for i := 0; i < n; {
		if (i == 0 || !isASCIIAlpha(text[i-1])) &&
			((n-i >= 8 && strings.EqualFold(text[i:i+8], "https://")) ||
				(n-i >= 7 && strings.EqualFold(text[i:i+7], "http://"))) {
			start := i
			for i < n {
				r, sz := utf8.DecodeRuneInString(text[i:])
				if isScanTerminator(r) {
					break
				}
				i += sz
			}
			cand := strings.TrimRight(text[start:i], ".,;:!?)")
			if clean := sanitizeDocURL(cand); clean != "" && urlHasDocSegment(clean) {
				return clean
			}
			continue
		}
		i++
	}
	return ""
}

func urlHasDocSegment(cleanURL string) bool {
	u, err := url.Parse(cleanURL)
	if err != nil {
		return false
	}
	segs, ok := parseSafeRouteSegments(u.EscapedPath())
	if !ok {
		return false
	}
	for i := 0; i+1 < len(segs); i++ {
		switch strings.ToLower(segs[i]) {
		case "docx", "wiki", "docs":
			if cleanDocPathToken(segs[i+1]) != "" {
				return true
			}
		}
	}
	return false
}

func scanTextForDocPath(text string) string {
	for _, kind := range []string{"docx", "wiki", "docs"} {
		marker := "/" + kind + "/"
		idx := 0
		for idx < len(text) {
			pos := strings.Index(text[idx:], marker)
			if pos < 0 {
				break
			}
			start := idx + pos + len(marker)
			if matchPos := idx + pos; matchPos > 0 && !isPathPrefixBoundary(text[matchPos-1]) {
				idx = start
				continue
			}
			end := start
			for end < len(text) && end-start < maxDocTokenBytes+1 {
				c := text[end]
				if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
					break
				}
				end++
			}
			if tok := cleanDocPathToken(text[start:end]); tok != "" {
				return "feishu:" + kind + "/" + tok
			}
			idx = start
		}
	}
	return ""
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isPathPrefixBoundary(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', ':', '(', '[', '{', '=', ',':
		return true
	}
	return false
}

func isScanTerminator(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '<', '>', '"', '\'', ')', ']', '}', '`', '\\',
		'。', '，', '；', '：', '）', '】', '》', '、':
		return true
	}
	return unicode.IsControl(r)
}
