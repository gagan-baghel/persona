package progress

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Sorting with Persona (docs/assistant/owner-utterances.md "Sorting with Persona", #25733): the owner taps the card's
// sort button, and the hub hands what waits to be sorted to the main chat as their request. The main chat settles what
// it is sure of with the tools here and asks the owner about the rest on ask_user cards. Code keeps the batch, checks
// each step's shape, and lets a step create or close a task only on an answer the owner gave on an ask_user card in
// that conversation; it writes each step, records it on the card with Undo, and draws the card. What an item is about
// is the main chat's judgment, never a rule here.
//
// A step the main chat takes on its own is written as a triage's verdict (its model persona-sort), so the triage never
// shows it as one of the owner's corrections; a step on the owner's answer is their correction.

// The sort's card actions: the button, and Undo on a record entry (undo:<entry>).
const (
	sortAction = "sort"
	undoPrefix = "undo:"
	recordPage = "sort_record"
)

// What a sort takes and keeps: the most items one sort takes, the most open tasks it offers, how long its tools answer
// and its record entries stay on the card, the longest reason, and how many of each kind a drawing reads to count them.
const (
	sortMost    = 30
	offerMost   = 40
	sortKeep    = 7 * 24 * time.Hour
	whyMost     = 300
	pendingMost = 500
)

// How a verdict the main chat made on its own is written: its model and prompt version (owner_utterances.triage_model,
// triage_prompt_version).
const (
	sortModel         = "persona-sort"
	sortPromptVersion = 1
)

// The kinds of a sort's items.
const (
	kindOpened    = "opened"
	kindSuggested = "suggested"
	kindUnsure    = "unsure"
)

// Why a sort's card action did not go through: the hand-off to the main chat failed, or the task to close on Undo has
// been started.
var (
	errHandOff = errors.New("the items could not be handed to the main chat")
	errStarted = errors.New("the task has been started")
)

// active says the sort is under way at now: not ended, and its conversation used its tools within quietMost.
func (s *sortNote) active(now time.Time) bool {
	return s != nil && s.Ended.IsZero() && now.Sub(s.Last) < quietMost
}

// item is the item id of s, or nil.
func (s *sortNote) item(id string) *sortItem {
	for i := range s.Items {
		if s.Items[i].ID == id {
			return &s.Items[i]
		}
	}
	return nil
}

// field is the name of it's field on the card's confirm page, which also keys its row.
func (it sortItem) field() string {
	switch it.Kind {
	case kindOpened:
		return fieldTask + it.Ref
	case kindSuggested:
		return fieldSuggest + it.Ref
	}
	return fieldLine + it.Ref
}

// batchOf is a sort's items: what waits on the card (c), the tasks the triage opened, then the suggestions, then the
// unsure lines, leaving out the rows the owner settled with the form, at most sortMost. An item the sort before asked
// the owner about (asked, by field) stays asked: its answer is still to come.
func batchOf(c confirmations, done map[string]settled, asked map[string]bool) []sortItem {
	var out []sortItem
	add := func(it sortItem) {
		if _, ok := done[it.field()]; ok || len(out) >= sortMost {
			return
		}
		it.ID, it.Asked = "i"+strconv.Itoa(len(out)+1), asked[it.field()]
		out = append(out, it)
	}
	for _, t := range c.tasks {
		add(sortItem{Kind: kindOpened, Ref: t.ID, Title: textfmt.Cut(oneLine(t.Title), rowText)})
	}
	for _, x := range c.suggestions {
		add(sortItem{Kind: kindSuggested, Ref: strconv.FormatInt(x.line.ID, 10), Title: textfmt.Cut(oneLine(x.title), rowText)})
	}
	for _, l := range c.lines {
		add(sortItem{Kind: kindUnsure, Ref: strconv.FormatInt(l.ID, 10), Title: "“" + textfmt.Cut(oneLine(l.Text), rowText) + "”"})
	}
	return out
}

// startSort serves the card's sort button: it keeps the batch, draws the card as sorting, and hands the batch to the
// main chat. While a sort is under way a second tap changes nothing; a card that is not the newest, or has nothing to
// sort, answers errChanged. When the hand-off fails the sort is taken back and errHandOff answers.
func (p *Progress) startSort(ctx context.Context, conversation, key string) error {
	st := p.store()
	if st == nil {
		return errNoStore
	}
	now := time.Now().UTC()
	p.drawing.Lock()
	note := p.loadState(ctx)
	n := note.Card
	if n == nil || n.ID != key || n.Conversation != conversation {
		p.drawing.Unlock()
		return errChanged
	}
	if note.Sort.active(now) {
		p.drawing.Unlock()
		return nil
	}
	c, err := p.confirmations(ctx, st)
	if err != nil {
		p.drawing.Unlock()
		return err
	}
	asked, _ := cardFacts{sort: note.Sort}.asked()
	items := batchOf(c, n.Settled, asked)
	free := 0
	for _, it := range items {
		if !it.Asked {
			free++
		}
	}
	if free == 0 {
		p.drawing.Unlock()
		return errChanged // nothing but what waits for the owner's answers
	}
	tasks, err := withTimeout(ctx, func(ctx context.Context) ([]db.ProgressTask, error) { return st.ProgressTasks(ctx, offerMost) })
	if err != nil {
		p.drawing.Unlock()
		return err
	}
	machine, main := p.host.MainConversation(ctx)
	s := &sortNote{ID: newSortID(), Card: n.ID, Started: now, Last: now, Machine: machine, Conversation: main, Items: items, Count: free}
	for i, t := range tasks {
		s.Tasks = append(s.Tasks, sortTask{ID: "t" + strconv.Itoa(i+1), Task: t.ID, Title: textfmt.Cut(oneLine(t.Title), rowText),
			Project: t.Project})
	}
	p.updateState(ctx, func(x *state) { x.Sort = s })
	p.redraw(ctx, p.runOf(n), n, true)
	p.drawing.Unlock()

	l := p.host.Lang(ctx)
	count := i18n.Args{"count": free}
	text := prompts.RenderOwnerWordsSort(prompts.OwnerWordsSort{Language: languageName(l), Count: free,
		Title: tr(l, "sort_context_title", count), Button: tr(l, "sort_button", count), Request: tr(l, "sort_request", count)})
	m, conv, err := p.host.HandToMain(ctx, text, s.ID)
	p.drawing.Lock()
	defer p.drawing.Unlock()
	p.updateState(ctx, func(x *state) {
		if x.Sort == nil || x.Sort.ID != s.ID {
			return
		}
		if err != nil {
			x.Sort = nil // nothing reached the chat: the button is back
			return
		}
		x.Sort.Machine, x.Sort.Conversation = m, conv
	})
	if err != nil {
		p.host.Logf("assistant: owner words progress: hand a sort to the main chat: %v", err)
		if c := p.loadState(ctx).Card; c != nil {
			p.redraw(ctx, p.runOf(c), c, true)
		}
		return errHandOff
	}
	return nil
}

// newSortID is a sort's id.
func newSortID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// sortFor is the latest sort, when call comes from the conversation it went to and it is recent enough to answer;
// otherwise ErrOwnerWordsNotSorting.
func (p *Progress) sortFor(ctx context.Context, call modapi.ToolCall) (*sortNote, error) {
	if p.loop.Load() == nil {
		return nil, modapi.ErrOwnerWordsProgressUnavailable
	}
	if !p.mainCaller(ctx, call) {
		return nil, modapi.ErrOwnerWordsNotSorting
	}
	s := p.loadState(ctx).Sort
	if s == nil || string(call.Machine) != s.Machine || string(call.Session) != s.Conversation || time.Since(s.Started) > sortKeep {
		return nil, modapi.ErrOwnerWordsNotSorting
	}
	return s, nil
}

// touch keeps that the sort's conversation used its tools now: it is still under way.
func (p *Progress) touch(ctx context.Context, id string, now time.Time) {
	p.updateState(ctx, func(x *state) {
		if x.Sort != nil && x.Sort.ID == id {
			x.Sort.Last = now
		}
	})
}

// sortLines are the lines a drawing or a step reads for a sort's items: the suggestions and the unsure lines still
// waiting, by line id.
type sortLines struct {
	suggestions map[string]suggestion
	unsure      map[string]db.OwnerUtteranceRow
}

// readSortLines reads what of the sort's items still waits.
func (p *Progress) readSortLines(ctx context.Context, st Store) (sortLines, error) {
	out := sortLines{suggestions: map[string]suggestion{}, unsure: map[string]db.OwnerUtteranceRow{}}
	since := time.Now().Add(-unsureSince)
	rows, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return st.SuggestedOwnerUtterances(ctx, since, pendingMost)
	})
	if err != nil {
		return out, err
	}
	for _, x := range suggestionsOf(rows, len(rows)) {
		out.suggestions[strconv.FormatInt(x.line.ID, 10)] = x
	}
	lines, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return st.UnsureOwnerUtterances(ctx, since, pendingMost)
	})
	for _, l := range lines {
		out.unsure[strconv.FormatInt(l.ID, 10)] = l
	}
	return out, err
}

