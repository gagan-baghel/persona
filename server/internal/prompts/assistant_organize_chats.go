package prompts

// OrganizeChats is the system prompt of Organize chats (assistant/convorganize, #32854): it asks Sorting's model to
// group the recent chats by topic from their titles. The prompt is English; the group names it asks for are in the
// owner's language.
type OrganizeChats struct {
	Language     string // the owner's language tag (i18n.Lang), the language of the group names
	LanguageName string // that language's own name ("English", "日本語")
	MaxGroups    int    // the most new groups to propose
	NameMax      int    // the most characters a group name keeps (convtags.TagMaxRunes)
}

func RenderOrganizeChats(p OrganizeChats) string { return render("assistant/organize_chats", p) }
