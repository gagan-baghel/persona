package node

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Headless Codex Assistant conversation rewind (#18238).
//
// Codex Assistant sessions run `codex app-server` (one thread per conversation). Rewinding calls
// `thread/revert` (falling back to `thread/rollback` on -32601) with conversation-only semantics, verifies
// the remaining turn list via readback, and refreshes the rollout transcript so truncated turns disappear.
// TRAE CLI (`traex`) and other unsupported launchers stay refused (`capabilities.rewind = false`).

// codexAssistantRewindSupported reports whether a Codex assistant session row can advertise capabilities.rewind=true.
func (n *Node) codexAssistantRewindSupported(id, cwd string, st sessionState, pass *codexListPass) bool {
	return !n.assistantRewindForbidden(id, cwd, st, pass)
}

func (n *Node) rewindCodexAssistant(ctx context.Context, id string, o rewindOpts) (map[string]any, error) {
	defer n.assistantExec().Life().Take(id)()

	n.mu.Lock()
	p := n.processes.Session(id)
	_, recovering := n.recoveryReg().Get(id)
	n.mu.Unlock()
	if recovering {
		return nil, rewindError(rewindBusy, "Wait for the session to become idle before rewinding.")
	}
	if p != nil && p.alive() {
		if err := n.checkLiveAssistantDir(p); err != nil {
			return nil, rewindError(rewindFailed, "%v", err)
		}
		p.refreshIdleCodexTasks(ctx, false)
		p.mu.Lock()
		other := p.agent != "codex"
		busy := p.workingLocked() || len(p.queuedLocked()) > 0
		cx := p.cx
		p.mu.Unlock()
		if other {
			return nil, rewindError(rewindUnsupported, "This assistant launcher does not support rewinding yet.")
		}
		if busy || cx == nil || cx.turn() != "" {
			return nil, rewindError(rewindBusy, "Wait for Codex to become idle before rewinding.")
		}
	}

	resolved := o
	targetItemID := strings.TrimSpace(o.TargetItemID)
	if f, err := n.file(id); err == nil {
		if _, _, rerr := f.RefreshSpan(); rerr == nil {
			if o.ExpectedHistory != "" {
				if cur := f.End().History; cur != "" && cur != o.ExpectedHistory {
					return nil, rewindError(rewindMismatch, "The conversation changed before rewinding. Reload and try again.")
				}
			}
			if targetItemID != "" {
				prompt, occ, after, itemID, rerr := resolveCodexTargetItem(f, targetItemID)
				if rerr != nil {
					return nil, rerr
				}
				resolved.Prompt = prompt
				resolved.Occurrence = occ
				resolved.PromptsAfter = &after
				targetItemID = itemID
			}
		} else if targetItemID != "" && strings.TrimSpace(o.Prompt) == "" {
			return nil, rewindError(rewindFailed, "Could not read the Codex conversation history: %v", rerr)
		}
	} else if targetItemID != "" && strings.TrimSpace(o.Prompt) == "" {
		return nil, rewindError(rewindNothing, "There is no message to rewind to.")
	}

	rctx, cancel := context.WithTimeout(ctx, rewindTotalLimit)
	defer cancel()

	// Resume an idle-reaped Codex assistant process on demand so offline/at-rest threads can still be rewound.
	if p == nil || !p.alive() {
		var st sessionState
		if n.state != nil {
			st, _ = n.state.get(id)
		}
		launcher := cmp.Or(st.Launcher, "codex")
		if err := n.ensureManaged(rctx, launcher); err != nil {
			return nil, rewindError(rewindFailed, "Could not resume the Codex assistant to rewind: %v", err)
		}
		execution := modelExecution{
			Source:                  st.ModelSource,
			Model:                   st.Model,
			Effort:                  st.ModelEffort,
			UseEffort:               st.ModelFingerprint != "",
			Fingerprint:             st.ModelFingerprint,
			IsMain:                  st.IsMain || n.hasWriteLaunchKept(id), // a kept boundary: its main process left it
			MainCompactWindow:       st.MainCompactWindow,
			ConfigDir:               st.ConfigDir,
			SupervisionInstructions: st.SupervisionInstructions,
			SupervisionRole:         st.SupervisionRole,
			StyleInstructions:       st.StyleInstructions,
			Origin:                  st.Origin,
			OriginKnown:             st.OriginKnown,
			FollowsSetting:          st.FollowsSetting,
			PersistedModel:          st.Model != "",
		}
		if execution.PersistedModel && execution.Model != "" {
			n.sanitizePersistedModel(rctx, id, launcher, st, &execution, false, st.IsMain || st.FollowsSetting, "")
		}
		if execution.Effort != "" && validModesFor("codex", "", execution.Effort) != nil {
			execution.Effort = ""
		}
		spawned, err := n.spawnCodexWithMode(id, st.Cwd, launcher, true, false, n.codexPermissionMode(id), execution)
		if err != nil {
			return nil, rewindError(rewindFailed, "Could not resume the Codex assistant to rewind: %v", err)
		}
		p = spawned
	}

	p.mu.Lock()
	cx := p.cx
	busy := p.workingLocked() || len(p.queuedLocked()) > 0
	p.mu.Unlock()
	if cx == nil || busy || cx.turn() != "" {
		return nil, rewindError(rewindBusy, "Wait for Codex to become idle before rewinding.")
	}
	cx.mu.Lock()
	rawID := cx.threadID
	cx.mu.Unlock()
	if rawID == "" {
		return nil, rewindError(rewindFailed, "%v", errCodexAssistantThreadUnresolved)
	}

	var state struct {
		Thread remoteThreadData `json:"thread"`
	}
	if err := cx.call(rctx, "thread/read", map[string]any{"threadId": rawID, "includeTurns": false}, &state); err != nil {
		return nil, rewindError(rewindFailed, "Could not read Codex thread status: %v", err)
	}
	if state.Thread.ID != "" && state.Thread.ID != rawID {
		return nil, rewindError(rewindMismatch, "The Codex conversation changed.")
	}
	if state.Thread.Status.Type == "active" {
		return nil, rewindError(rewindBusy, "Wait for Codex to become idle before rewinding.")
	}

	turns, err := readCodexRewindTurns(rctx, cx, rawID)
	if err != nil {
		return nil, rewindError(rewindFailed, "Could not read Codex turns: %v", err)
	}
	if len(turns) == 0 {
		return nil, rewindError(rewindNothing, "There is no message to rewind to.")
	}
	target, prompt, err := codexAssistantRewindTarget(turns, resolved)
	if err != nil {
		return nil, err
	}

	var reverted struct {
		Thread remoteThreadData `json:"thread"`
	}
	err = cx.call(rctx, "thread/revert", map[string]any{"threadId": rawID, "beforeTurnId": turns[target].ID}, &reverted)
	if codexMethodMissing(err) {
		err = cx.call(rctx, "thread/rollback", map[string]any{"threadId": rawID, "numTurns": len(turns) - target}, &reverted)
	}
	if err != nil {
		return nil, rewindError(rewindFailed, "Codex refused to rewind: %v", err)
	}

	if reverted.Thread.ID != "" && reverted.Thread.ID != rawID {
		return nil, rewindError(rewindFailed, "Codex rewound the conversation and returned an unexpected history segment.")
	}
	if newPath := reverted.Thread.Path; newPath != "" {
		deadline := time.Now().Add(3 * time.Second)
		for {
			if _, whole := readRolloutMeta(newPath); whole {
				break
			}
			if time.Now().After(deadline) {
				return nil, rewindError(rewindFailed, "Codex rewound the conversation. Its new history segment is still synchronizing.")
			}
			select {
			case <-rctx.Done():
				return nil, rctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		n.mu.Lock()
		oldPath := n.paths[id]
		n.paths[id] = newPath
		if n.pathsAt == nil {
			n.pathsAt = map[string]time.Time{}
		}
		n.pathsAt[id] = time.Now()
		if oldPath != newPath {
			delete(n.files, id)
			delete(n.metas, oldPath)
		}
		n.mu.Unlock()
	}

	// Verify readback before publishing success.
	remaining, err := readCodexRewindTurns(rctx, cx, rawID)
	if err != nil {
		return nil, rewindError(rewindFailed, "Codex rewound the conversation. Could not verify its current history: %v", err)
	}
	if len(remaining) != target {
		return nil, rewindError(rewindFailed, "Codex history changed during rewind. Reload the conversation.")
	}
	for i := range remaining {
		if remaining[i].ID != turns[i].ID {
			return nil, rewindError(rewindFailed, "Codex history changed during rewind. Reload the conversation.")
		}
	}

	if n.codexAppHistoryDir() != "" {
		if source, ok := n.codexSource(id); ok {
			invalidateCodexPaginated(source.home)
			_ = n.refreshCodexAppHistory(id)
		}
	}
	n.mu.Lock()
	delete(n.ctxSent, id)
	n.mu.Unlock()
	p.mu.Lock()
	p.partial.Reset()
	p.turnError, p.turnErrorKind, p.turnInterrupted = "", "", false
	p.mu.Unlock()

	history := ""
	if f, ferr := n.file(id); ferr == nil {
		_ = n.refresh(id, f)
		history = f.End().History
	}
	n.emitDelta(id, "")
	n.notifySessionsSoon()

	res := map[string]any{
		"prompt":        prompt,
		"restore":       RestoreConversation,
		"code_restored": false,
		"input_cleared": true,
		"first_message": target == 0,
	}
	if history != "" {
		res["history"] = history
	}
	if targetItemID != "" {
		res["target_item_id"] = targetItemID
	}
	return res, nil
}

// resolveCodexTargetItem resolves a target_item_id from a Codex transcript File into the prompt text,
// 1-based reverse occurrence, and prompts_after count expected by codexAssistantRewindTarget.
func resolveCodexTargetItem(f *transcript.File, targetItemID string) (prompt string, occurrence, promptsAfter int, canonicalID string, err error) {
	items, _, _ := f.Page(0, 1<<20)
	if len(items) == 0 {
		return "", 0, 0, "", rewindError(rewindMismatch, "The selected message was not found in the active conversation.")
	}
	compactSeq := f.LatestCompactSeq()
	linePrefix := func(id string) string {
		if i := strings.LastIndexByte(id, '#'); i > 0 {
			return id[:i]
		}
		return id
	}
	wantPrefix := linePrefix(targetItemID)

	type lineGroup struct {
		prefix  string
		firstID string
		seq     int
		items   []proto.Item
	}
	var groups []lineGroup
	byPrefix := map[string]int{}
	for _, it := range items {
		pref := linePrefix(it.ID)
		if idx, ok := byPrefix[pref]; ok {
			groups[idx].items = append(groups[idx].items, it)
			continue
		}
		byPrefix[pref] = len(groups)
		groups = append(groups, lineGroup{prefix: pref, firstID: it.ID, seq: it.Seq, items: []proto.Item{it}})
	}

	type codexInput struct {
		prefix    string
		firstID   string
		seq       int
		raw       string
		matchText bool
	}
	authoredText := func(list []proto.Item) (string, bool) {
		var parts []string
		hasContent := false
		for _, it := range list {
			if it.Role != "user" || it.Queued || it.Wake || it.From != "" || it.Injected != nil || it.Source != nil {
				return "", false
			}
			switch it.Kind {
			case proto.KindText:
				if prompts.IsSuperviseRound(it.Text) {
					return "", false
				}
				if it.ClientMsgID == "" && prompts.ParseInjected(it.Text) != nil {
					return "", false
				}
				parts = append(parts, it.Text)
				hasContent = true
			case proto.KindImage:
				if it.ToolUseID != "" {
					return "", false
				}
				hasContent = true
			default:
				return "", false
			}
		}
		if !hasContent {
			return "", false
		}
		return strings.Join(parts, "\n"), true
	}
	// codexInputGroup matches every transcript group produced from a Codex UserMessage item (including mid-turn
	// steers, heartbeats, peer relays, wake notices, supervision rounds, and injected prompts) so occurrence and
	// promptsAfter stay aligned with Codex app-server's turn items in codexAssistantRewindTarget / codexRewindTarget.
	codexInputGroup := func(list []proto.Item) (string, bool, bool) {
		hasUserItem := false
		for _, it := range list {
			if it.Role == "user" && (it.Kind == proto.KindText || (it.Kind == proto.KindImage && it.ToolUseID == "")) {
				hasUserItem = true
				break
			}
		}
		var parts []string
		hasContent := false
		matchText := true
		for _, it := range list {
			switch {
			case it.Role == "user" && it.Kind == proto.KindText:
				if it.From != "" || it.Source != nil {
					// Transcript parsing strips peer-relay and heartbeat envelopes that raw Codex turn items retain.
					matchText = false
				}
				parts = append(parts, it.Text)
				hasContent = true
			case it.Role == "user" && it.Kind == proto.KindImage && it.ToolUseID == "":
				hasContent = true
			case it.Role == "system" && it.Kind == proto.KindNotice && (it.Wake || hasUserItem):
				matchText = false
				hasContent = true
			default:
				return "", false, false
			}
		}
		if !hasContent {
			return "", false, false
		}
		return strings.Join(parts, "\n"), matchText, true
	}

	targetIdx, ok := byPrefix[wantPrefix]
	if !ok {
		return "", 0, 0, "", rewindError(rewindMismatch, "The selected message was not found in the active conversation.")
	}
	if _, authored := authoredText(groups[targetIdx].items); !authored {
		return "", 0, 0, "", rewindError(rewindUnsupported, "Only your own messages can be edited or rewound.")
	}
	if compactSeq > 0 && groups[targetIdx].seq < compactSeq {
		return "", 0, 0, "", rewindError(proto.CodeRewindBeforeCompact, "Messages before a context compaction cannot be rewound. You can branch to a new chat from there instead.")
	}

	var inputs []codexInput
	chosenPos := -1
	for i := range groups {
		raw, matchText, isInput := codexInputGroup(groups[i].items)
		if !isInput {
			continue
		}
		if i == targetIdx {
			chosenPos = len(inputs)
		}
		inputs = append(inputs, codexInput{
			prefix:    groups[i].prefix,
			firstID:   groups[i].firstID,
			seq:       groups[i].seq,
			raw:       raw,
			matchText: matchText,
		})
	}
	if chosenPos < 0 {
		return "", 0, 0, "", rewindError(rewindMismatch, "The selected message was not found in the active conversation.")
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	clean := func(s string) string {
		if stripped := strings.TrimSpace(transcript.StripInjected(s)); stripped != "" {
			return stripped
		}
		return strings.TrimSpace(s)
	}
	targetPrompt := clean(inputs[chosenPos].raw)
	wantSquashed := squash(targetPrompt)
	occ := 0
	for i := len(inputs) - 1; i >= chosenPos; i-- {
		if inputs[i].matchText && squash(clean(inputs[i].raw)) == wantSquashed {
			occ++
		}
	}
	return targetPrompt, occ, len(inputs) - 1 - chosenPos, inputs[chosenPos].firstID, nil
}

// codexAssistantRewindTarget matches a Codex assistant turn while stripping injected Persona context blocks
// that deliver() prepends alongside the user's message.
func codexAssistantRewindTarget(turns []codexRewindTurn, o rewindOpts) (int, string, error) {
	type input struct {
		turn, inTurn int
		raw, clean   string
	}
	var inputs []input
	for ti, turn := range turns {
		if turn.Status == "inProgress" {
			return 0, "", rewindError(rewindBusy, "Codex has an unfinished turn.")
		}
		inTurn := 0
		for _, item := range turn.Items {
			if item.Type != "userMessage" {
				continue
			}
			var parts []string
			for _, part := range item.Content {
				if part.Type == "text" {
					parts = append(parts, part.Text)
				}
			}
			raw := strings.Join(parts, "\n")
			clean := strings.TrimSpace(transcript.StripInjected(raw))
			if clean == "" {
				clean = strings.TrimSpace(raw)
			}
			inputs = append(inputs, input{turn: ti, inTurn: inTurn, raw: raw, clean: clean})
			inTurn++
		}
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	wantRaw := squash(o.Prompt)
	wantClean := squash(transcript.StripInjected(o.Prompt))
	if wantClean == "" {
		wantClean = wantRaw
	}
	occurrence := 0
	for i := len(inputs) - 1; i >= 0; i-- {
		p := inputs[i]
		if squash(p.raw) != wantRaw && squash(p.clean) != wantClean && squash(p.clean) != wantRaw {
			continue
		}
		occurrence++
		if occurrence != o.Occurrence {
			continue
		}
		if o.PromptsAfter != nil && len(inputs)-1-i != *o.PromptsAfter {
			break
		}
		if p.inTurn != 0 {
			return 0, "", rewindError(rewindUnsupported, "Codex can rewind to the first message of a turn. Select that message to rewind this turn.")
		}
		return p.turn, p.clean, nil
	}
	return 0, "", rewindError(rewindMismatch, "The selected message moved. Reload the conversation before rewinding.")
}
