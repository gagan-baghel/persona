package spaceclose

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Close a space (#19120, docs/protocol/protocol.md "Close a space"): the user closes a whole space from its menu. Each
// of its Agents is archived and closed the way "Archive and close" does one (the root's agent_archive_close.go), and
// a herdr workspace is closed after them (the node's worktree.delete with close_only). Folders, files and branches
// stay. Three requests on one route, each from a full device:
//
//   - preview {preview, sessions, workspace_id?, kind?}: what would happen to each Agent and to the workspace, and a
//     token valid for spaceCloseTTL. A busy Agent blocks the whole close (no token), and so does a live Agent of the
//     workspace the request leaves out: the client's list is out of date.
//   - confirm {token}: reads the machine's list again and does nothing when an Agent became busy or another one joined
//     the workspace. Then it archives and closes each Agent, and closes the herdr workspace only after checking once
//     more that nothing in it is busy (the node's close does not check). Answers each outcome and an undo token.
//   - undo {undo_token}: within spaceCloseTTL, restores every Agent the close archived. Their terminals stay closed:
//     a message resumes each. After that, each is restored on its own from Archived.
//
// Tokens live in the manager's memory: a restart forgets them, and the client asks for a new preview (Archived still
// restores every Agent). Other engines' workspaces stay open: Orca's and Paseo's only removal deletes the checkout.

const (
	spaceCloseTTL = 10 * time.Minute
	// spaceCloseMaxAgents bounds one request: a space is a terminal workspace or one folder's Agents.
	spaceCloseMaxAgents = 200
	// spaceCloseParallel closes this many Agents at once: each close waits for its node (the root's
	// agentArchiveCloseTimeout), and the hub relays the request for five minutes.
	spaceCloseParallel     = 4
	spaceCloseStatusWait   = 5 * time.Second
	spaceCloseWorkspaceMax = 60 * time.Second
	spaceCloseHerdr        = "herdr"
)

// What a preview says will happen to an Agent, or what the confirmation did (the archive-and-close outcomes, and these).
const (
	WillClose      = "close"   // running: archived, its agent and terminal closed
	WillArchive    = "archive" // not running: archived; nothing to close
	Blocked        = "blocked" // busy: nothing is done while it is
	spaceCloseGone = "gone"    // no longer listed, or archived already
)

// What happens to the workspace.
const (
	WorkspaceClose = "close"  // preview: it will be closed
	WorkspaceKeep  = "keep"   // it stays open (reason)
	WorkspaceDone  = "closed" // confirm: it is closed
)

type spaceCloseRequest struct {
	Preview     bool     `json:"preview,omitempty"`
	Sessions    []string `json:"sessions,omitempty"`
	WorkspaceID string   `json:"workspace_id,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Token       string   `json:"token,omitempty"`
	UndoToken   string   `json:"undo_token,omitempty"`
}

type spaceCloseAgent struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title,omitempty"`
	Outcome   string `json:"outcome"`
	Archived  bool   `json:"archived,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type spaceCloseWorkspace struct {
	WorkspaceID string `json:"workspace_id"`
	Kind        string `json:"kind,omitempty"`
	Action      string `json:"action"`
	Path        string `json:"path,omitempty"`
	Worktree    bool   `json:"worktree,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Dirty       int    `json:"dirty,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type spaceClosePreview struct {
	Ready     bool                 `json:"ready"`
	Token     string               `json:"token,omitempty"`
	ExpiresAt time.Time            `json:"expires_at,omitzero"`
	Agents    []spaceCloseAgent    `json:"agents"`
	Workspace *spaceCloseWorkspace `json:"workspace,omitempty"`
}

type spaceCloseDone struct {
	Agents        []spaceCloseAgent    `json:"agents"`
	Workspace     *spaceCloseWorkspace `json:"workspace,omitempty"`
	UndoToken     string               `json:"undo_token,omitempty"`
	UndoExpiresAt time.Time            `json:"undo_expires_at,omitzero"`
}

type spaceCloseUndone struct {
	Restored []string          `json:"restored"`
	Failed   []spaceCloseAgent `json:"failed,omitempty"`
}

// spaceClosePlan is a preview's token: the machine, the Agents it showed and the herdr workspace it will close ("" none).
type spaceClosePlan struct {
	machine   string
	sessions  []string
	workspace string
	expires   time.Time
}

// spaceCloseUndo is a confirmation's undo token: the Agents it archived.
type spaceCloseUndo struct {
	machine  string
	sessions []string
	expires  time.Time
}

// Book is what the space close keeps in memory: the previews' tokens and the confirmations' undo tokens, each until
// it expires or is spent. The root's Service holds it (service.go's spaceCloses field).
type Book struct {
	mu    sync.Mutex
	plans map[string]spaceClosePlan
	undos map[string]spaceCloseUndo
}

// spaceCloseError is a refusal: nothing changed.
type spaceCloseError struct {
	status int
	code   string
	err    error
}

func (e *spaceCloseError) Error() string { return e.err.Error() }

func spaceCloseRefusal(status int, code, key string) error {
	return &spaceCloseError{status: status, code: code, err: i18n.Err("hub-space_close." + key)}
}

func (c *Component) Routes() {
	c.host.Handle(assistantwire.RouteSpaceClose, c.spaceCloseHTTP)
}

func (c *Component) spaceCloseHTTP(w http.ResponseWriter, r *http.Request) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("hub-space_close.forbidden"))
		return
	}
	var req spaceCloseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("hub-space_close.bad_request"))
		return
	}
	mid, ok := c.host.MachineID(r.PathValue("mid"))
	if !ok {
		apierr.Write(w, http.StatusNotFound, i18n.Err("devices-api.unknown_machine"))
		return
	}
	lang, now := i18n.OfWriter(w), time.Now().UTC()
	var out any
	var err error
	switch {
	case req.Preview && req.Token == "" && req.UndoToken == "":
		out, err = c.previewSpaceClose(r.Context(), lang, mid, req, now)
	case !req.Preview && req.Token != "" && req.UndoToken == "":
		cctx := c.host.RequestArchiveSource(r, proto.ArchiveSourceSpaceClose, proto.ArchiveActionSpaceClose)
		out, err = c.confirmSpaceClose(cctx, lang, mid, req.Token, now)
	case !req.Preview && req.Token == "" && req.UndoToken != "":
		uctx := c.host.RequestArchiveSource(r, proto.ArchiveSourceSpaceClose, proto.ArchiveActionSpaceCloseUndo)
		out, err = c.undoSpaceClose(uctx, lang, mid, req.UndoToken, now)
	default:
		err = spaceCloseRefusal(http.StatusBadRequest, "", "bad_request")
	}
	if err != nil {
		var refusal *spaceCloseError
		if errors.As(err, &refusal) {
			apierr.WriteCode(w, refusal.status, refusal.code, refusal.err)
			return
		}
		c.host.WriteAgentArchiveError(w, err)
		return
	}
	apierr.WriteJSON(w, out)
}

