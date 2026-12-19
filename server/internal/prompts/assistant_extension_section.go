package prompts

// ExtensionSection is the data for assistant/extension_section.md: the wrapper around one enabled extension's
// prompt section rendered into the main assistant directory's instructions (docs/extensions/extensions.md
// "Assistant prompt sections (`prompt_sections`, #13401)").
type ExtensionSection struct {
	// Lang is the owner's language ("en", "zh-Hans" or "ja"); the wrapper picks the provenance line in it.
	Lang string
	// Extension is the installed extension id, written into the plugin comment so the part is attributable.
	Extension string
	// Section is the prompt_sections contribution id within the extension.
	Section string
	// Name is the extension's localized display name, whitespace-normalized by the caller.
	Name string
	// Body is the cleaned section Markdown read from the package's language file.
	Body string
}

// RenderExtensionSection renders one extension prompt section: a plugin comment naming the extension and section,
// the language-aware provenance line naming the extension, and the cleaned section body.
func RenderExtensionSection(s ExtensionSection) string {
	return render("assistant/extension_section", s)
}
