package larkgateport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

var (
	// larkCLIOpaqueHandlePrefixes are Lark-owned opaque handle prefixes observed across node lark-cli writes.
	larkCLIOpaqueHandlePrefixes = []string{"oc_", "ou_", "om_"}

	// namedReadVerbs name what a lark-cli command does when lark-cli cannot be asked (#11193):
	// a shortcut (`calendar +agenda`, `task +get-my-tasks`, `im +chat-messages-list`) or a generated
	// method (`calendar events list`) named by one of them only reads.
	namedReadVerbs     = map[string]bool{"fetch": true, "agenda": true, "search": true, "list": true, "get": true, "mget": true}
	namedLeadReadVerbs = map[string]bool{"get": true, "list": true}
	namedMethodRead    = map[string]bool{"list": true, "get": true, "search": true, "mget": true, "batch_get": true}

	cliReadExtraVerbs = map[string]bool{
		"read": true, "export": true, "download": true, "info": true,
		"meta": true, "raw_content": true, "schema": true, "help": true,
	}
)

// ShellJoinCLI joins argv for display only; execution always carries the original argv array.
func ShellJoinCLI(args []string, quote func(string) string) string {
	words := make([]string, len(args))
	for i, arg := range args {
		words[i] = quote(arg)
	}
	return strings.Join(words, " ")
}

// NamedRead reports whether a lark-cli command's positional words mark it as a read fallback
// when lark-cli reports no risk level (`<service> +<shortcut>` or `<service> <resource...> <method>`).
func NamedRead(words []string) bool {
	if len(words) < 2 {
		return false
	}
	last := words[len(words)-1]
	if name, shortcut := strings.CutPrefix(last, "+"); shortcut {
		if len(words) != 2 || name == "" {
			return false
		}
		parts := strings.Split(name, "-")
		return namedReadVerbs[parts[len(parts)-1]] || len(parts) > 1 && namedLeadReadVerbs[parts[0]]
	}
	for _, w := range words {
		if strings.HasPrefix(w, "+") {
			return false
		}
	}
	return len(words) >= 3 && namedMethodRead[last]
}

type parsedCLIFlags struct {
	title    []string
	markdown []string
	content  []string
	text     []string
	xml      []string
	mode     string
	jsonArgs []string
	values   []string
	fields   []string
	dryRun   bool
}

// ObserveLarkCLIWrite evaluates a node-side lark-cli write against Persona's Layer 1 observation-only
// visible-write boundary. It is strictly fail-open, never reads local files from disk, never mutates
// arguments, never blocks execution, and emits only anonymous observation codes & counts via logf.
func ObserveLarkCLIWrite(method, path string, args []string, body string, logf func(string, ...any)) visiblewrite.Result {
	flags := parseCLIObserveFlags(args)
	policy, ok := resolveLarkCLIPolicy(method, path, flags)
	if !ok {
		return visiblewrite.Result{}
	}

	argsJSON, extraSegments := buildCLIVisibleInputs(policy, flags, body)
	opts := make([]visiblewrite.PrepareOption, 0, 3)
	if len(argsJSON) > 0 {
		opts = append(opts, visiblewrite.WithArgsJSON(argsJSON))
	}
	if len(extraSegments) > 0 {
		opts = append(opts, visiblewrite.WithDeltaSegments(extraSegments))
	}
	opts = append(opts, visiblewrite.WithHandlePrefixes(larkCLIOpaqueHandlePrefixes))

	res := visiblewrite.PrepareVisibleWrite(policy, opts...)
	if res.HasFindings() && logf != nil {
		draftHash := computeCLIObserveDraftHash(policy.ToolName(), argsJSON, extraSegments)
		logf("visiblewrite: %s", formatCLIObserveLog(policy.ToolName(), res, draftHash))
	}
	return res
}