// lines are item it's lines that still wait (a suggestion's every line, an unsure line), oldest first; none once it
// was settled elsewhere. A task the triage opened has its attached lines.
func (p *Progress) lines(ctx context.Context, st Store, w sortLines, it sortItem) ([]db.OwnerUtteranceRow, error) {
	switch it.Kind {
	case kindSuggested:
		return w.suggestions[it.Ref].lines, nil
	case kindUnsure:
		if l, ok := w.unsure[it.Ref]; ok {
			return []db.OwnerUtteranceRow{l}, nil
		}
		return nil, nil
	}
	return withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) { return st.TaskOwnerUtterances(ctx, it.Ref) })
}

// sortData is what workspace_sorting_items answers: JSON data, never instructions.
type sortData struct {
	Items []sortDataItem `json:"items"`
	Tasks []sortTask     `json:"open_tasks"`
}

// sortDataItem is one item as the main chat reads it: its id, kind and title, whether it was asked about, how it was
// settled ("" while it waits; "elsewhere" when the owner settled it another way), and the owner's lines on it.
type sortDataItem struct {
	ID      string         `json:"id"`
	Kind    string         `json:"kind"`
	Title   string         `json:"title"`
	Asked   bool           `json:"asked,omitempty"`
	Settled string         `json:"settled,omitempty"`
	Lines   []sortDataLine `json:"lines,omitempty"`
}

