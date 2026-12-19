package toolcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	reportMinimalExample = `{"kind":"progress","text":"Summary of progress","evidence":["command output or link"]}`
	reportWaitHint       = `{"waiting_on":"user|external|dependency|date","wait_target":{"kind":"pr|issue|todo|chat|url|time","ref":"..."},"reason":"...","until":"2026-01-01T00:00:00Z"}`
)

// readJSONFile reads a JSON argument payload from path (or stdin when path is "-"), bounded by stdinMost.
func readJSONFile(path string, stdin io.Reader) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("--json-file needs a file path (or - for stdin)")
	}
	if path == "-" {
		return readStdin(stdin)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("--json-file %s: %w", path, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, stdinMost+1))
	if err != nil {
		return nil, fmt.Errorf("--json-file %s: %w", path, err)
	}
	if len(b) > stdinMost {
		return nil, fmt.Errorf("--json-file %s: more than %d bytes (1 MiB), nothing was sent", path, stdinMost)
	}
	return b, nil
}

// lookupToolSchema resolves a built-in tool's schema for --schema / --example introspection.
func lookupToolSchema(name string) (prompts.MCPTool, bool) {
	if t, ok := prompts.LookupTool(name, "en"); ok {
		return t, true
	}
	switch name {
	case "task_plan":
		return prompts.LookupTool("leader_task_plan", "en")
	case "task_review":
		return prompts.LookupTool("leader_task_review", "en")
	}
	return prompts.MCPTool{}, false
}

// printToolSchema writes the pretty-printed JSON input schema for tool name to stdout.
func printToolSchema(name string, stdout io.Writer, out failer) int {
	t, ok := lookupToolSchema(name)
	if !ok {
		return out.fail(exitUsage, fmt.Sprintf("no built-in schema for tool %q", name), 0)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, t.InputSchema, "", "  "); err != nil {
		fmt.Fprintln(stdout, string(t.InputSchema))
		return exitOK
	}
	fmt.Fprintln(stdout, pretty.String())
	return exitOK
}

// printToolExample writes a minimal valid JSON argument object for tool name to stdout.
func printToolExample(name string, stdout io.Writer, out failer) int {
	ex, ok := toolExample(name)
	if !ok {
		return out.fail(exitUsage, fmt.Sprintf("no built-in example for tool %q", name), 0)
	}
	fmt.Fprintln(stdout, ex)
	return exitOK
}

// toolExample returns a minimal valid JSON argument object for known agent/built-in tools.
func toolExample(name string) (string, bool) {
	switch name {
	case "report_to_supervisor":
		return reportMinimalExample, true
	case "todo_decisions":
		return `{}`, true
	case "todo_decision_add":
		return `{"question":"...","choice":"...","reason":"..."}`, true
	case "task_spawn":
		return `{"title":"...","prompt":"..."}`, true
	case "todo_repositories_get":
		return `{}`, true
	case "todo_repository_links_add":
		return `{"role":"delivery","links":[{"url":"https://example.com/org/repo/pull/1","title":"PR title"}]}`, true
	}
	t, ok := lookupToolSchema(name)
	if !ok {
		return "", false
	}
	return exampleFromSchema(t.InputSchema), true
}

func exampleFromSchema(raw json.RawMessage) string {
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil {
		return `{}`
	}
	props, _ := schema["properties"].(map[string]any)
	reqRaw, _ := schema["required"].([]any)
	required := make([]string, 0, len(reqRaw))
	for _, r := range reqRaw {
		if s, ok := r.(string); ok {
			required = append(required, s)
		}
	}
	slices.Sort(required)
	obj := map[string]any{}
	for _, k := range required {
		sub, _ := props[k].(map[string]any)
		obj[k] = sampleValue(sub)
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return `{}`
	}
	return string(b)
}

func sampleValue(schema map[string]any) any {
	if schema == nil {
		return "..."
	}
	if enum, ok := schema["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	switch schema["type"] {
	case "string":
		return "..."
	case "integer", "number":
		return 1
	case "boolean":
		return false
	case "array":
		items, _ := schema["items"].(map[string]any)
		return []any{sampleValue(items)}
	case "object":
		props, _ := schema["properties"].(map[string]any)
		reqRaw, _ := schema["required"].([]any)
		out := map[string]any{}
		for _, r := range reqRaw {
			if k, ok := r.(string); ok {
				sub, _ := props[k].(map[string]any)
				out[k] = sampleValue(sub)
			}
		}
		return out
	default:
		return "..."
	}
}

// argsMistakeFor enriches syntax/type CLI argument errors with stdin/--json-file and example guidance.
func argsMistakeFor(tool string, b []byte) string {
	base := argsMistake(b)
	if base == "" {
		return ""
	}
	if ex, ok := toolExample(tool); ok {
		return fmt.Sprintf(`%s; pass JSON via stdin ("-") or --json-file <path>, or inspect with --schema / --example (example: %s)`, base, ex)
	}
	return base
}

// enrichToolError appends compact schema/example hints when report_to_supervisor rejects an invalid payload.
func enrichToolError(tool string, code int, msg string) string {
	if tool != "report_to_supervisor" || code != exitFailed || strings.Contains(msg, "example:") {
		return msg
	}
	switch {
	case strings.Contains(msg, "kind must be"):
		return fmt.Sprintf(`%s; valid kind: progress|question|blocked|done; example: %s; tip: pass JSON via "-" (stdin) or --json-file <path>, or run "personad tool report_to_supervisor --schema"`, msg, reportMinimalExample)
	case strings.Contains(msg, "text is empty"):
		return fmt.Sprintf(`%s; required fields: %s`, msg, reportMinimalExample)
	case strings.Contains(msg, "wait_state") || strings.Contains(msg, "wait_target") || strings.Contains(msg, "external wait requires"):
		return fmt.Sprintf(`%s; expected wait_state shape: %s; run "personad tool report_to_supervisor --schema" for full contract`, msg, reportWaitHint)
	case strings.Contains(msg, "phase must be"):
		return fmt.Sprintf(`%s; valid phase: preparing|working|waiting|reviewing|done; example: %s`, msg, reportMinimalExample)
	default:
		return msg
	}
}