func parseCLIObserveFlags(args []string) parsedCLIFlags {
	var out parsedCLIFlags
	assign := func(key, val string) {
		switch key {
		case "--title":
			if strings.TrimSpace(val) != "" {
				out.title = append(out.title, val)
			}
		case "--markdown":
			if strings.TrimSpace(val) != "" {
				out.markdown = append(out.markdown, val)
			}
		case "--content":
			if strings.TrimSpace(val) != "" {
				out.content = append(out.content, val)
			}
		case "--text":
			if strings.TrimSpace(val) != "" {
				out.text = append(out.text, val)
			}
		case "--xml":
			if strings.TrimSpace(val) != "" {
				out.xml = append(out.xml, val)
			}
		case "--mode":
			out.mode = strings.TrimSpace(val)
		case "--data", "--json", "--params":
			if strings.TrimSpace(val) != "" {
				out.jsonArgs = append(out.jsonArgs, val)
			}
		case "--values":
			if strings.TrimSpace(val) != "" {
				out.values = append(out.values, val)
			}
		case "--fields":
			if strings.TrimSpace(val) != "" {
				out.fields = append(out.fields, val)
			}
		case "--dry-run":
			if parsed, err := strconv.ParseBool(strings.TrimSpace(val)); err == nil {
				out.dryRun = parsed
			} else {
				out.dryRun = true
			}
		}
	}

	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		if !strings.HasPrefix(tok, "--") {
			continue
		}
		if key, val, hasEq := strings.Cut(tok, "="); hasEq {
			assign(key, val)
			continue
		}
		if tok == "--dry-run" {
			out.dryRun = true
			continue
		}
		if tok == "--json" {
			if i+1 < len(args) {
				next := bytes.TrimSpace([]byte(args[i+1]))
				if len(next) > 0 && (next[0] == '{' || next[0] == '[') {
					i++
					assign(tok, args[i])
				}
			}
			continue
		}
		switch tok {
		case "--title", "--markdown", "--content", "--text", "--xml", "--mode", "--data", "--params", "--values", "--fields":
			if i+1 < len(args) {
				i++
				assign(tok, args[i])
			}
		}
	}
	return out
}