// spaceCloseRows is the machine's list as the archive sees it, by session id: the rows to look the request's up in.
func (c *Component) spaceCloseRows(ctx context.Context, machine string) (map[string]proto.Session, error) {
	look, cancel := context.WithTimeout(ctx, c.archiveTimeout)
	defer cancel()
	list, _, err := c.host.ArchivedInventory(look, machine)
	if err != nil {
		return nil, err
	}
	rows := make(map[string]proto.Session, len(list))
	for _, row := range list {
		rows[row.SessionID] = row
	}
	return rows, nil
}

// spaceCloseListed: a row the close can act on (listed, not archived, not one of Persona's own conversations).
func spaceCloseListed(row proto.Session, ok bool) bool {
	return ok && !row.Archived && !row.Assistant
}

// spaceCloseRunning: its agent runs on its computer, so closing it closes something.
func spaceCloseRunning(row proto.Session) bool { return row.Status != proto.StatusOffline }

// inSpaceWorkspace: a live Agent of workspace ws (a herdr workspace's id is its space id too).
func inSpaceWorkspace(row proto.Session, ws string) bool {
	return ws != "" && !row.Archived && !row.Assistant && spaceCloseRunning(row) && (row.WorkspaceID == ws || row.SpaceID == ws)
}

// spaceCloseBusyKey says why a busy Agent keeps the space open, in short words for the list ("running" in the
// archive's own words covers working, a question, background work and subagents).
func (c *Component) spaceCloseBusyKey(row proto.Session) string {
	switch {
	case row.Status == proto.StatusBlocked || row.State == proto.StateNeedsYou || row.PendingInteractions > 0:
		return "hub-space_close.agent_waiting"
	case !c.host.AgentArchiveBusy(row):
		return "hub-space_close.agent_keeps"
	}
	return "hub-space_close.agent_working"
}

