package prompts

// TaskWake is the block a one-off follow-up that also waits for a reply in a chat (schedule_followup's wake_on) runs
// with (assistant/task_wake). Context holds the replies, one a line, as someone else's words: Early, they made it run
// before its time; else they were there when it ran at its time (or by Run now). No Context: Persona has seen no reply
// so far. Chat is the chat's name (Group: a group, else the direct chat with that person) and From the people it waits
// for (none: anyone but the user). Language is the owner's (answerLanguage: "" Chinese, "English", "日本語").
type TaskWake struct {
	Language, Chat, Context string
	From                    []string
	Group, Early            bool
}

func RenderTaskWake(d TaskWake) string { return render("assistant/task_wake", d) }
