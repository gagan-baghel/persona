package historyadapt

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/nwverse/persona/server/extensions/knowledge-history"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bgjobwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
)

type binding struct{ *kbhistory.Driver }

// New binds one shared driver to the manager's existing archive, connector
// calls and catalogs. No host handle crosses the extension socket.
func New(h knowledgeuihost.Host) knowledgeuihost.Layer {
	return binding{kbhistory.NewDriver(source{h}, rand.Text())}
}

// ChatsProblem says why Chats failed.
func (binding) ChatsProblem(err error, lang i18n.Lang) (string, string) {
	var h *kbhistory.Halt
	switch {
	case errors.Is(err, kbhistory.ErrUnavailable):
		return "no_history", ""
	case errors.As(err, &h):
		return "stopped", h.ReasonText(catalog(lang))
	}
	return "failed", kbhistory.ErrCode(err)
}

// source adapts host services without carrying driver state.
type source struct{ knowledgeuihost.Host }

func (s source) Assets(ctx context.Context) (kbhistory.Assets, error) {
	return open(s.HistoryAssets(ctx))
}
func (s source) Language(ctx context.Context) kbhistory.Language { return catalog(s.Lang(ctx)) }
func (s source) Stopped(ctx context.Context, src string, why kbhistory.Reason) {
	s.JobWake(src)
	lang := s.Lang(ctx)
	title, body := "assistant-kb_history.stopped_title", "assistant-kb_history.stopped_body"
	reason := kbhistory.ReasonText(catalog(lang), why)
	switch why.Code {
	case "not_approved":
		title, body = "assistant-kb_history.plan_changed_title", "assistant-kb_history.approval_needed_body"
	case "no_plan", "plan_gone":
		title, body = "assistant-kb_history.plan_changed_title", "assistant-kb_history.resume_no_plan"
	case "plan_unreadable":
		body = "assistant-kb_history.plan_unreadable"
	case "plan_changed":
		title, body = "assistant-kb_history.plan_changed_title", "assistant-kb_history.plan_changed_body"
	}
	s.Notify(ctx, i18n.T(lang, title), i18n.T(lang, body, i18n.Args{"source": src, "reason": reason, "count": why.Args["count"]}))
}

func (s source) Archives(ctx context.Context) ([]assistantwire.ArchiveSource, error) {
	return result(s.Host.Archives(ctx))
}

func (s source) Chats(ctx context.Context, id string) ([]connectorwire.HistoryChat, error) {
	return result(s.Host.HistoryChats(ctx, id))
}

func (s source) Page(ctx context.Context, id string, q connectorwire.HistoryQuery) (connectorwire.HistoryPage, error) {
	return result(s.Host.HistoryPage(ctx, id, q))
}

func (s source) Anchors(ctx context.Context, id string, q connectorwire.HistoryAnchorsQuery) (connectorwire.HistoryAnchors, error) {
	return result(s.Host.HistoryAnchors(ctx, id, q))
}

func (s source) Media(ctx context.Context, id, ref string) (connectorwire.Media, error) {
	return result(s.Host.ArchiveMedia(ctx, id, ref))
}

// JobSnapshots translates the standalone driver's projection at the module boundary.
func (b binding) JobSnapshots(ctx context.Context) []bgjobwire.JobSnapshot {
	raw := b.Driver.JobSnapshots(ctx)
	if raw == nil {
		return nil
	}
	out := make([]bgjobwire.JobSnapshot, len(raw))
	for i, j := range raw {
		out[i] = bgjobwire.JobSnapshot{JobKey: j.JobKey, State: bgjobwire.JobState(j.State), ApprovedAt: j.ApprovedAt, ProgressAt: j.ProgressAt, Cursor: j.Cursor, Processed: j.Processed, Total: j.Total, ResumeAt: j.ResumeAt, Since: j.Since, ReasonCode: j.ReasonCode, Summary: j.Summary, ActionHint: j.ActionHint, Expected: j.Expected}
	}
	return out
}