// workspaceOutsiders: the workspace's live Agents the request does not name.
func workspaceOutsiders(rows map[string]proto.Session, ws string, named []string) int {
	n := 0
	for id, row := range rows {
		if inSpaceWorkspace(row, ws) && !slices.Contains(named, id) {
			n++
		}
	}
	return n
}

func (c *Component) previewSpaceClose(ctx context.Context, lang i18n.Lang, machine string, req spaceCloseRequest, now time.Time) (spaceClosePreview, error) {
	ids := compactSessionIDs(req.Sessions)
	if len(ids) == 0 || len(ids) > spaceCloseMaxAgents {
		return spaceClosePreview{}, spaceCloseRefusal(http.StatusBadRequest, "", "bad_request")
	}
	rows, err := c.spaceCloseRows(ctx, machine)
	if err != nil {
		return spaceClosePreview{}, err
	}
	out := spaceClosePreview{Ready: true, Agents: make([]spaceCloseAgent, 0, len(ids))}
	var acting []string
	for _, id := range ids {
		row, ok := rows[id]
		agent := spaceCloseAgent{SessionID: id, Title: row.Title}
		switch {
		case !spaceCloseListed(row, ok):
			agent.Outcome = spaceCloseGone
		case c.host.AgentCloseBusy(row):
			agent.Outcome, agent.Reason = Blocked, i18n.T(lang, c.spaceCloseBusyKey(row))
			out.Ready = false
		case spaceCloseRunning(row):
			agent.Outcome = WillClose
			acting = append(acting, id)
		default:
			agent.Outcome = WillArchive
			acting = append(acting, id)
		}
		out.Agents = append(out.Agents, agent)
	}
	ws := strings.TrimSpace(req.WorkspaceID)
	closeWorkspace := ""
	if ws != "" {
		if workspaceOutsiders(rows, ws, ids) > 0 {
			return spaceClosePreview{}, spaceCloseRefusal(http.StatusConflict, "space_changed", "changed")
		}
		out.Workspace = c.spaceCloseWorkspacePreview(ctx, lang, machine, ws, req.Kind, rows)
		if out.Workspace.Action == WorkspaceClose {
			closeWorkspace = ws
		}
	}
	if len(acting) == 0 && closeWorkspace == "" {
		out.Ready = false
	}
	if out.Ready {
		out.Token, out.ExpiresAt = c.book.plan(spaceClosePlan{machine: machine, sessions: acting, workspace: closeWorkspace,
			expires: now.Add(spaceCloseTTL)}, now)
	}
	return out, nil
}

// spaceCloseWorkspacePreview: whether workspace ws closes, where it is, and its uncommitted files (which stay).
func (c *Component) spaceCloseWorkspacePreview(ctx context.Context, lang i18n.Lang, machine, ws, kind string, rows map[string]proto.Session) *spaceCloseWorkspace {
	out := &spaceCloseWorkspace{WorkspaceID: ws, Kind: strings.TrimSpace(kind), Action: WorkspaceClose}
	for _, row := range rows {
		if row.WorkspaceID != ws && row.SpaceID != ws {
			continue
		}
		if out.Kind == "" {
			out.Kind = row.SpaceKind
		}
		if out.Path == "" {
			out.Path = cmp.Or(row.WorkspaceCwd, row.Cwd)
		}
	}
	if out.Kind != spaceCloseHerdr {
		out.Action, out.Reason = WorkspaceKeep, i18n.T(lang, "hub-space_close.workspace_engine")
		return out
	}
	if out.Path != "" && proto.NodeAbs(out.Path) {
		look, cancel := context.WithTimeout(ctx, spaceCloseStatusWait)
		var st proto.WorktreeStatus
		if err := c.host.Call(look, machine, "worktree.status", map[string]any{"cwd": out.Path}, &st); err == nil {
			out.Worktree, out.Branch, out.Dirty = st.Worktree, st.Branch, st.Dirty
		}
		cancel()
	}
	return out
}

