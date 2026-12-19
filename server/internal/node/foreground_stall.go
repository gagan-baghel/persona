package node

import (
	"cmp"
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

const (
	foregroundStallAfter = 10 * time.Minute
	foregroundStallEvery = 30 * time.Second
	foregroundStallGap   = 3 * foregroundStallEvery
)

// foregroundStallWatch is driven by the session list and keeps one observation
// per eligible session. Only a quiet transcript earns a pane read, and only one
// read runs at a time, off the list path. Resumed sessions start with fresh evidence.
type foregroundStallWatch struct {
	mu       sync.Mutex
	rows     map[string]*foregroundStallObservation
	listedAt time.Time
	pass     uint64
	reading  bool
	after    time.Duration // zero uses foregroundStallAfter
}

type foregroundStallObservation struct {
	session, pane, agent  string
	updatedAt, activityAt time.Time
	rev                   int64
	seen                  uint64
	triedAt, readAt       time.Time
	quietSince            time.Time
	fingerprint           [sha256.Size]byte
}

// observe projects the alert from the last successful read and reserves the
// least recently tried pane for a new sample. A changed transcript or pane
// replaces the observation, invalidating any in-flight sample.
func (w *foregroundStallWatch) observe(list []proto.Session, now time.Time, hasPrompt func(*proto.Session) bool) *foregroundStallObservation {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Before(w.listedAt) {
		return nil
	}
	w.listedAt = now
	w.pass++

	activeChildren := workingChildren(list)
	var next *foregroundStallObservation
	for i := range list {
		s := &list[i]
		s.ForegroundStalledSince = 0
		if !foregroundStallCandidate(s) || activeChildren[s.SessionID] || hasPrompt != nil && hasPrompt(s) {
			continue
		}
		var activityAt time.Time
		if s.ActivityAt != nil {
			activityAt = *s.ActivityAt
		}
		o := w.rows[s.SessionID]
		if o == nil || o.pane != s.PaneID || o.agent != s.Agent || o.rev != s.Rev ||
			!o.updatedAt.Equal(s.UpdatedAt) || !o.activityAt.Equal(activityAt) {
			o = &foregroundStallObservation{session: s.SessionID, pane: s.PaneID, agent: s.Agent,
				updatedAt: s.UpdatedAt, activityAt: activityAt, rev: s.Rev, triedAt: now}
			if w.rows == nil {
				w.rows = make(map[string]*foregroundStallObservation)
			}
			w.rows[s.SessionID] = o
		}
		o.seen = w.pass
		if now.Sub(o.readAt) > foregroundStallGap {
			o.quietSince = time.Time{}
		}
		if !o.quietSince.IsZero() && o.readAt.Sub(o.quietSince) >= cmp.Or(w.after, foregroundStallAfter) {
			s.ForegroundStalledSince = proto.UnixTime32Of(o.quietSince)
		}
		if !w.reading && now.Sub(o.triedAt) >= foregroundStallEvery && (next == nil || o.triedAt.Before(next.triedAt)) {
			next = o
		}
	}
	for id, o := range w.rows {
		if o.seen != w.pass {
			delete(w.rows, id)
		}
	}
	if next != nil {
		w.reading, next.triedAt = true, now
	}
	return next
}

func foregroundStallCandidate(s *proto.Session) bool {
	return s.Status == proto.StatusWorking && !s.Starting && !s.Assistant && !s.IsSubagent &&
		s.SessionID != "" && s.PaneID != "" && s.SourceKind != proto.SourceRuntime &&
		host.ParsePane(s.PaneID).Kind != host.Botmux && s.PendingInteractions == 0 &&
		(s.Rev > 0 || !s.UpdatedAt.IsZero() || s.ActivityAt != nil) && !foregroundBackgroundWork(s)
}

func foregroundBackgroundWork(s *proto.Session) bool {
	return s.BackgroundWorking || len(s.Background) != 0 ||
		slices.ContainsFunc(s.Subagents, func(a proto.Subagent) bool { return a.Running }) ||
		slices.ContainsFunc(s.Workflows, func(w proto.Workflow) bool { return w.Running || w.Status == proto.WorkflowRunning })
}

func workingChildren(list []proto.Session) map[string]bool {
	var active map[string]bool
	for i := range list {
		s := &list[i]
		if s.Status != proto.StatusWorking && s.Status != proto.StatusBlocked && !foregroundBackgroundWork(s) {
			continue
		}
		parent := cmp.Or(s.ParentSessionID, s.AskingParentSessionID(), s.ParentAgentID())
		if parent != "" && s.ParentMachineID() == "" {
			if active == nil {
				active = make(map[string]bool)
			}
			active[parent] = true
		}
	}
	return active
}

func (w *foregroundStallWatch) finish(o *foregroundStallObservation, now time.Time, text string, err error) {
	usable := err == nil && foregroundScreenUsable(o.agent, text)
	var fingerprint [sha256.Size]byte
	if usable {
		fingerprint = screen.ProgressFingerprint(text)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.reading = false
	if w.rows[o.session] != o {
		return
	}
	if !usable {
		o.quietSince, o.readAt = time.Time{}, time.Time{}
		return
	}
	if o.quietSince.IsZero() || now.Sub(o.readAt) > foregroundStallGap || o.fingerprint != fingerprint {
		o.quietSince = now
	}
	o.readAt, o.fingerprint = now, fingerprint
}

var codexBackgroundFooter = lazyre.New(`(?m)^[ \t]*[•◦][ \t]+(?:Waiting for background terminal\b|[^\n]*[1-9][0-9]* background terminals? running\b)`)

func foregroundScreenUsable(agent, text string) bool {
	plain := screen.Plain(text)
	if strings.TrimSpace(plain) == "" || screen.Choosing(plain) || screen.ParseDialog(plain) != nil {
		return false
	}
	switch agent {
	case "codex", traexAgent:
		c := screen.ReadCodex(plain)
		if c.AsyncReady || c.Compacting || codexBackgroundFooter.MatchString(plain) {
			return false
		}
		switch c.View {
		case screen.CodexApproval, screen.CodexQuestion, screen.CodexAsyncPane, screen.CodexTranscript, screen.CodexDialog:
			return false
		}
	case "claude":
		if screen.ClaudeHasRunningTask(plain) {
			return false
		}
	}
	return true
}

func (n *Node) captureForegroundStall(o *foregroundStallObservation) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	text, err := n.readPane(ctx, o.pane, "visible", 80)
	n.foregroundStall.finish(o, time.Now(), text, err)
}

// The manager fills PendingInteractions. The node can already see these
// local approvals and asks, even when the pane host still says Working.
func (n *Node) waitsForInput(id string) bool {
	return n.activeAskTable().Active(id) || n.ccPlugins.hasActivePermission(id) ||
		n.cx.hasApproval(id) || n.cx.hasOutsideAsk(id) || n.allowDialog(id) != ""
}
