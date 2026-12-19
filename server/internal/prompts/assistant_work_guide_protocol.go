package prompts

// RenderWorkGuideProtocol is the one-line reminder that the built-in persona-work skill is already loaded and which
// tools check, delegate, follow up and review, so a main or leader conversation does not re-read the skill index after
// a compaction or in a new segment (#26422). language is the owner's in either form a caller holds: an answer
// language name ("" for Chinese, "English", "日本語") or an interface language code ("zh-Hans", "en", "ja"); any
// other value gets English.
func RenderWorkGuideProtocol(language string) string {
	return render("assistant/work_guide_protocol", struct{ Language string }{Language: language})
}
