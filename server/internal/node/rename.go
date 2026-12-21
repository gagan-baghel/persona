package node

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

// renameWorktree targets a listed host container, including one with no Agents.
func (n *Node) renameWorktree(ctx context.Context, kind, workspace, name string) error {
	name = strings.Join(strings.Fields(name), " ")
	if workspace == "" || name == "" || utf8.RuneCountInString(name) > maxLabel {
		return fmt.Errorf("worktree and a name of 1 to %d characters are required", maxLabel)
	}
	if rt, runtime, err := n.worktreeRuntime(ctx, kind); runtime { // an engine runtime's workspace: its title
		if err != nil {
			return err
		}
		return n.runtimeRenameWorkspace(ctx, rt, workspace, name)
	}
	h, err := n.hostOfKind(kind)
	if err != nil {
		return err
	}
	org, ok := h.(host.Organizer)
	if !ok {
		return unsupported(h)
	}
	launch, ok := h.(host.Launcher)
	if !ok {
		return unsupported(h)
	}
	spaces, err := launch.Spaces(ctx)
	if err != nil {
		return err
	}
	for _, space := range spaces {
		if space.ID == workspace {
			if err := org.RenameSpace(ctx, workspace, name); err != nil {
				return err
			}
			_ = n.refreshHosts(ctx, h)
			return nil
		}
	}
	return fmt.Errorf("the selected worktree is no longer available")
}