// sortDataLine is one of the owner's lines: their words, when and where they said them, and the automatic sorting's
// reason.
type sortDataLine struct {
	Words  string `json:"words"`
	At     string `json:"at"`
	Where  string `json:"where,omitempty"`
	Reason string `json:"sorting_reason,omitempty"`
}

// SortItems answers workspace_sorting_items: the batch, with each item's lines, and the open tasks it offers.
func (p *Progress) SortItems(ctx context.Context, call modapi.ToolCall) (string, error) {
	s, err := p.sortFor(ctx, call)
	if err != nil {
		return "", err
	}
	st := p.store()
	if st == nil {
		return "", errNoStore
	}
	p.touch(ctx, s.ID, time.Now().UTC())
	w, err := p.readSortLines(ctx, st)
	if err != nil {
		return "", err
	}
	loc := p.host.Location(ctx)
	data := sortData{Items: make([]sortDataItem, 0, len(s.Items)), Tasks: s.Tasks}
	for _, it := range s.Items {
		x := sortDataItem{ID: it.ID, Kind: it.Kind, Title: it.Title, Asked: it.Asked}
		if it.Done != "" {
			x.Settled = "by this sort"
			if it.Kind != kindOpened {
				x.Title = ""
			}
			data.Items = append(data.Items, x)
			continue
		}
		lines, err := p.lines(ctx, st, w, it)
		if err != nil {
			return "", err
		}
		if len(lines) == 0 && it.Kind != kindOpened {
			x.Settled = "elsewhere"
			x.Title = "" // a cached title can quote a deleted line
		}
		for _, l := range lines {
			x.Lines = append(x.Lines, sortDataLine{Words: textfmt.Cut(l.Text, lineText), At: l.At.In(loc).Format("2006-01-02 15:04"),
				Where: cmpOr(l.ConversationTitle, cmpOr(l.TabTitle, l.Directory)), Reason: l.TriageReason})
		}
		data.Items = append(data.Items, x)
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(data); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// SortApply answers workspace_sorting_apply: each step is checked and written on its own (one that does not hold says
// why and changes nothing), then the card is drawn again. It answers a line a step.
func (p *Progress) SortApply(ctx context.Context, call modapi.ToolCall, in modapi.OwnerWordsSortApply) (string, error) {
	authorized, err := p.sortFor(ctx, call)
	if err != nil {
		return "", err
	}
	if len(in.Items) == 0 || len(in.Items) > sortMost {
		return "", fmt.Errorf("give 1 to %d items", sortMost)
	}
	st := p.store()
	if st == nil {
		return "", errNoStore
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	note := p.loadState(ctx)
	s := note.Sort
	if s == nil || s.ID != authorized.ID || s.Machine != authorized.Machine || s.Conversation != authorized.Conversation {
		return "", modapi.ErrOwnerWordsNotSorting
	}
	w, err := p.readSortLines(ctx, st)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	a := &sortRun{p: p, st: st, s: s, w: w, l: p.host.Lang(ctx), now: now}
	if n := note.Card; n != nil {
		a.next = len(n.Record)
		a.entries = n.Record
	}
	var out []string
	for _, step := range in.Items {
		said, err := a.step(ctx, step)
		if err != nil {
			out = append(out, step.Item+": not done: "+err.Error())
			continue
		}
		out = append(out, step.Item+": "+said)
	}
	s.Last = now
	p.updateState(ctx, func(x *state) {
		if x.Sort != nil && x.Sort.ID == s.ID {
			x.Sort = s
		}
		if x.Card != nil {
			x.Card.Record = append(x.Card.Record, a.added...)
		}
	})
	if n := p.loadState(ctx).Card; n != nil {
		p.redraw(ctx, p.runOf(n), n, true)
	}
	left := 0
	for _, it := range s.Items {
		if it.Done == "" {
			left++
		}
	}
	out = append(out, fmt.Sprintf("%d of %d items still wait.", left, len(s.Items)))
	return strings.Join(out, "\n"), nil
}

// sortRun is one workspace_sorting_apply call: the sort, the lines that wait, the owner's language, its time, the
// record entries it added, and the entries before it (for the tasks this sort created).
type sortRun struct {
	p       *Progress
	st      Store
	s       *sortNote
	w       sortLines
	l       i18n.Lang
	now     time.Time
	next    int
	entries []sortEntry
	added   []sortEntry
}

// step checks and writes one step; it answers what it did.
func (a *sortRun) step(ctx context.Context, step modapi.OwnerWordsSortStep) (string, error) {
	it := a.s.item(step.Item)
	switch {
	case it == nil:
		return "", fmt.Errorf("not an item of this sort (i1 to i%d)", len(a.s.Items))
	case it.Done != "":
		return "", errors.New("already settled by this sort")
	}
	why := textfmt.Cut(oneLine(step.Why), whyMost+1)
	if step.Do != modapi.OwnerWordsSortAsked && (why == "" || utf8.RuneCountInString(why) > whyMost) {
		return "", fmt.Errorf("why: one line of 1 to %d characters, in the owner's language", whyMost)
	}
	owner := false
	if q := strings.TrimSpace(step.Question); q != "" {
		ok, err := answered(ctx, a.st, a.s, q)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errors.New("no ask_user card in this conversation since the sort began has this question with the owner's answer: " +
				"ask them first, then pass the question exactly as asked")
		}
		owner = true
	}
	switch step.Do {
	case modapi.OwnerWordsSortAsked:
		it.Asked = true
		return "marked as asked; the card says the owner was asked", nil
	case modapi.OwnerWordsSortKeep:
		if it.Kind != kindOpened {
			return "", errors.New("keep is for a task the triage opened")
		}
		if err := see(ctx, a.st, it.Ref, a.now); err != nil {
			return "", err
		}
		a.settle(it, sortEntry{Do: string(step.Do), Task: it.Ref, TaskTitle: it.Title, Why: why, Owner: owner})
		return "kept", nil
	case modapi.OwnerWordsSortClose:
		if it.Kind != kindOpened {
			return "", errors.New("close is for a task the triage opened")
		}
		if !owner {
			return "", errors.New("a task is closed only on the owner's answer: pass question")
		}
		return a.close(ctx, it, why)
	case modapi.OwnerWordsSortNotTask, modapi.OwnerWordsSortAttach:
		if it.Kind == kindOpened {
			return "", errors.New("for a task the triage opened, keep it or (on the owner's answer) close it")
		}
		return a.place(ctx, it, step, why, owner)
	case modapi.OwnerWordsSortCreate:
		if it.Kind == kindOpened {
			return "", errors.New("a task the triage opened exists already: keep it")
		}
		if !owner {
			return "", errors.New("a task is created only on the owner's answer: ask them, then pass question")
		}
		return a.create(ctx, it, step, why)
	}
	return "", fmt.Errorf("do: one of attach, not_task, keep, create, close, asked")
}

// asksRead is how many of a conversation's latest cards answered reads to find a question the owner answered.
const asksRead = 200

// answered checks for the owner's answer to this exact question in the sort's conversation since it began.
func answered(ctx context.Context, st Store, s *sortNote, question string) (bool, error) {
	recs, err := withTimeout(ctx, func(ctx context.Context) ([]db.InteractionRecord, error) {
		return st.Interactions(ctx, s.Machine, s.Conversation, asksRead)
	})
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		ix, res := r.Interaction, r.Resolution
		if ix.ToolName != "ask_user" || ix.Kind != proto.IxQuestion || ix.CreatedAt.Before(s.Started) || res == nil || res.Cancel ||
			res.Dismiss || res.AnsweredBy != "" {
			continue
		}
		for _, q := range ix.Questions {
			if strings.TrimSpace(q.Question) == question && strings.TrimSpace(res.Answers[q.Question]) != "" {
				return true, nil
			}
		}
	}
	return false, nil
}

// settle records that e settled it.
func (a *sortRun) settle(it *sortItem, e sortEntry) {
	a.next++
	e.ID, e.Sort, e.Item, e.Title, e.At = "r"+strconv.Itoa(a.next)+"-"+a.s.ID[:min(6, len(a.s.ID))], a.s.ID, it.ID, it.Title, a.now
	it.Done, it.Asked = e.ID, false
	a.added = append(a.added, e)
}

// task resolves a step's task: an open task the sort offers (t…), or new:<item> for one this sort created.
func (a *sortRun) task(ref string) (string, string, error) {
	if item, ok := strings.CutPrefix(ref, "new:"); ok {
		for _, e := range slices.Concat(a.entries, a.added) {
			if e.Sort == a.s.ID && e.Item == item && e.Do == string(modapi.OwnerWordsSortCreate) {
				return e.Task, e.TaskTitle, nil
			}
		}
		return "", "", fmt.Errorf("task %s: this sort created no task for %s", ref, item)
	}
	for _, t := range a.s.Tasks {
		if t.ID == ref {
			return t.Task, t.Title, nil
		}
	}
	return "", "", fmt.Errorf("task %q: one of the open tasks offered (t1 to t%d), or new:<item>", ref, len(a.s.Tasks))
}

// place settles a suggestion or an unsure line as not a task or onto an open task: on the owner's answer as their
// correction, otherwise as the main chat's own verdict.
func (a *sortRun) place(ctx context.Context, it *sortItem, step modapi.OwnerWordsSortStep, why string, owner bool) (string, error) {
	task, title := "", ""
	if step.Do == modapi.OwnerWordsSortAttach {
		var err error
		if task, title, err = a.task(step.Task); err != nil {
			return "", err
		}
	}
	lines, err := a.p.lines(ctx, a.st, a.w, *it)
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", errors.New("settled elsewhere already")
	}
	e := sortEntry{Do: string(step.Do), Task: task, TaskTitle: title, Why: why, Owner: owner}
	for _, l := range lines {
		e.Lines = append(e.Lines, priorOf(l))
		if err := a.write(ctx, l, task, why, owner); err != nil {
			return "", err
		}
	}
	a.settle(it, e)
	if task == "" {
		return "not a task", nil
	}
	return "put on " + strconv.Quote(title), nil
}

