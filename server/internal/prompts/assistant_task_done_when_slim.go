package prompts

func RenderSlimTaskDoneWhen(criteria []string, language string) string {
	return render("assistant/task_done_when_slim", struct {
		Criteria []string
		Language string
	}{criteria, language})
}