func resolveLarkCLIPolicy(method, rawPath string, flags parsedCLIFlags) (visiblewrite.ToolPolicy, bool) {
	if flags.dryRun {
		return visiblewrite.ToolPolicy{}, false
	}
	upperMethod := strings.ToUpper(strings.TrimSpace(method))
	if upperMethod == http.MethodGet || upperMethod == http.MethodHead || upperMethod == http.MethodDelete {
		return visiblewrite.ToolPolicy{}, false
	}
	cleanPath, _, _ := strings.Cut(strings.TrimSpace(rawPath), "?")
	trimmed := strings.Trim(cleanPath, "/")
	if trimmed == "" {
		return visiblewrite.ToolPolicy{}, false
	}
	lowPath := strings.ToLower(trimmed)
	segs := strings.Split(lowPath, "/")
	if len(segs) == 0 {
		return visiblewrite.ToolPolicy{}, false
	}

	isCLI := upperMethod == "" || upperMethod == "CLI"
	if isCLI && isCLIReadCommand(segs) {
		return visiblewrite.ToolPolicy{}, false
	}

	isXMLMode := len(flags.xml) > 0 || isXMLReplaceMode(flags.mode)

	switch {
	// OpenAPI REST paths.
	case strings.HasPrefix(lowPath, "open-apis/docx/") || strings.HasPrefix(lowPath, "open-apis/doc/"):
		if isXMLMode || strings.Contains(lowPath, "/blocks") || strings.Contains(lowPath, "block-replace") || strings.Contains(lowPath, "block_replace") {
			return visiblewrite.LookupBuiltin("larkcli:docs.block_replace")
		}
		if upperMethod == http.MethodPost && (strings.HasSuffix(lowPath, "/documents") || strings.HasSuffix(lowPath, "/create")) {
			return visiblewrite.LookupBuiltin("larkcli:docs.create")
		}
		return visiblewrite.LookupBuiltin("larkcli:docs.update")

	case strings.HasPrefix(lowPath, "open-apis/sheets/"):
		return visiblewrite.LookupBuiltin("larkcli:sheets.write")

	case strings.HasPrefix(lowPath, "open-apis/bitable/"):
		return visiblewrite.LookupBuiltin("larkcli:bitable.write")

	case strings.HasPrefix(lowPath, "open-apis/im/"):
		if strings.Contains(lowPath, "/reactions") || strings.Contains(lowPath, "/read_users") {
			return visiblewrite.ToolPolicy{}, false
		}
		if strings.Contains(lowPath, "/reply") || strings.Contains(lowPath, "/replies") {
			return visiblewrite.LookupBuiltin("larkcli:im.reply")
		}
		if strings.Contains(lowPath, "/messages") {
			return visiblewrite.LookupBuiltin("larkcli:im.send")
		}
		return visiblewrite.ToolPolicy{}, false

	// CLI shortcuts and generated resource commands.
	case segs[0] == "docs" || segs[0] == "docx":
		if isXMLMode || containsAnySegment(segs[1:], "+block-replace", "+block_replace", "block-replace", "block_replace", "blocks") {
			return visiblewrite.LookupBuiltin("larkcli:docs.block_replace")
		}
		if containsAnySegment(segs[1:], "+create", "create") || (upperMethod == http.MethodPost && len(segs) == 1) {
			return visiblewrite.LookupBuiltin("larkcli:docs.create")
		}
		if len(segs) > 1 || !isCLI {
			return visiblewrite.LookupBuiltin("larkcli:docs.update")
		}
		return visiblewrite.ToolPolicy{}, false

	case segs[0] == "sheets" || segs[0] == "sheet":
		if len(segs) > 1 || !isCLI {
			return visiblewrite.LookupBuiltin("larkcli:sheets.write")
		}
		return visiblewrite.ToolPolicy{}, false

	case segs[0] == "bitable" || segs[0] == "base":
		if len(segs) > 1 || !isCLI {
			return visiblewrite.LookupBuiltin("larkcli:bitable.write")
		}
		return visiblewrite.ToolPolicy{}, false

	case segs[0] == "im":
		if len(segs) < 2 {
			return visiblewrite.ToolPolicy{}, false
		}
		last := segs[len(segs)-1]
		if strings.Contains(last, "reaction") || strings.Contains(last, "download") || strings.Contains(last, "delete") {
			return visiblewrite.ToolPolicy{}, false
		}
		if last == "+messages-reply" || last == "+message-reply" || last == "+reply" || last == "reply" || last == "replies" {
			return visiblewrite.LookupBuiltin("larkcli:im.reply")
		}
		if last == "+messages-send" || last == "+message-send" || last == "+send" ||
			(containsAnySegment(segs[1:], "messages") && containsAnySegment(segs[1:], "create", "send", "post", "update", "patch")) {
			return visiblewrite.LookupBuiltin("larkcli:im.send")
		}
		return visiblewrite.ToolPolicy{}, false
	}
	return visiblewrite.ToolPolicy{}, false
}

func isCLIReadCommand(segs []string) bool {
	if len(segs) == 0 {
		return true
	}
	if NamedRead(segs) {
		return true
	}
	last := segs[len(segs)-1]
	if name, ok := strings.CutPrefix(last, "+"); ok {
		parts := strings.Split(name, "-")
		if cliReadExtraVerbs[parts[len(parts)-1]] || cliReadExtraVerbs[parts[0]] {
			return true
		}
		return false
	}
	return cliReadExtraVerbs[last] || namedMethodRead[last]
}

func isXMLReplaceMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "replace_range", "replace_block", "replace_blocks", "block_replace", "xml":
		return true
	default:
		return false
	}
}

func containsAnySegment(segs []string, targets ...string) bool {
	for _, seg := range segs {
		for _, target := range targets {
			if seg == target {
				return true
			}
		}
	}
	return false
}

