package subagentlife

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// BlockingDescRunes caps a background task's description wherever the owner reads it.
	BlockingDescRunes = 80
	blockingListed    = 10
	blockingNamed     = 3
)

// shortName is what the owner reads for a background task: its description, or its command when it has none,
// shortened to BlockingDescRunes. Empty when it has neither.
func shortName(t proto.BackgroundTask) string {
	return TruncateDescription(cmp.Or(strings.TrimSpace(t.Description), t.Command), BlockingDescRunes)
}

// Names are the owner's names of tasks (shortName), an unnamed one read as "background task".
func Names(lang i18n.Lang, tasks []proto.BackgroundTask) []string {
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, cmp.Or(shortName(t), i18n.T(lang, "assistant-undelivered.background_task_unnamed")))
	}
	return out
}

// Blocking words a refusal of a message that only running background tasks hold back: key's text with count and
// tasks (the first three tasks' Names, then how many more), and up to ten of the tasks for the owner's kept message.
func Blocking(lang i18n.Lang, key string, details []proto.BackgroundTask) (string, []proto.BlockingBackgroundTask) {
	blocking := make([]proto.BlockingBackgroundTask, 0, min(len(details), blockingListed))
	for _, d := range details[:min(len(details), blockingListed)] {
		blocking = append(blocking, proto.BlockingBackgroundTask{Description: shortName(d), StartedAt: d.StartedAt})
	}
	named := Names(lang, details[:min(len(details), blockingNamed)])
	if len(details) > blockingNamed {
		named = append(named, i18n.T(lang, "assistant-undelivered.background_tasks_more", i18n.Args{"count": len(details) - blockingNamed}))
	}
	return i18n.T(lang, key, i18n.Args{"count": len(details), "tasks": strings.Join(named, ", ")}), blocking
}

// HeldByBackground reports whether a runtime's busy refusal (its RPC error data) says background work holds the
// conversation's request open, so the message could not join it (an Antigravity conversation, #32474).
func HeldByBackground(data json.RawMessage) bool {
	var d struct {
		Reason string `json:"reason"`
	}
	return json.Unmarshal(data, &d) == nil && d.Reason == "background_tasks" // assistantwire.BusyReasonBackgroundTasks
}
