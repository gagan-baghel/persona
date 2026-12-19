package prompts

// PageRoutineRun is the header prepended to a dashboard-bound routine's run prompt (assistant/page_routine_run).
// It is English single-source (docs/assistant/prompts.md, "Language migration"): the run keeps the words it writes in
// the page's own language.
type PageRoutineRun struct {
	PageID    string
	Title     string
	Question  string
	Display   string
	Unit      string
	Columns   []string
	ItemTypes string
}

func RenderPageRoutineRun(p PageRoutineRun) string { return render("assistant/page_routine_run", p) }
