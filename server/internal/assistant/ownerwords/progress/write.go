package progress

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/report/reportadapt"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// How much of a text the brief and a read show the models, in characters.
const (
	lineText  = 1500
	notesText = 300
)

// Write records what the run's model judged of one listed task: per line a response, the task's progress, and the
// decisions it put to the owner; then the card is drawn again. A write that does not hold is refused whole, with every
// part named. Its read token moves the sessions' cursors to where that read reached.
func (p *Progress) Write(ctx context.Context, call modapi.ToolCall, w modapi.OwnerWordsProgressWrite) (string, error) {
	r, err := p.current(ctx, call)
	if err != nil {
		return "", err
	}
	p.renew(ctx, r)
	r.mu.Lock()
	l := r.task(string(w.Task))
	mark, marked := r.tokens[w.Read]
	r.mu.Unlock()
	if l == nil {
		return "", fmt.Errorf("%s is not one of this run's tasks; write one of: %s", w.Task, strings.Join(r.ids(), ", "))
	}
	if w.Read != "" && (!marked || mark.task != l.task.ID) {
		return "", fmt.Errorf("%q is not a read token of %s: pass the one its workspace_progress_read gave, or none", w.Read, w.Task)
	}
	listed := make([]modapi.OwnerUtteranceID, 0, len(l.lines))
	for _, line := range l.lines {
		listed = append(listed, modapi.OwnerUtteranceID(strconv.FormatInt(line.ID, 10)))
	}
	checked, err := reportadapt.Check(listed, w)
	if err != nil {
		return "", err
	}
	st := p.store()
	if st == nil {
		return "", errNoStore
	}
	now := time.Now().UTC()
	row := db.ProgressWrite{TaskID: l.task.ID}
	basis := basisOf(r.id, mark)
	for _, x := range checked.Responses {
		id, _ := strconv.ParseInt(string(x.Utterance), 10, 64)
		row.Responses = append(row.Responses, db.UtteranceResponseRow{UtteranceID: id, Summary: x.Summary, Kind: string(x.Kind),
			Basis: basis, RunID: r.id, UpdatedAt: now})
	}
	if x := checked.Progress; x != nil {
		row.Progress = &db.TaskProgressRow{Summary: x.Summary, State: string(x.State), On: x.On, RunID: r.id, At: now}
	}
	if _, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, st.WriteProgress(ctx, row) }); err != nil {
		return "", err
	}
	if marked {
		p.updateState(ctx, func(s *state) {
			if s.Sessions == nil {
				s.Sessions = map[string]cursor{}
			}
			for k, c := range mark.positions {
				s.Sessions[k] = c
			}
		})
	}
	if len(checked.Decisions) > 0 {
		r.mu.Lock()
		machine, conversation := r.machine, r.conversation
		r.mu.Unlock()
		p.updateState(ctx, func(s *state) {
			if s.Card == nil || s.Card.ID != cardID(r.id) {
				return
			}
			s.Card.Decisions = slices.DeleteFunc(s.Card.Decisions, func(d decisionNote) bool { return d.Task == l.task.ID })
			for _, d := range checked.Decisions {
				s.Card.Decisions = append(s.Card.Decisions, decisionNote{Task: l.task.ID, Question: d.Question, Options: d.Options,
					Machine: machine, Conversation: conversation})
			}
		})
	}
	r.mu.Lock()
	r.written[l.task.ID] = true
	left := []string{}
	for _, x := range r.tasks {
		if !r.written[x.task.ID] {
			left = append(left, x.task.ID)
		}
	}
	r.mu.Unlock()
	p.drawCard(ctx, r)
	p.host.Logf("assistant: owner words progress: run %s wrote %s: %d responses, progress %t, %d decisions", r.id, l.task.ID,
		len(row.Responses), row.Progress != nil, len(checked.Decisions))
	if len(left) == 0 {
		return "Written; the card shows it. Every listed task is written: finish with workspace_progress_done.", nil
	}
	return fmt.Sprintf("Written; the card shows it. Not written yet: %s.", strings.Join(left, ", ")), nil
}

