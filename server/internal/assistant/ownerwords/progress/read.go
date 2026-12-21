package progress

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// How a read reads: the most of an item's text it keeps, of a tool call's one line, of a failed result; how many
// turns it reads of a session no run read before; how many pages it reads after a cursor; and the reading sub-task's
// call (its answer's room and how long it may take, and the most of its answer handed on).
const (
	itemText     = 4000
	toolText     = 200
	errorText    = 300
	firstTurns   = 3
	pagesMost    = 8
	readTokens   = 4096
	readTimeout  = 3 * time.Minute
	findingsMost = 16 << 10
	headShare    = 3 // of a task's text over taskBytes, the start keeps a third and the end the rest
)

// itemsPage is one page of session.items.
type itemsPage struct {
	Items     []proto.Item `json:"items"`
	MoreAfter bool         `json:"more_after"`
}

// sessionRead is what a read got of one session: its turns as text, how far it read, and what it left unread.
type sessionRead struct {
	s       listedSession
	turns   string
	to      cursor
	reached bool
	notRead string
}

// Read reads one listed task for the run's conversation: the turns after the owner's last message in each of its
// sessions (after the cursor an earlier run left; the last few turns of a session none read), within the task's and the
// run's budget, then one call to the reading model (ReadPurpose) with them. It answers the model's findings, or the
// turns themselves when no reading model is set up or its call fails, and a read token that Write commits.
func (p *Progress) Read(ctx context.Context, call modapi.ToolCall, asked modapi.OwnerWordsProgressRead) (string, error) {
	task := asked.Task
	r, err := p.current(ctx, call)
	if err != nil {
		return "", err
	}
	p.renew(ctx, r)
	r.mu.Lock()
	l := r.task(string(task))
	spent := r.used >= runBytes
	r.mu.Unlock()
	if l == nil {
		return "", fmt.Errorf("%s is not one of this run's tasks; read one of: %s", task, strings.Join(r.ids(), ", "))
	}
	if spent {
		return fmt.Sprintf("The run's read budget is spent. Leave %s not read yet: write only what you already know of it, "+
			"or nothing; the next run reads it.", task), nil
	}
	select {
	case p.reads <- struct{}{}:
		defer func() { <-p.reads }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	// A correction, source deletion or retention pass can revoke a line
	// between the brief and this read. Never send a stale brief to the model.
	if len(l.lines) > 0 {
		ids := make([]int64, len(l.lines))
		for i, line := range l.lines {
			ids[i] = line.ID
		}
		kept, err := withTimeout(ctx, func(ctx context.Context) (map[int64]bool, error) {
			return p.store().RetainedOwnerUtterances(ctx, ids, l.task.ID)
		})
		if err != nil {
			return "", err
		}
		if len(kept) != len(ids) {
			return "", db.ErrUtteranceMissing
		}
	}
	reads := p.readSessions(ctx, l)
	cutTask(reads)
	size := 0
	for _, s := range reads {
		size += len(s.turns)
	}
	r.mu.Lock()
	r.used += size
	token := fmt.Sprintf("%s.%s.%d", r.id, l.task.ID, len(r.tokens)+1)
	mark := readMark{task: l.task.ID, positions: map[string]cursor{}}
	for _, s := range reads {
		if s.reached {
			mark.positions[sessionKey(s.s.MachineID, s.s.SessionID)] = s.to
		}
	}
	r.tokens[token] = mark
	r.mu.Unlock()
	in := readInput(l, reads)
	p.host.Logf("assistant: owner words progress: run %s reads %s: %d sessions, %d bytes", r.id, l.task.ID, len(reads), size)
	findings, model := p.findings(ctx, r, in)
	var b strings.Builder
	fmt.Fprintf(&b, "Read token: %s (pass it to workspace_progress_write for %s).\n", token, l.task.ID)
	for _, s := range reads {
		if s.notRead != "" {
			fmt.Fprintf(&b, "Not read yet in %s: %s.\n", s.s.SessionID, s.notRead)
		}
	}
	if findings != "" {
		fmt.Fprintf(&b, "\nFindings of the reading model (%s); judge them against the lines and quotes, and read more where they do not tell:\n%s\n", model, findings)
		return b.String(), nil
	}
	b.WriteString("\nNo reading model answered; the turns as read:\n")
	raw, _ := json.MarshalIndent(in, "", "  ")
	b.Write(raw)
	return b.String(), nil
}

// ids are r's tasks' ids, in order; r.mu is not held.
func (r *run) ids() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.tasks))
	for _, l := range r.tasks {
		out = append(out, l.task.ID)
	}
	return out
}