func compactSessionIDs(in []string) []string {
	var out []string
	for _, id := range in {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func (c *Component) confirmSpaceClose(ctx context.Context, lang i18n.Lang, machine, token string, now time.Time) (spaceCloseDone, error) {
	ctx = c.host.EnsureArchiveSource(ctx, proto.ArchiveSourceSpaceClose, proto.ArchiveActionSpaceClose)
	plan, err := c.book.take(token, machine, now)
	if err != nil {
		return spaceCloseDone{}, err
	}
	rows, err := c.spaceCloseRows(ctx, machine)
	if err != nil {
		return spaceCloseDone{}, err
	}
	for _, id := range plan.sessions {
		if row, ok := rows[id]; spaceCloseListed(row, ok) && c.host.AgentCloseBusy(row) {
			return spaceCloseDone{}, spaceCloseRefusal(http.StatusConflict, "agent_busy", "busy")
		}
	}
	if plan.workspace != "" && workspaceOutsiders(rows, plan.workspace, plan.sessions) > 0 {
		return spaceCloseDone{}, spaceCloseRefusal(http.StatusConflict, "space_changed", "changed")
	}
	out := spaceCloseDone{Agents: make([]spaceCloseAgent, len(plan.sessions))}
	var wg sync.WaitGroup
	gate := make(chan struct{}, spaceCloseParallel)
	for i, id := range plan.sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			out.Agents[i] = c.closeSpaceAgent(ctx, lang, machine, id, rows[id])
		}()
	}
	wg.Wait()
	var archived []string
	allClosed := true
	for _, a := range out.Agents {
		if a.Archived {
			archived = append(archived, a.SessionID)
		}
		if a.Outcome != c.closed && a.Outcome != c.notRunning && a.Outcome != spaceCloseGone {
			allClosed = false
		}
	}
	if plan.workspace != "" {
		out.Workspace = c.closeSpaceWorkspace(ctx, lang, machine, plan.workspace, allClosed)
	}
	if len(archived) > 0 {
		out.UndoToken, out.UndoExpiresAt = c.book.undo(spaceCloseUndo{machine: machine, sessions: archived,
			expires: now.Add(spaceCloseTTL)}, now)
	}
	c.host.PublishList(machine)
	return out, nil
}

// closeSpaceAgent archives and closes one Agent, as "Archive and close" does.
func (c *Component) closeSpaceAgent(ctx context.Context, lang i18n.Lang, machine, id string, row proto.Session) spaceCloseAgent {
	agent := spaceCloseAgent{SessionID: id, Title: row.Title}
	outcome, reasonKey, detail, err := c.host.ArchiveAndClose(ctx, machine, id)
	status, code, refused := c.host.ArchiveRefusal(err)
	switch {
	case err == nil:
		agent.Archived, agent.Outcome, agent.Detail = true, outcome, detail
		if reasonKey != "" {
			agent.Reason = i18n.T(lang, reasonKey)
		}
	case refused && status == http.StatusNotFound:
		agent.Outcome = spaceCloseGone
	case refused && code == "agent_busy":
		agent.Outcome, agent.Reason = Blocked, i18n.T(lang, c.spaceCloseBusyKey(row))
	default:
		c.host.Logf("space close %s/%s: %v", machine, id, err)
		agent.Outcome, agent.Reason = c.failed, i18n.T(lang, "hub-agent_archives.storage")
	}
	return agent
}

