package prompts

// The open to-do pointers a segment handoff carries (assistant/segment_handoff, filled by segmentrotate): their
// header and the line saying how many more were left out, in the owner's language (anything else: English).

// RenderSegmentOpenTodosHeader heads the open to-do pointers, in language.
func RenderSegmentOpenTodosHeader(language string) string {
	return render("assistant/segment_open_todos_header", struct{ Language string }{language})
}

// RenderSegmentOpenTodosOmitted says how many more open to-dos the pointers left out, in language.
func RenderSegmentOpenTodosOmitted(language string, count int) string {
	return render("assistant/segment_open_todos_omitted", struct {
		Language string
		Count    int
	}{language, count})
}