// write writes one line's place: on task ("" for not a task), as the owner's correction or the main chat's verdict.
func (a *sortRun) write(ctx context.Context, l db.OwnerUtteranceRow, task, why string, owner bool) error {
	if owner {
		if task == "" {
			return correct(ctx, a.st, l.ID, modapi.OwnerUtteranceVerdictNotTask, "", a.now)
		}
		return correct(ctx, a.st, l.ID, modapi.OwnerUtteranceVerdictTask, task, a.now)
	}
	s := db.OwnerUtteranceSorting{Triage: db.OwnerUtteranceTriage{ID: l.ID, State: db.UtteranceStateSorted, Triage: storedNotTask,
		Reason: why, Model: sortModel, PromptVersion: sortPromptVersion, At: a.now}}
	if task != "" {
		s.Triage.Triage = storedTask + task
		s.Link = &db.TaskWordsLink{UtteranceID: l.ID, TaskID: task, By: db.TaskWordsByTriage, At: a.now}
	}
	_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, a.st.SortOwnerUtteranceInto(ctx, s) })
	return err
}

// create creates the task the owner said yes to, with its item's lines and With's: the first line opened it.
func (a *sortRun) create(ctx context.Context, it *sortItem, step modapi.OwnerWordsSortStep, why string) (string, error) {
	with := []*sortItem{}
	for _, id := range step.With {
		x := a.s.item(id)
		switch {
		case x == nil || x == it:
			return "", fmt.Errorf("with: %q is not another item of this sort", id)
		case x.Done != "":
			return "", fmt.Errorf("with: %s is settled already", id)
		case x.Kind == kindOpened:
			return "", fmt.Errorf("with: %s is a task already", id)
		}
		with = append(with, x)
	}
	lines, err := a.p.lines(ctx, a.st, a.w, *it)
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", errors.New("settled elsewhere already")
	}
	title := textfmt.Cut(oneLine(cmpOr(step.Title, strings.Trim(it.Title, "“”"))), newTitleMost)
	task := sortTaskID(it.Ref, a.s.ID, it.Tries)
	if err := a.p.host.CreateTask(ctx, task, title, lines[0].Text, ""); err != nil {
		return "", err
	}
	e := sortEntry{Do: string(modapi.OwnerWordsSortCreate), Task: task, TaskTitle: title, Why: why, Owner: true}
	for i, l := range lines {
		e.Lines = append(e.Lines, priorOf(l))
		verdict := modapi.OwnerUtteranceVerdictTask
		if i == 0 {
			verdict = modapi.OwnerUtteranceVerdictNewTask
		}
		if err := correct(ctx, a.st, l.ID, verdict, task, a.now); err != nil {
			return "", err
		}
	}
	a.settle(it, e)
	for _, x := range with {
		xl, err := a.p.lines(ctx, a.st, a.w, *x)
		if err != nil {
			return "", err
		}
		xe := sortEntry{Do: string(modapi.OwnerWordsSortAttach), Task: task, TaskTitle: title, Why: why, Owner: true}
		for _, l := range xl {
			xe.Lines = append(xe.Lines, priorOf(l))
			if err := correct(ctx, a.st, l.ID, modapi.OwnerUtteranceVerdictTask, task, a.now); err != nil {
				return "", err
			}
		}
		a.settle(x, xe)
	}
	return "created " + strconv.Quote(title) + " (new:" + it.ID + ")", nil
}