// readSessions reads each of l's sessions, at most sessionsPerTask, the latest linked first.
func (p *Progress) readSessions(ctx context.Context, l *listed) []sessionRead {
	owner := map[string]bool{} // the owner's lines in the sessions, by machine/session/item
	for _, line := range l.lines {
		owner[line.MachineID+"/"+line.SessionID+"/"+line.ItemID] = true
	}
	var out []sessionRead
	for _, s := range l.sessions[:min(len(l.sessions), sessionsPerTask)] {
		out = append(out, p.readSession(ctx, s, owner))
	}
	return out
}

// readSession reads one session after its cursor, page by page, within taskBytes; a session no run read gives its last
// firstTurns turns.
func (p *Progress) readSession(ctx context.Context, s listedSession, owner map[string]bool) sessionRead {
	out := sessionRead{s: s, to: s.from}
	var b strings.Builder
	params := map[string]any{"session_id": s.SessionID, "lazy_images": true}
	if s.have {
		params["after_seq"] = s.from.Seq
	} else {
		params["turns"] = firstTurns
	}
	for page := 0; ; page++ {
		var got itemsPage
		cctx, cancel := context.WithTimeout(ctx, storeTimeout)
		err := p.host.Call(cctx, s.MachineID, assistantwire.DeviceSessionItems, params, &got)
		cancel()
		if err != nil {
			out.notRead = "its computer did not answer (" + textfmt.Cut(err.Error(), 120) + ")"
			break
		}
		for _, it := range got.Items {
			writeItem(&b, it, owner[s.MachineID+"/"+s.SessionID+"/"+it.ID])
			out.to.Seq = max(out.to.Seq, it.Seq)
		}
		out.reached = true
		if !got.MoreAfter || !s.have {
			break
		}
		if page+1 >= pagesMost || b.Len() >= taskBytes {
			out.notRead = "later turns"
			break
		}
		params["after_seq"] = out.to.Seq
	}
	out.to.Rev, out.to.At = s.live.Rev, time.Now().UTC()
	out.turns = b.String()
	return out
}

// writeItem writes one transcript item as a read shows it: what the owner and the Agent said in full (cut long), a
// tool call on a line, a failed result, a notice; owner marks the owner's own line.
func writeItem(b *strings.Builder, it proto.Item, owner bool) {
	switch it.Kind {
	case proto.KindText:
		who := "Agent"
		if it.Role == "user" {
			who = "User"
			switch {
			case owner:
				who = "Owner"
			case it.From != "":
				who = "Message from " + it.From
			}
		}
		fmt.Fprintf(b, "%s: %s\n\n", who, textfmt.Cut(it.Text, itemText))
	case proto.KindToolUse:
		fmt.Fprintf(b, "→ %s %s\n", it.ToolName, textfmt.Cut(oneLine(toolGist(it.ToolInput)), toolText))
	case proto.KindToolResult:
		if it.IsError {
			fmt.Fprintf(b, "  ✗ %s\n", textfmt.Cut(oneLine(it.Text), errorText))
		}
	case proto.KindNotice, proto.KindRecap:
		if it.Text != "" {
			fmt.Fprintf(b, "(%s)\n", textfmt.Cut(oneLine(it.Text), errorText))
		}
	case proto.KindImage:
		b.WriteString("[image]\n")
	}
}

