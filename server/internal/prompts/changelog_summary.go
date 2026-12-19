package prompts

type ChangelogSummary struct {
	Language     string
	LanguageName string
}

func RenderChangelogSummary(p ChangelogSummary) string {
	return render("assistant/changelog_summary", p)
}