// close closes a task the triage opened that the owner says is none: its lines are corrected so, and it is seen.
func (a *sortRun) close(ctx context.Context, it *sortItem, why string) (string, error) {
	lines, err := a.p.lines(ctx, a.st, a.w, *it)
	if err != nil {
		return "", err
	}
	e := sortEntry{Do: string(modapi.OwnerWordsSortClose), Task: it.Ref, TaskTitle: it.Title, Why: why, Owner: true}
	for _, l := range lines {
		e.Lines = append(e.Lines, priorOf(l))
		if err := correct(ctx, a.st, l.ID, modapi.OwnerUtteranceVerdictNotTask, "", a.now); err != nil {
			return "", err
		}
	}
	if err := see(ctx, a.st, it.Ref, a.now); err != nil {
		return "", err
	}
	if err := a.p.host.SetTaskDone(ctx, it.Ref, true); err != nil {
		return "", err
	}
	a.settle(it, e)
	return "closed", nil
}

// priorOf is l as it was before a step changed it.
func priorOf(l db.OwnerUtteranceRow) priorLine {
	return priorLine{ID: l.ID, Triage: l.Triage, Reason: l.TriageReason, Model: l.TriageModel, Prompt: l.TriagePromptVersion, At: l.TriagedAt}
}

// How a line's triage names a task and not a task (owner_utterances.triage).
const (
	storedTask    = "task:"
	storedNotTask = "not_task"
	storedNew     = "new:"
)