// renameSpace renames a workspace (what the phone calls a space) in the host it is in (spaceOrganizer) and returns the
// name it shows now: a named herdr session's with the session in front (sessionLabel, #2196), which the hub keys pins
// and to-do links by; on the own herdr server never the home space's label (ordinarySpaceLabel), and the home space
// itself is not renamed (home_space_rename, herdrHost.RenameSpace). An engine runtime's space (Paseo's project, by its
// id or one of its workspaces') is renamed in the runtime (runtimeworkspaces_manage.go).
func (n *Node) renameSpace(ctx context.Context, workspaceID, name string) (string, error) {
	name = strings.TrimSpace(name)
	if workspaceID == "" || name == "" {
		return "", fmt.Errorf("workspace and name are required")
	}
	if h, space := n.runtimeSpace(workspaceID); h != nil {
		return n.runtimeRenameSpace(ctx, h, space, name)
	}
	org, err := n.spaceOrganizer(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	if err := org.RenameSpace(ctx, workspaceID, name); err != nil {
		return "", err
	}
	if _, ok := org.(*herdrHost); ok {
		if session, _ := herdr.SplitID(workspaceID); session != "" {
			return sessionLabel(session, strings.TrimPrefix(name, session+sessionLabelSep)), nil
		}
		return ordinarySpaceLabel(name), nil
	}
	return name, nil
}

// spaceOrganizer is the host a space is in. Space ids carry no host kind: with one host that renames and is the default
// engine, its own (as always); with several (a set, herdr and Tern say), or when the default engine is no terminal host
// (Paseo beside herdr), the first that lists the space, the default host first, else the default host's. With the
// default engine no terminal host, a space no host lists is no space of this machine's terminals.
func (n *Node) spaceOrganizer(ctx context.Context, space string) (host.Organizer, error) {
	var hs []host.Host
	for _, h := range n.hosts.All() {
		_, org := h.(host.Organizer)
		_, lists := h.(host.SpaceLister)
		if org && lists {
			hs = append(hs, h)
		}
	}
	def := n.defaultKind()
	terminal := n.hosts.Get(def) != nil // the default engine is one of the terminal hosts
	if len(hs) > 1 || len(hs) == 1 && !terminal {
		slices.SortStableFunc(hs, func(a, b host.Host) int {
			return boolRank(b.Kind() == def) - boolRank(a.Kind() == def)
		})
		for _, h := range hs {
			spaces, err := h.(host.SpaceLister).Spaces(ctx)
			if err == nil && slices.ContainsFunc(spaces, func(s host.Space) bool { return s.ID == space }) {
				return h.(host.Organizer), nil
			}
		}
	}
	if !terminal && def != "" {
		// in the request's language by its code (the hub words it: rpc-errors.space_gone)
		return nil, refusal("space_gone", i18n.T(i18n.Default, "rpc-errors.space_gone"), nil)
	}
	return hostCap[host.Organizer](n)
}

// boolRank orders true before false.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// renameSession renames the herdr tab a session runs in and / or the Claude session itself. A live claude gets
// `/rename <title>` (it records a custom-title, shown in its prompt, /resume and our lists); for one that is not
// running we append the same custom-title line Claude Code writes.
func (n *Node) renameSession(ctx context.Context, id string, tab, title *string) error {
	if tab != nil {
		if name := strings.TrimSpace(*tab); name != "" {
			if done, tabID := n.starts.nameTab(id, name); done {
				tab = nil
			} else if tabID != "" { // a tab start() made: in the host sessions start in
				org, err := hostCap[host.Organizer](n)
				if err != nil {
					return err
				}
				if err := org.RenameSlot(ctx, tabID, name); err != nil {
					return err
				}
				tab = nil
			}
		}
	}
	a, live := n.agent(id)
	if tab != nil {
		name := strings.TrimSpace(*tab)
		if name == "" || !live || a.TabID == "" {
			return fmt.Errorf("the tab can only be renamed while the session runs in a terminal")
		}
		org, _, err := paneCap[host.Organizer](n, a.PaneID)
		if err != nil {
			return err
		}
		if err := org.RenameSlot(ctx, a.TabID, name); err != nil {
			return err
		}
	}
	if title == nil {
		return nil
	}
	t := strings.Join(strings.Fields(*title), " ")
	if t == "" {
		return fmt.Errorf("empty title")
	}
	if err := n.renameNativeTitle(ctx, id, t, a, live); err != nil {
		return err
	}
	// Persona's carried title is also the fallback while the runtime's own title is catching up.
	n.state.update(id, func(st *sessionState) bool {
		if st.InheritedTitle == "" || st.InheritedTitle == t {
			return false
		}
		st.InheritedTitle = t
		return true
	})
	return nil
}

func (n *Node) renameNativeTitle(ctx context.Context, id, title string, a host.Agent, live bool) error {
	if home, thread, codex := n.codexThread(id); codex {
		if server := n.codexArchiveServer(id, home); server != nil {
			call, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return server.wire.call(call, "thread/name/set", map[string]any{"threadId": thread, "name": title}, nil)
		}
		if !live {
			return fmt.Errorf("%w: connect this Codex session before renaming it", host.ErrUnsupported)
		}
	}
	if a.Agent == agyAgent {
		conversation := n.agyConversation(id, a.PaneID)
		h := n.runtimes.agyPaneRenameConn(conversation, n.agyRootKnownFor(conversation), n.agyDataRoot())
		if h == nil || h.peer == nil {
			return fmt.Errorf("%w: Antigravity rename requires a linked conversation and companion", host.ErrUnsupported)
		}
		runtimeID := agyAgent + "-" + conversation
		callCtx, cancel := context.WithTimeout(ctx, runtimeCallTimeout)
		defer cancel()
		var out json.RawMessage
		if err := h.peer.Call(callCtx, "session.rename", map[string]any{"session_id": runtimeID, "title": title}, &out); err != nil {
			if !isRPCError(err) {
				err = fmt.Errorf("%s: %w", h.label(), err)
			}
			return err
		}
		h.setSessionManualTitle(runtimeID, title)
		n.publishSessionsSoon()
		return nil
	}
	if live && !n.isAssistantSession(id) {
		// As with other Persona commands, refuse to type /rename into a dialog or a draft (#19353, #17042).
		kind := a.Agent
		if kind == "" {
			kind = "claude"
		}
		if err := n.checkPaneFor(ctx, a.PaneID, kind, sendOpts{}); err != nil {
			return err
		}
		return n.prompt(ctx, a.PaneID, "/rename "+title)
	}
	return n.retitle(id, title)
}

// guardedSlotRenamer is a host that renames a tab only while it still shows the expected name, read fresh from the
// host itself (orcaHost.RenameSlotIf): its cached layout may be older than a rename the owner just made.
type guardedSlotRenamer interface {
	RenameSlotIf(ctx context.Context, slot, expected, name string) error
}

// renameObservedTab rechecks the host label before applying an automatic name based on a potentially stale inventory.
func (n *Node) renameObservedTab(ctx context.Context, id, tab, expected, name string) error {
	a, live := n.agent(id)
	if !live || tab == "" || a.TabID != tab {
		return fmt.Errorf("the session's tab changed")
	}
	h, _, err := n.paneHost(a.PaneID)
	if err != nil {
		return err
	}
	if g, ok := h.(guardedSlotRenamer); ok { // Orca: its own fresh read of the layout
		return g.RenameSlotIf(ctx, tab, expected, name)
	}
	org, ok := h.(host.Organizer)
	if !ok || h.Kind() != host.Herdr && h.Kind() != host.HerdrCore {
		return unsupported(h)
	}
	layout, err := h.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(layout.Slots, func(slot host.Slot) bool {
		return slot.ID == tab && strings.TrimSpace(slot.Label) == expected
	}) {
		return fmt.Errorf("the tab name changed")
	}
	return org.RenameSlot(ctx, tab, name)
}

// titleRetry is how often a title given before its conversation's transcript existed looks for it again, titleWait how
// long it looks (a conversation that has not written its first turn by then is not going to). Tests shorten them.
var (
	titleRetry = 500 * time.Millisecond
	titleWait  = 5 * time.Minute
)

// retitle appends the custom-title line Claude Code writes for /rename to the session's transcript. An assistant
// conversation renamed right after it started (the Feishu /agent names its conversation at once) has no transcript
// yet: Claude writes it with the first turn. Its title is kept and written once the transcript is there, the newest
// one if it is renamed again meanwhile; one whose process ends first is dropped (#5866). titleMu orders the writes, so
// a kept title never lands after a newer one written directly.
func (n *Node) retitle(id, title string) error {
	n.titleMu.Lock()
	defer n.titleMu.Unlock()
	s := n.switches()
	s.mu.Lock()
	_, waiting := s.titles[id]
	if waiting {
		s.titles[id] = title
	}
	s.mu.Unlock()
	if waiting {
		return nil
	}
	if p := n.transcriptPath(id); p != "" {
		return appendCustomTitle(p, id, title)
	}
	n.mu.Lock()
	proc := n.processes.Session(id)
	n.mu.Unlock()
	if proc == nil {
		return fmt.Errorf("transcript for session %s not found", id)
	}
	s.mu.Lock()
	if s.titles == nil {
		s.titles = map[string]string{}
	}
	s.titles[id] = title
	s.mu.Unlock()
	go n.titleWhenWritten(id, proc.exited)
	return nil
}

// titleWhenWritten waits for the transcript of a conversation retitle kept a title for, then writes the newest one.
// When the process ends first, it looks once more (the last turn may have just been written) and drops the title.
func (n *Node) titleWhenWritten(id string, exited <-chan struct{}) {
	tick := time.NewTicker(titleRetry)
	defer tick.Stop()
	giveUp := time.NewTimer(titleWait)
	defer giveUp.Stop()
	s := n.switches()
	for last := false; ; {
		if p := n.transcriptPath(id); p != "" {
			n.titleMu.Lock()
			s.mu.Lock()
			title := s.titles[id]
			delete(s.titles, id)
			s.mu.Unlock()
			if err := appendCustomTitle(p, id, title); err != nil {
				n.logf("rename %s: %v", id, err)
			}
			n.titleMu.Unlock()
			return
		}
		if last {
			s.mu.Lock()
			delete(s.titles, id)
			s.mu.Unlock()
			n.logf("rename %s: no transcript appeared, the title is dropped", id)
			return
		}
		select {
		case <-tick.C:
		case <-exited:
			last = true
		case <-giveUp.C:
			last = true
		}
	}
}

// appendCustomTitle appends to a transcript the custom-title line Claude Code writes for /rename.
func appendCustomTitle(p, id, title string) error {
	line, _ := json.Marshal(map[string]string{"type": "custom-title", "customTitle": title, "sessionId": id})
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
