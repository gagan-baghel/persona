package proposalbrief

// Embedded Decision Brief prompt assets. These are the same two templates the
// Core prompts package renders for outbound_doc_brief; the extension carries
// its own embedded copy so it builds and runs independently of server/internal.

import (
	"embed"
	"strings"
	"text/template"
)

//go:embed prompts/doc_brief.md prompts/doc_brief_input.md
var promptFS embed.FS

// briefSnippet is one privacy-filtered decoding reference rendered into the
// user payload. The extension currently has no Context Pack source of its own;
// the field is kept so the template contract stays complete and future
// hub-provided context can flow through. It stays unexported: the archguard
// app-exported-record rule counts exported names carrying exported fields.
type briefSnippet struct {
	Source string
	Text   string
}

// docBriefSystem configures the system prompt.
type docBriefSystem struct {
	Executive              bool
	HasPrecheckConstraints bool
}

// docBriefInput is the typed user payload.
type docBriefInput struct {
	AudienceRegister    string
	DocTitle            string
	Ask                 string
	Truncated           bool
	FlaggedBareIDs      []string
	UndefinedCodenames  []string
	HasMissingRationale bool
	StaleAgentDoc       bool
	Snippets            []briefSnippet
	DocExcerpt          string
}

var briefTemplates = func() *template.Template {
	root := template.New("").Option("missingkey=error").Funcs(template.FuncMap{
		"join": strings.Join,
		"inc":  func(i int) int { return i + 1 },
	})
	for _, name := range []string{"prompts/doc_brief.md", "prompts/doc_brief_input.md"} {
		raw, err := promptFS.ReadFile(name)
		if err != nil {
			panic("proposalbrief: embed " + name + ": " + err.Error())
		}
		if _, err := root.New(name).Parse(strings.TrimSuffix(string(raw), "\n")); err != nil {
			panic("proposalbrief: parse " + name + ": " + err.Error())
		}
	}
	return root
}()

func renderBriefTemplate(name string, data any) string {
	var b strings.Builder
	if err := briefTemplates.ExecuteTemplate(&b, name, data); err != nil {
		// Templates are fixed assets compiled into the binary; a failure here is
		// a programming defect, not a runtime input problem.
		panic("proposalbrief: render " + name + ": " + err.Error())
	}
	return b.String()
}

func renderDocBriefSystem(d docBriefSystem) string {
	return renderBriefTemplate("prompts/doc_brief.md", d)
}

func renderDocBriefInput(d docBriefInput) string {
	return renderBriefTemplate("prompts/doc_brief_input.md", d)
}
