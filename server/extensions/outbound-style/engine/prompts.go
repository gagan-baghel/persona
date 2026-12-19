package engine

// Embedded outbound-compose prompt templates, migrated verbatim from
// server/internal/prompts/assistant/outbound_compose{,_input}.md. The Core
// prompt registry renders them with text/template plus the same small func map
// (inc); the extension keeps its own minimal renderer so it has no
// server/internal dependency.

import (
	"embed"
	"strings"
	"text/template"
)

//go:embed prompts/outbound_compose.md prompts/outbound_compose_input.md
var promptFS embed.FS

// Prompt data is passed as plain maps so the template view stays a rendering
// boundary rather than an exported record type: the embedded templates own the
// keys, and BuildPrompt populates exactly what they reference.

var promptFuncs = template.FuncMap{
	"inc": func(i int) int { return i + 1 },
}

func renderPrompt(file string, data any) (string, error) {
	raw, err := promptFS.ReadFile("prompts/" + file)
	if err != nil {
		return "", err
	}
	tmpl, err := template.New(file).Option("missingkey=error").Funcs(promptFuncs).Parse(string(raw))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// RenderComposeSystem renders the pure-English system prompt.
func RenderComposeSystem(d map[string]any) string {
	s, err := renderPrompt("outbound_compose.md", d)
	if err != nil {
		// The embedded template is compile-time known and the data is fully
		// populated by BuildPrompt, so this cannot fail in practice.
		return ""
	}
	return s
}

// RenderComposeInput renders the tightly scoped user payload.
func RenderComposeInput(d map[string]any) string {
	s, err := renderPrompt("outbound_compose_input.md", d)
	if err != nil {
		return ""
	}
	return s
}