// sortTaskID is the id of the task a sort creates for the item whose line (or task) is ref, its tries'th: taken from
// them, so a step sent twice finds the task instead of making another, and one made again after an Undo is new.
func sortTaskID(ref, sort string, tries int) string {
	sum := sha256.Sum256([]byte("owner-words-sort-new:" + ref + ":" + sort + ":" + strconv.Itoa(tries)))
	return "todo_" + hex.EncodeToString(sum[:8])
}

// SortDone answers workspace_sorting_done: the sort is no longer under way (the card's button is back); its tools still
// answer for the items that wait, such as the ones the owner has not answered yet.
func (p *Progress) SortDone(ctx context.Context, call modapi.ToolCall) (string, error) {
	s, err := p.sortFor(ctx, call)
	if err != nil {
		return "", err
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	p.endSort(ctx, s.ID)
	left := 0
	for _, it := range s.Items {
		if it.Done == "" {
			left++
		}
	}
	if left > 0 {
		return fmt.Sprintf("Done; %d items still wait on the card. When the owner answers about one, settle it with workspace_sorting_apply.", left), nil
	}
	return "Done; nothing of this sort waits.", nil
}

// endSort ends sort id now and draws the card again; p.drawing is held.
func (p *Progress) endSort(ctx context.Context, id string) {
	p.updateState(ctx, func(x *state) {
		if x.Sort != nil && x.Sort.ID == id && x.Sort.Ended.IsZero() {
			x.Sort.Ended = time.Now().UTC()
		}
	})
	if n := p.loadState(ctx).Card; n != nil {
		p.redraw(ctx, p.runOf(n), n, true)
	}
}

// sortLapse ends a sort whose conversation has not used its tools for quietMost: the card's button comes back.
func (p *Progress) sortLapse(ctx context.Context) {
	s := p.loadState(ctx).Sort
	if s == nil || !s.Ended.IsZero() || s.active(time.Now()) {
		return
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	p.endSort(ctx, s.ID)
}

// undo serves Undo on a record entry of card key: it puts back what the entry changed (and what was put into a task
// it created), takes the entries off the record, and makes their items wait again. A task it created that has been
// started is not closed: errStarted.
func (p *Progress) undo(ctx context.Context, conversation, key, id string) error {
	st := p.store()
	if st == nil {
		return errNoStore
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	note := p.loadState(ctx)
	n := note.Card
	if n == nil || n.ID != key || n.Conversation != conversation {
		return errChanged
	}
	i := slices.IndexFunc(n.Record, func(e sortEntry) bool { return e.ID == id })
	if i < 0 {
		return errChanged
	}
	e := n.Record[i]
	gone := []sortEntry{e}
	if e.Do == string(modapi.OwnerWordsSortCreate) {
		views, err := withTimeout(ctx, func(ctx context.Context) (map[string]assistantwire.TodoSummary, error) {
			v, _, err := p.host.TaskViews(ctx, map[string]bool{e.Task: true})
			return v, err
		})
		if err != nil {
			return err
		}
		if v, ok := views[e.Task]; ok && !untouched(v) {
			return errStarted
		}
		for _, x := range n.Record {
			if x.ID != e.ID && x.Sort == e.Sort && x.Task == e.Task {
				gone = append(gone, x)
			}
		}
		if err := p.host.SetTaskDone(ctx, e.Task, true); err != nil {
			return err
		}
	}
	for _, x := range gone {
		if err := p.putBack(ctx, st, x); err != nil {
			return err
		}
	}
	p.updateState(ctx, func(s *state) {
		if s.Card != nil && s.Card.ID == n.ID {
			s.Card.Record = slices.DeleteFunc(s.Card.Record, func(r sortEntry) bool {
				return slices.ContainsFunc(gone, func(g sortEntry) bool { return g.ID == r.ID })
			})
		}
		if s.Sort == nil {
			return
		}
		for _, g := range gone {
			if g.Sort != s.Sort.ID {
				continue
			}
			if it := s.Sort.item(g.Item); it != nil && it.Done == g.ID {
				it.Done = ""
				if g.Do == string(modapi.OwnerWordsSortCreate) {
					it.Tries++
				}
			}
		}
	})
	if c := p.loadState(ctx).Card; c != nil {
		p.redraw(ctx, p.runOf(c), c, true)
	}
	return nil
}

// untouched: nobody has started on the task whose to-do view is v: it is still to do, or put off to someday.
func untouched(v assistantwire.TodoSummary) bool {
	return v.Phase == assistantwire.TodoPhaseTodo || v.Phase == assistantwire.TodoPhaseSomeday
}

// putBack puts back what entry e changed (its task, when it created one, is closed by the caller).
func (p *Progress) putBack(ctx context.Context, st Store, e sortEntry) error {
	switch e.Do {
	case string(modapi.OwnerWordsSortKeep):
		return unsee(ctx, st, e.Task)
	case string(modapi.OwnerWordsSortClose):
		if err := p.host.SetTaskDone(ctx, e.Task, false); err != nil {
			return err
		}
		for _, l := range e.Lines {
			link := &db.TaskWordsLink{UtteranceID: l.ID, TaskID: e.Task, By: db.TaskWordsByTriage, Opened: strings.HasPrefix(l.Triage, storedNew), At: l.At}
			if err := restore(ctx, st, l.ID, link); err != nil {
				return err
			}
		}
		return unsee(ctx, st, e.Task)
	}
	for _, l := range e.Lines {
		if e.Owner {
			if err := restore(ctx, st, l.ID, nil); err != nil {
				return err
			}
			continue
		}
		s := db.OwnerUtteranceSorting{Triage: db.OwnerUtteranceTriage{ID: l.ID, State: db.UtteranceStateSorted, Triage: l.Triage,
			Reason: l.Reason, Model: l.Model, PromptVersion: l.Prompt, At: l.At}}
		_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, st.SortOwnerUtteranceInto(ctx, s) })
		if err != nil && !errors.Is(err, db.ErrUtteranceCorrected) && !errors.Is(err, db.ErrUtteranceMissing) {
			return err // the owner sorted it since, or it is gone: theirs stands
		}
	}
	return nil
}

// restore takes back the owner's correction of line, with link as its link again.
func restore(ctx context.Context, st Store, line int64, link *db.TaskWordsLink) error {
	_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, st.RestoreOwnerUtterance(ctx, line, link)
	})
	if errors.Is(err, db.ErrUtteranceMissing) {
		return nil
	}
	return err
}

// unsee makes a task the triage opened new again.
func unsee(ctx context.Context, st Store, task string) error {
	_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, st.UnseeTaskWordsTask(ctx, task) })
	return err
}
