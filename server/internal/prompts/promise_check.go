package prompts

import "strings"

// RenderPromiseCheckReminder is an advisory, never a tool authorization.
func RenderPromiseCheckReminder(language string) string {
	return render("agents/promise_check", struct{ Language string }{language})
}

func RenderCadenceCheck(language string) string {
	return strings.TrimSpace(render("agents/cadence_check", struct{ Language string }{language}))
}

func RenderPromiseRecovery(language string, total int, ids, labels []string) string {
	return strings.TrimSpace(render("assistant/promise_recovery", struct {
		Language    string
		Total       int
		IDs, Labels []string
	}{language, total, ids, labels}))
}

func RenderWaitCorrection(language string) string {
	return strings.TrimSpace(render("assistant/wait_correction", struct{ Language string }{language}))
}