func buildCLIVisibleInputs(policy visiblewrite.ToolPolicy, flags parsedCLIFlags, body string) ([]byte, []string) {
	merged := map[string]any{}
	var extra []string
	seenExtra := map[string]bool{}
	addExtra := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seenExtra[trimmed] {
			return
		}
		seenExtra[trimmed] = true
		extra = append(extra, s)
	}

	rawJSONSources := make([]string, 0, 1+len(flags.jsonArgs))
	if strings.TrimSpace(body) != "" {
		rawJSONSources = append(rawJSONSources, body)
	}
	rawJSONSources = append(rawJSONSources, flags.jsonArgs...)

	for _, raw := range rawJSONSources {
		trimmed := bytes.TrimSpace([]byte(raw))
		if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err == nil && len(obj) > 0 {
			for k, v := range obj {
				if _, exists := merged[k]; !exists {
					merged[k] = v
				}
			}
			collectDomainJSONSegments(policy.ToolName(), obj, addExtra)
		}
	}

	for _, raw := range flags.values {
		trimmed := bytes.TrimSpace([]byte(raw))
		if len(trimmed) == 0 {
			continue
		}
		var parsed any
		if err := json.Unmarshal(trimmed, &parsed); err == nil {
			collectBoundedStrings(parsed, 0, 128, addExtra)
		} else {
			addExtra(raw)
		}
	}
	for _, raw := range flags.fields {
		trimmed := bytes.TrimSpace([]byte(raw))
		if len(trimmed) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err == nil {
			collectBitableFieldStrings(obj, false, addExtra)
		}
	}

	setOrAppend := func(key string, vals []string) {
		if len(vals) == 0 {
			return
		}
		joined := strings.Join(vals, "\n")
		if _, exists := merged[key]; !exists {
			merged[key] = joined
		} else {
			addExtra(joined)
		}
	}
	setOrAppend("title", flags.title)
	setOrAppend("content", flags.content)
	setOrAppend("text", flags.text)
	setOrAppend("xml", flags.xml)
	if policy.ToolName() == "larkcli:docs.block_replace" {
		for _, md := range flags.markdown {
			addExtra(md)
		}
	} else {
		setOrAppend("markdown", flags.markdown)
	}

	// Unwrap Lark IM JSON-string content envelopes (e.g. `{"text":"..."}`) cleanly without losing literal text.
	if policy.ToolName() == "larkcli:im.send" || policy.ToolName() == "larkcli:im.reply" {
		if rawContent, ok := merged["content"].(string); ok {
			if unwrapped := unwrapLarkIMContent(rawContent); unwrapped != "" {
				merged["content"] = unwrapped
			}
		}
	}

	var encoded []byte
	if len(merged) > 0 {
		if raw, err := json.Marshal(merged); err == nil {
			encoded = raw
		}
	}
	return encoded, extra
}

func collectDomainJSONSegments(toolName string, obj map[string]any, add func(string)) {
	switch toolName {
	case "larkcli:sheets.write":
		if vr, ok := obj["valueRange"].(map[string]any); ok {
			if vals, ok := vr["values"]; ok {
				collectBoundedStrings(vals, 0, 128, add)
			}
		}
		if vrs, ok := obj["valueRanges"].([]any); ok {
			for _, elem := range vrs {
				if vr, ok := elem.(map[string]any); ok {
					if vals, ok := vr["values"]; ok {
						collectBoundedStrings(vals, 0, 128, add)
					}
				}
			}
		}
	case "larkcli:bitable.write":
		if fields, ok := obj["fields"].(map[string]any); ok {
			collectBitableFieldStrings(fields, true, add)
		}
		if records, ok := obj["records"].([]any); ok {
			for _, rec := range records {
				if rm, ok := rec.(map[string]any); ok {
					if fields, ok := rm["fields"].(map[string]any); ok {
						collectBitableFieldStrings(fields, false, add)
					}
				}
			}
		}
	case "larkcli:docs.block_replace", "larkcli:docs.update", "larkcli:docs.create":
		for _, key := range []string{"children", "blocks", "requests"} {
			if arr, ok := obj[key]; ok {
				collectDocxTextRuns(arr, 0, add)
			}
		}
	}
}

