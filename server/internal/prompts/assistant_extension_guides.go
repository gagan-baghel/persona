package prompts

import "strings"

// ExtensionGuideEntry is one materialized extension guide entry rendered into the compact index section.
type ExtensionGuideEntry struct {
	Extension   string
	DisplayName string
	Summary     string
	Path        string
}

// RenderExtensionGuidesIndex renders the compact 1-hop index block for extensions whose full instructions
// were materialized into managed skill reference files.
func RenderExtensionGuidesIndex(entries []ExtensionGuideEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n<!-- persona extension guides index -->\n")
	b.WriteString("## Extension Guides (Read on Demand)\n")
	b.WriteString("Read a guide file before using that extension's tools:\n")
	for _, e := range entries {
		b.WriteString("- `")
		b.WriteString(e.Extension)
		b.WriteByte('`')
		if e.DisplayName != "" && !strings.EqualFold(e.DisplayName, e.Extension) {
			b.WriteString(" (")
			b.WriteString(e.DisplayName)
			b.WriteByte(')')
		}
		if e.Summary != "" {
			b.WriteString(": ")
			b.WriteString(e.Summary)
		}
		b.WriteString(" -> `")
		b.WriteString(e.Path)
		b.WriteString("`\n")
	}
	return b.String()
}

// RenderExtensionGuideFile renders the managed reference file for one materialized extension.
func RenderExtensionGuideFile(displayName, extensionName, body string) string {
	title := strings.TrimSpace(displayName)
	if title == "" {
		title = strings.TrimSpace(extensionName)
	}
	trimmed := strings.TrimSpace(body)
	var b strings.Builder
	if title != "" {
		b.WriteString("# ")
		b.WriteString(title)
		if ext := strings.TrimSpace(extensionName); ext != "" && !strings.EqualFold(title, ext) {
			b.WriteString(" (`")
			b.WriteString(ext)
			b.WriteString("`)")
		}
		b.WriteString("\n\n")
	}
	b.WriteString(trimmed)
	b.WriteByte('\n')
	return b.String()
}
