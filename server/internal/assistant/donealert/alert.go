// Package donealert renders ordinary finished-turn notification state and wording.
//
//persona:layer library
package donealert

import (
	"path"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// State classifies a finished turn as failed or blocked in lockstep with In. ask and cleanExit are the root's session
// interpretation helpers, supplied so this package stays a pure renderer.
func State(sess proto.Session, ask string, cleanExit bool) (failed, blocked bool) {
	turnErr := strings.TrimSpace(sess.TurnError)
	turnKind := strings.TrimSpace(sess.TurnErrorKind)
	switch {
	case turnErr != "" && (turnKind == proto.TurnErrorStopped || cleanExit):
		return false, false
	case turnErr != "":
		return true, false
	case strings.TrimSpace(sess.FailureReason) != "":
		return true, false
	case turnKind != "" && turnKind != proto.TurnErrorStopped:
		return true, false
	}
	text := sess.LastText
	if sess.AwaitsReply && ask != "" {
		text = ask
	}
	if w := sess.Work; w != nil && w.Line != "" && (w.Phase == proto.WorkDone || w.Phase == proto.WorkBlocked) {
		text = w.Line
	}
	if assistantwire.CutOff(text) {
		return true, false
	}
	if w := sess.Work; w != nil && w.Phase == proto.WorkBlocked {
		return false, true
	}
	return false, false
}

// Title names a push: the session title, else its directory name.
func Title(sess proto.Session) string {
	title := transcript.Title(sess.Title)
	if title == "" || title == "Claude Code" {
		title = path.Base(sess.Cwd)
	}
	return title
}

// In renders a finished turn, with ask/interrupted and cleanExit supplied by the root's session helpers.
func In(l i18n.Lang, sess proto.Session, redact bool, ask, interrupted string, cleanExit bool) (head, text string) {
	if redact {
		return i18n.T(l, "push.health_title"), i18n.T(l, "push.health_body")
	}
	title := Title(sess)
	separator := i18n.T(l, "assistant-notify.detail_separator")
	head, text = title, sess.LastText
	if sess.AwaitsReply && ask != "" {
		text = ask
	}
	doneFallback := i18n.T(l, "hub-machine.done")
	if text == "" {
		text = doneFallback
	}
	if w := sess.Work; w != nil {
		switch w.Phase {
		case proto.WorkDone:
			if w.Line != "" {
				text = w.Line
			}
		case proto.WorkBlocked:
			head = "⏳ " + title
			if w.Line != "" {
				text = w.Line
			}
		}
	}
	if e := strings.TrimSpace(sess.TurnError); e != "" && sess.TurnErrorKind == proto.TurnErrorUsageLimit {
		head, text = "⚠️ "+title, i18n.T(l, "push.usage_limit", i18n.Args{"error": e})
	} else if e != "" && (sess.TurnErrorKind == proto.TurnErrorStopped || cleanExit) {
		head, text = title, e
	} else if e != "" && sess.TurnErrorKind == proto.TurnErrorNoOutput {
		head, text = "⚠️ "+title, e
	} else if e != "" {
		head, text = "⚠️ "+title, interrupted+separator+e
	} else if fr := strings.TrimSpace(sess.FailureReason); fr != "" {
		head, text = "⚠️ "+title, fr
	} else if k := strings.TrimSpace(sess.TurnErrorKind); k != "" && k != proto.TurnErrorStopped {
		head = "⚠️ " + title
		if text == doneFallback {
			text = interrupted
		}
	} else if assistantwire.CutOff(text) {
		head, text = "⚠️ "+title, interrupted+separator+strings.TrimSpace(text)
	}
	return head, text
}
