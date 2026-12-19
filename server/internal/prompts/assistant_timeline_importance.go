package prompts

// TimelineImportance selects single-turn or batched timeline importance classification
// (assistant/timeline_importance, #18813). It is English whatever the owner's language:
// its output is fixed mark identifiers ("decision", "conclusion"), while the analyzed
// conversation turns may be in any language.
type TimelineImportance struct {
	Batch bool
}

// RenderTimelineImportance renders the classifier system prompt for single-turn or batched judgments.
func RenderTimelineImportance(t TimelineImportance) string {
	return render("assistant/timeline_importance", t)
}