// basisOf is what a write's responses say they rest on: the run and how far its read reached in each session.
func basisOf(run string, mark readMark) json.RawMessage {
	type read struct {
		Session string `json:"session"`
		To      int    `json:"to_seq"`
	}
	b := struct {
		Run  string `json:"run"`
		Read []read `json:"read,omitempty"`
	}{Run: run}
	for k, c := range mark.positions {
		b.Read = append(b.Read, read{Session: k, To: c.Seq})
	}
	raw, _ := json.Marshal(b)
	return raw
}

// Finish ends the run for its conversation: the note it leaves for the next run is kept, the card drawn a last time,
// the conversation archived and the lease released.
func (p *Progress) Finish(ctx context.Context, call modapi.ToolCall, note string) (string, error) {
	r, err := p.current(ctx, call)
	if err != nil {
		return "", err
	}
	if utf8.RuneCountInString(note) > noteMost {
		note = textfmt.Cut(note, noteMost)
	}
	p.updateState(ctx, func(s *state) { s.Note = strings.TrimSpace(note) })
	r.mu.Lock()
	unwritten := 0
	for _, x := range r.tasks {
		if !r.written[x.task.ID] {
			unwritten++
		}
	}
	r.mu.Unlock()
	select {
	case r.finished <- struct{}{}:
	default:
	}
	if unwritten > 0 {
		return fmt.Sprintf("Done; %d listed tasks were left unwritten and come back next run.", unwritten), nil
	}
	return "Done; the card at the top of the main chat is up to date.", nil
}

// brief is r's first message: the instructions and the list as data.
func (p *Progress) brief(r *run, tasks, waiting []*listed, note state) (string, error) {
	data := prompts.OwnerWordsProgressData{Tasks: make([]prompts.OwnerWordsProgressTask, 0, len(tasks))}
	for _, l := range tasks {
		t := prompts.OwnerWordsProgressTask{ID: l.task.ID, Title: l.task.Title, Notes: textfmt.Cut(l.task.Notes, notesText),
			Project: l.task.Project, New: l.task.Opened && !l.task.Seen, Progress: progressOf(l.task), Lines: linesOf(l.lines),
			Sessions: make([]prompts.OwnerWordsProgressSession, 0, len(l.sessions))}
		for _, s := range l.sessions {
			t.Sessions = append(t.Sessions, prompts.OwnerWordsProgressSession{Machine: s.MachineID, Session: s.SessionID,
				Title: s.Title, Directory: s.Dir, State: liveState(sessionRead{s: s}), Moved: s.moved})
		}
		data.Tasks = append(data.Tasks, t)
	}
	for _, l := range waiting {
		data.NotReadYet = append(data.NotReadYet, prompts.OwnerWordsProgressTaskName{ID: l.task.ID, Title: l.task.Title})
	}
	if last := note.LastRun; last != nil && !last.Ended.IsZero() {
		data.LastRun = &prompts.OwnerWordsProgressLastRun{Ended: last.Ended.Format(time.RFC3339), Note: note.Note}
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(data); err != nil {
		return "", err
	}
	return prompts.RenderOwnerWordsProgressStart(prompts.OwnerWordsProgressStart{Language: languageName(r.lang), Asked: r.asked,
		AwayHours: max(1, int(r.awayFor.Round(time.Hour)/time.Hour)), Tasks: len(tasks), Waiting: len(waiting),
		Data: strings.TrimSuffix(buf.String(), "\n")}), nil
}

// briefSource marks a run's brief as Persona's own message, never the owner's: the chat search index, and so the queue
// of the owner's words, leave it out (prompts.ItemSource).
func briefSource(l i18n.Lang) *proto.MessageSource {
	return &proto.MessageSource{Kind: proto.SourceOwnerWordsProgress, Title: title(l)}
}

// languageName is the owner's language as the prompts name it: its own name, "" for Simplified Chinese.
func languageName(l i18n.Lang) string {
	if !i18n.Valid(l) || l == i18n.ZhHans {
		return ""
	}
	return l.Name()
}