// toolGist is the one line a tool call's input comes to: its command, path, address or query when it has one.
func toolGist(input json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(input, &m)
	for _, k := range []string{"command", "file_path", "url", "query", "pattern", "description", "path"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return string(input)
}

// cutTask keeps a task's reads within taskBytes: each session's text over its share keeps its start and its end, the
// middle marked not read.
func cutTask(reads []sessionRead) {
	if len(reads) == 0 {
		return
	}
	share := taskBytes / len(reads)
	for i := range reads {
		t := reads[i].turns
		if len(t) <= share {
			continue
		}
		head := runeStart(t, share/headShare)
		tail := runeEnd(t, len(t)-(share-head))
		cut := len(t) - head - (len(t) - tail)
		reads[i].turns = t[:head] + fmt.Sprintf("\n… %d characters in the middle not read …\n", cut) + t[tail:]
		reads[i].notRead = cmp.Or(reads[i].notRead, "the middle of the turns")
	}
}

// runeStart is the largest index at most n that starts a rune of s; runeEnd the smallest at least n.
func runeStart(s string, n int) int {
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func runeEnd(s string, n int) int {
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n++
	}
	return n
}

// readInput is what the reading model reads of l.
func readInput(l *listed, reads []sessionRead) prompts.OwnerWordsProgressReadInput {
	in := prompts.OwnerWordsProgressReadInput{Task: prompts.OwnerWordsProgressTaskName{ID: l.task.ID, Title: l.task.Title},
		Notes: textfmt.Cut(l.task.Notes, notesText), Progress: progressOf(l.task), Lines: linesOf(l.lines)}
	for _, s := range reads {
		in.Sessions = append(in.Sessions, prompts.OwnerWordsProgressReadSession{Machine: s.s.MachineID, Session: s.s.SessionID,
			Title: s.s.Title, Directory: s.s.Dir, State: liveState(s), Turns: s.turns, NotRead: s.notRead})
	}
	return in
}

// liveState is a session's state as its computer lists it, "" when it does not.
func liveState(s sessionRead) string {
	if !s.s.known {
		return ""
	}
	return cmp.Or(s.s.live.State, s.s.live.Status)
}

// findings asks the reading model about in: its answer (a JSON object, cut to findingsMost) and model, or "" when no
// reading model is set up or it gave no object.
func (p *Progress) findings(ctx context.Context, r *run, in prompts.OwnerWordsProgressReadInput) (string, string) {
	model := p.host.PurposeModel(ReadPurpose)
	if model == nil {
		return "", ""
	}
	var user bytes.Buffer
	enc := json.NewEncoder(&user)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(in); err != nil {
		return "", ""
	}
	system := prompts.RenderJSONOnly(prompts.RenderOwnerWordsProgressRead(prompts.OwnerWordsProgressRead{Language: languageName(r.lang)}))
	cctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, err := model.Chat(cctx, ai.Request{System: system, Messages: []ai.Message{{Role: ai.RoleUser,
		Content: strings.TrimSuffix(user.String(), "\n")}}, MaxTokens: readTokens})
	if err != nil {
		p.host.Logf("assistant: owner words progress: run %s: reading model: %v", r.id, err)
		return "", ""
	}
	obj, err := ai.FirstObject(res.Text)
	if err != nil {
		return "", ""
	}
	return textfmt.Cut(obj, findingsMost), cmp.Or(res.Model, model.Config().Model)
}

// progressOf is a task's stored progress for the models, nil for none.
func progressOf(t db.ProgressTask) *prompts.OwnerWordsProgressState {
	if t.ProgressState == "" {
		return nil
	}
	return &prompts.OwnerWordsProgressState{Summary: t.ProgressSummary, State: t.ProgressState, On: t.ProgressOn,
		At: t.ProgressAt.Format(time.RFC3339)}
}

// linesOf are a task's lines for the models.
func linesOf(lines []db.ProgressLine) []prompts.OwnerWordsProgressLine {
	out := make([]prompts.OwnerWordsProgressLine, 0, len(lines))
	for _, l := range lines {
		line := prompts.OwnerWordsProgressLine{ID: fmt.Sprint(l.ID), At: l.At.Format(time.RFC3339), Channel: l.Channel,
			Where: cmp.Or(l.TabTitle, l.ConversationTitle, l.Directory), Text: textfmt.Cut(l.Text, lineText)}
		if l.Response.Kind != "" {
			line.Response = &prompts.OwnerWordsProgressResponse{Kind: l.Response.Kind, Summary: l.Response.Summary,
				At: l.Response.UpdatedAt.Format(time.RFC3339)}
		}
		out = append(out, line)
	}
	return out
}