// closeSpaceWorkspace closes herdr workspace ws once its Agents are: it reads the list again first, since the node's
// close stops whatever runs in the workspace without asking.
func (c *Component) closeSpaceWorkspace(ctx context.Context, lang i18n.Lang, machine, ws string, agentsClosed bool) *spaceCloseWorkspace {
	out := &spaceCloseWorkspace{WorkspaceID: ws, Kind: spaceCloseHerdr, Action: WorkspaceKeep}
	if !agentsClosed {
		out.Reason = i18n.T(lang, "hub-space_close.workspace_agents_open")
		return out
	}
	rows, err := c.spaceCloseRows(ctx, machine)
	if err != nil {
		out.Reason = i18n.T(lang, "hub-space_close.workspace_failed")
		return out
	}
	for _, row := range rows {
		if inSpaceWorkspace(row, ws) {
			// Closed Agents leave the list's live rows; one still there started or turned busy since.
			out.Reason = i18n.T(lang, "hub-space_close.workspace_busy")
			return out
		}
	}
	call, cancel := context.WithTimeout(context.WithoutCancel(ctx), spaceCloseWorkspaceMax)
	defer cancel()
	params := map[string]any{"workspace_id": ws, "kind": spaceCloseHerdr, "close_only": true, "preview": true}
	var preview proto.WorktreeDeletePreview
	if err := c.host.Call(call, machine, "worktree.delete", params, &preview); err != nil {
		return spaceCloseWorkspaceFailed(out, lang, err)
	}
	params = map[string]any{"workspace_id": ws, "kind": spaceCloseHerdr, "close_only": true, "preview_token": preview.PreviewToken}
	var res proto.WorktreeDeleteResult
	if err := c.host.Call(call, machine, "worktree.delete", params, &res); err != nil {
		return spaceCloseWorkspaceFailed(out, lang, err)
	}
	if !res.Removed {
		out.Reason = i18n.T(lang, "hub-space_close.workspace_failed")
		out.Detail = string(res.State)
		return out
	}
	out.Action = WorkspaceDone
	c.host.Logf("space close %s: closed workspace %s", machine, ws)
	return out
}

func spaceCloseWorkspaceFailed(out *spaceCloseWorkspace, lang i18n.Lang, err error) *spaceCloseWorkspace {
	out.Reason = i18n.T(lang, "hub-space_close.workspace_failed")
	out.Detail = err.Error()
	var re *rpc.Error
	if errors.As(err, &re) && strings.TrimSpace(re.Message) != "" {
		out.Detail = re.Message
	}
	return out
}

func (c *Component) undoSpaceClose(ctx context.Context, lang i18n.Lang, machine, token string, now time.Time) (spaceCloseUndone, error) {
	ctx = c.host.EnsureArchiveSource(ctx, proto.ArchiveSourceSpaceClose, proto.ArchiveActionSpaceCloseUndo)
	undo, err := c.book.takeUndo(token, machine, now)
	if err != nil {
		return spaceCloseUndone{}, err
	}
	out := spaceCloseUndone{Restored: []string{}}
	for _, id := range undo.sessions {
		if _, err := c.host.SetAgentArchive(ctx, machine, id, false); err != nil {
			agent := spaceCloseAgent{SessionID: id, Outcome: c.failed, Reason: i18n.T(lang, "hub-space_close.undo_failed")}
			if status, _, refused := c.host.ArchiveRefusal(err); refused && status == http.StatusNotFound {
				agent.Outcome, agent.Reason = spaceCloseGone, ""
			}
			out.Failed = append(out.Failed, agent)
			continue
		}
		out.Restored = append(out.Restored, id)
	}
	return out, nil
}

func newSpaceCloseToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// plan keeps a preview's token, dropping expired ones.
func (b *Book) plan(p spaceClosePlan, now time.Time) (string, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	if b.plans == nil {
		b.plans = map[string]spaceClosePlan{}
	}
	token := newSpaceCloseToken()
	b.plans[token] = p
	return token, p.expires
}

// take spends a preview's token: once, on its own machine, before it expires.
func (b *Book) take(token, machine string, now time.Time) (spaceClosePlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	p, ok := b.plans[token]
	if !ok || p.machine != machine {
		return spaceClosePlan{}, spaceCloseRefusal(http.StatusGone, "preview_expired", "expired")
	}
	delete(b.plans, token)
	return p, nil
}

func (b *Book) undo(u spaceCloseUndo, now time.Time) (string, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	if b.undos == nil {
		b.undos = map[string]spaceCloseUndo{}
	}
	token := newSpaceCloseToken()
	b.undos[token] = u
	return token, u.expires
}

func (b *Book) takeUndo(token, machine string, now time.Time) (spaceCloseUndo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	u, ok := b.undos[token]
	if !ok || u.machine != machine {
		return spaceCloseUndo{}, spaceCloseRefusal(http.StatusGone, "undo_expired", "undo_expired")
	}
	delete(b.undos, token)
	return u, nil
}

func (b *Book) sweepLocked(now time.Time) {
	for k, p := range b.plans {
		if !now.Before(p.expires) {
			delete(b.plans, k)
		}
	}
	for k, u := range b.undos {
		if !now.Before(u.expires) {
			delete(b.undos, k)
		}
	}
}
