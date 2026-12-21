package nodekit

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// opencodeTitlePrefix is what herdr's opencode plugin puts before the session title in the terminal title.
const opencodeTitlePrefix = "OC |"

// OpencodeTitle is the session title in herdr's terminal title ("OC | <title>"), "" when there is none yet.
func OpencodeTitle(terminalTitle string) string {
	t := strings.TrimSpace(terminalTitle)
	if len(t) >= len(opencodeTitlePrefix) && strings.EqualFold(t[:len(opencodeTitlePrefix)], opencodeTitlePrefix) {
		t = strings.TrimSpace(t[len(opencodeTitlePrefix):])
	}
	if strings.EqualFold(t, "opencode") || strings.EqualFold(t, "OC") {
		return "" // the TUI's own name before a title is generated
	}
	return t
}

// MergeOpencodeRow completes a herdr opencode row with what the plugin lists for the same session: the full title
// (herdr's is cut), the last thing said, the model, the context use, a revision that moves with the conversation,
// background shell tasks, and "needs you" while a card waits on the phone.
func MergeOpencodeRow(s *proto.Session, r proto.Session, recentEnded func([]proto.BackgroundTask) []proto.BackgroundTask) {
	if r.Title != "" {
		s.Title, s.TitleManual, s.TitleSource = r.Title, r.TitleManual, r.TitleSource
	}
	s.SetOutputTokens(int(r.OutputTokensValue()))
	if r.LastText != "" {
		s.LastText = r.LastText
	}
	s.Model, s.UpdatedAt, s.Rev = r.Model, r.UpdatedAt, r.Rev
	s.ContextTokens, s.ContextWindow = r.ContextTokens, r.ContextWindow
	if r.PermissionMode != "" {
		s.PermissionMode = r.PermissionMode
	}
	if r.Effort != "" {
		s.Effort = r.Effort
	}
	if len(r.Efforts) > 0 {
		s.Efforts = r.Efforts
	}
	if r.Launcher != "" && s.Launcher == "" {
		s.Launcher = r.Launcher
	}
	if r.Status == proto.StatusBlocked {
		s.Status = proto.StatusBlocked
	}
	if s.Status != proto.StatusOffline && s.Status != proto.StatusInterrupted {
		s.Background = slices.Clone(r.Background)
		s.BackgroundWaiting = r.BackgroundWaiting
		s.BackgroundStalledSince = r.BackgroundStalledSince
	} else {
		s.Background = nil
		s.BackgroundWaiting = false
		s.BackgroundStalledSince = 0
	}
	ended := r.BackgroundEnded()
	if recentEnded != nil {
		ended = recentEnded(ended)
	}
	s.SetBackgroundEnded(ended)
}