func collectBitableFieldStrings(fields map[string]any, skipMergedLowerFields bool, add func(string)) {
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		v := fields[k]
		trimmed := strings.TrimSpace(k)
		// Exact lowercase keys under top-level obj["fields"] are already extracted via
		// larkcli:bitable.write VisibleTextFields; uppercase columns, --fields, and records[].fields are not.
		if skipMergedLowerFields && (trimmed == "text" || trimmed == "content" || trimmed == "summary") {
			continue
		}
		switch strings.ToLower(trimmed) {
		case "record_id", "app_token", "table_id", "view_id", "field_id", "id":
			continue
		}
		collectBoundedStrings(v, 0, 64, add)
	}
}

func collectDocxTextRuns(node any, depth int, add func(string)) {
	if depth > 8 || node == nil {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if tr, ok := v["text_run"].(map[string]any); ok {
			if s, ok := tr["content"].(string); ok {
				add(s)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			collectDocxTextRuns(v[k], depth+1, add)
		}
	case []any:
		for _, elem := range v {
			collectDocxTextRuns(elem, depth+1, add)
		}
	}
}

func collectBoundedStrings(node any, depth, maxCount int, add func(string)) {
	count := 0
	var walk func(any, int)
	walk = func(n any, d int) {
		if n == nil || d > 4 || count >= maxCount {
			return
		}
		switch v := n.(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				add(v)
				count++
			}
		case []any:
			for _, elem := range v {
				walk(elem, d+1)
				if count >= maxCount {
					return
				}
			}
		}
	}
	walk(node, depth)
}

func unwrapLarkIMContent(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return ""
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return ""
	}
	var parts []string
	const maxParts = 128
	var walk func(any, int)
	walk = func(node any, depth int) {
		if node == nil || depth > 8 || len(parts) >= maxParts {
			return
		}
		switch v := node.(type) {
		case map[string]any:
			if title, ok := v["title"].(string); ok && strings.TrimSpace(title) != "" {
				parts = append(parts, title)
			}
			if text, ok := v["text"].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
			for _, k := range slices.Sorted(maps.Keys(v)) {
				switch k {
				case "title", "text", "tag", "href", "user_id", "image_key", "file_key", "style":
					continue
				}
				walk(v[k], depth+1)
				if len(parts) >= maxParts {
					return
				}
			}
		case []any:
			for _, elem := range v {
				walk(elem, depth+1)
				if len(parts) >= maxParts {
					return
				}
			}
		}
	}
	walk(doc, 0)
	if len(parts) > 0 {
		return strings.Join(parts, "\n")
	}
	return ""
}

func computeCLIObserveDraftHash(policyName string, argsJSON []byte, extraSegments []string) string {
	target := visiblewrite.NewPayloadTarget(visiblewrite.ChannelGeneric, "larkcli")
	if len(argsJSON) > 0 && len(extraSegments) == 0 {
		return visiblewrite.CanonicalToolRawJSONPayloadHash(policyName, argsJSON, target)
	}
	args := map[string]any{}
	if len(argsJSON) > 0 {
		args["args_json"] = string(argsJSON)
	}
	if len(extraSegments) > 0 {
		args["segments"] = extraSegments
	}
	return visiblewrite.CanonicalToolPayloadHash(policyName, args, target)
}

func formatCLIObserveLog(policyName string, res visiblewrite.Result, draftHash string) string {
	obs := res.Observations()
	codes := make([]string, 0, len(obs))
	for _, o := range obs {
		codes = append(codes, fmt.Sprintf("%s:%d", o.Code, o.Count))
	}
	shortHash := strings.TrimSpace(draftHash)
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	if shortHash != "" {
		return fmt.Sprintf("surface=larkcli policy=%s observations=%s internal_key_leaks=%d draft_hash=%s",
			policyName, strings.Join(codes, ","), res.InternalKeyLeakCount(), shortHash)
	}
	return fmt.Sprintf("surface=larkcli policy=%s observations=%s internal_key_leaks=%d",
		policyName, strings.Join(codes, ","), res.InternalKeyLeakCount())
}
