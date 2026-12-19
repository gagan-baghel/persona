package prompts

// AssistantAside is the first message of an assistant side chat (template assistant/aside; the manager sends it from
// internal/assistant/aside/aside.go): the owner's question behind a <persona-context kind="context"> block telling the
// model it is a side chat that reads by default of another assistant conversation. The block's title is in Language;
// every client draws it as one collapsed context row.
type AssistantAside struct {
	SourceID string // trusted public id of the source conversation
	Language string // the owner's interface language: "en", "zh-Hans" or "ja"; the block's title only
	Parent   string // the conversation it was opened from, by its title ("" when it has none)
	// Forked: the side is a copy of the conversation, which is above the question; MidTurn: the copy leaves out the
	// turn the conversation was answering. Otherwise Record is the read-only record of it, or "" when none was read.
	Forked   bool
	MidTurn  bool
	Record   string
	Settings bool   // the temporary settings-help variant: a narrow tool set and settings-first instructions
	Message  string // the owner's question, as typed
}

// RenderAssistantAside is assistant/aside.
func RenderAssistantAside(a AssistantAside) string { return render("assistant/aside", a) }
