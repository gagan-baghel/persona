package progress

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// CardPrefix starts the key of a run's card (the run's id follows): Apply serves its form, and the model's view_update
// refuses it.
const CardPrefix = "view_progress_"

// What the card shows: at most rowsMost rows a section on its first page, the rest on a page of their own (at most
// pageRowsMost); at most confirmMost new tasks and unsure lines on the confirm page, each unsure line offering at most
// choicesMost open tasks; how far back unsure lines are offered; and how much of a text a row shows.
const (
	rowsMost     = 5
	pageRowsMost = 20
	confirmMost  = 6
	choicesMost  = 5
	unsureSince  = 7 * 24 * time.Hour
	rowText      = 120
	optionText   = 60
	fallbackMost = 2000
)

// The form's actions and values (the confirm page), and the action an app sends when the owner opens the card.
const (
	applyAction  = "apply"
	openedAction = "opened"
	confirmPage  = "confirm"
	valueKeep    = "keep"
	valueNotTask = "not_task"
	valueSkip    = "skip"
	valueNew     = "new"
	valueTask    = "task:"
	fieldTask    = "task:"
	fieldLine    = "line:"
	fieldSuggest = "suggest:"
	valueAdd     = "add"
)

// How the triage stores a suggestion (triage/batch.go): the line that suggests a new task, with its title, and a line
// that joins it, with the suggesting line's id.
const (
	storedSuggest = "suggest:"
	storedJoins   = "joins:"
)

// tr is key of the namespace assistant-owner_words in l.
func tr(l i18n.Lang, key string, args ...i18n.Args) string {
	return i18n.T(l, "assistant-owner_words."+key, args...)
}

// cardID is a run's card.
func cardID(run string) string { return CardPrefix + run }

// title is a run's conversation's name.
func title(l i18n.Lang) string { return tr(l, "progress_conversation_title") }

// hasCard says r's card is in the main chat.
func (p *Progress) hasCard(r *run) bool {
	n := p.loadState(p.host.RunCtx()).Card
	return n != nil && n.ID == cardID(r.id)
}

// showCard puts r's card into the main chat, the newest thing there and pinned to its top (the host's ShowCard), and
// redraws the one before as replaced.
func (p *Progress) showCard(ctx context.Context, r *run) {
	machine, conversation := p.host.MainConversation(ctx)
	if conversation == "" {
		p.host.Logf("assistant: owner words progress: run %s: no main chat for its card", r.id)
		return
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	prev := p.loadState(ctx).Card
	n := &cardNote{Machine: machine, Conversation: conversation, ID: cardID(r.id)}
	v, offered, status, _ := p.view(ctx, r, n)
	if err := checkCard(v); err != nil {
		p.host.Logf("assistant: owner words progress: run %s: its card does not hold: %v", r.id, err)
		return
	}
	// The new card first: it takes the pin from the one before in the same write (#23000), so the old card's last
	// drawing, below, reaches the apps without it.
	if err := p.host.DrawCard(ctx, machine, conversation, n.ID, v, true); err != nil {
		p.host.Logf("assistant: owner words progress: run %s: show its card: %v", r.id, err)
		return
	}
	n.Draws, n.Offered, n.Status, n.Digest = 1, offered, status, digest(v)
	p.logCard(n, v)
	p.updateState(ctx, func(s *state) { s.Card = n })
	if prev != nil && prev.ID != n.ID {
		if err := p.host.DrawCard(ctx, prev.Machine, prev.Conversation, prev.ID, replaced(r.lang), false); err != nil {
			p.host.Logf("assistant: owner words progress: retire the card %s: %v", prev.ID, err)
		}
	}
}

// drawCard redraws r's card from what is stored now.
func (p *Progress) drawCard(ctx context.Context, r *run) {
	p.drawing.Lock()
	defer p.drawing.Unlock()
	note := p.loadState(ctx)
	if note.Card == nil || note.Card.ID != cardID(r.id) {
		return
	}
	p.redraw(ctx, r, note.Card, true)
}

// redraw draws card n of r (nil r: its run is over) and keeps its new version; p.drawing is held. Unless always, a card
// that reads as it was last drawn, or that could not be read whole (a read failed: it would lose rows for a moment), is
// left as it is.
func (p *Progress) redraw(ctx context.Context, r *run, n *cardNote, always bool) {
	v, offered, status, whole := p.view(ctx, r, n)
	if err := checkCard(v); err != nil {
		p.host.Logf("assistant: owner words progress: the card %s does not hold: %v", n.ID, err)
		return
	}
	sum := digest(v)
	if !always && (!whole || sum == n.Digest) {
		return
	}
	if err := p.host.DrawCard(ctx, n.Machine, n.Conversation, n.ID, v, false); err != nil {
		p.host.Logf("assistant: owner words progress: draw the card %s: %v", n.ID, err)
		return
	}
	n.Draws, n.Offered, n.Status, n.Digest = n.Draws+1, offered, status, sum
	p.logCard(n, v)
	p.updateState(ctx, func(s *state) {
		if c := s.Card; c != nil && c.ID == n.ID {
			c.Draws, c.Offered, c.Status, c.Title, c.Rows, c.Looked, c.Digest = n.Draws, offered, status, n.Title, n.Rows, n.Looked, sum
		}
	})
}

// refresh draws the card again on the loop's tick when what it shows changed since it was drawn (#23246): a task's to-do
// view moved, a decision was answered elsewhere, so a handled row leaves it and needs_look follows. Only between runs (a
// run draws its own card) and while an app of the owner's is online (none would show it otherwise). One card, the
// newest, at most once a tick: the reads of a drawing (facts, with the tasks' views), and a draw only when it changed.
func (p *Progress) refresh(ctx context.Context) {
	p.mu.Lock()
	idle := p.run == nil && p.presence.online
	p.mu.Unlock()
	if !idle {
		return
	}
	p.drawing.Lock()
	defer p.drawing.Unlock()
	if n := p.loadState(ctx).Card; n != nil {
		p.redraw(ctx, nil, n, false)
	}
}

// digest names what a card shows, to tell a drawing that changes nothing.
func digest(v wire.View) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// logCard logs that card n was drawn: its id, how many times and its size, never its words.
func (p *Progress) logCard(n *cardNote, v wire.View) {
	raw, _ := json.Marshal(v)
	p.host.Logf("assistant: owner words progress: card %s drawn (%d), %d bytes", n.ID, n.Draws, len(raw))
}

// replaced is the card a newer run's card replaces.
func replaced(l i18n.Lang) wire.View {
	text := tr(l, "progress_replaced")
	return withFallback(wire.View{Sections: []wire.Section{{Items: []wire.Component{{Type: "text", Text: text, Style: "caption"}}}}}, text)
}

// checkCard refuses a card the apps would not draw (the schema's checks for an assistant card).
func checkCard(v wire.View) error {
	raw, err := json.Marshal(v)
	if err == nil {
		_, err = wire.ParseAssistantView(raw)
	}
	return err
}

// withFallback is v with its plain-text fallback, cut to the schema's limit.
func withFallback(v wire.View, text string) wire.View {
	v.Fallback = textfmt.Cut(text, fallbackMost)
	return v
}

// cardFacts is what a card is drawn from: the open tasks with their progress and the section their to-do views put them
// in (stands), the owner's recent lines with their responses, the tasks and lines waiting to be confirmed, and the run's
// decisions; whole unless a read failed.
type cardFacts struct {
	whole     bool
	tasks     []db.ProgressTask
	stands    map[string]string
	lines     []db.ProgressLine
	confirm   confirmations
	decisions map[string][]decisionRow
	sort      *sortNote   // the latest sort the owner handed to the main chat (sort.go), nil for none
	record    []sortEntry // what sorts settled, on this card, of the last sortKeep
}

// The sections a task's row may be in, by key; a task in none has no row but on the confirm page.
const (
	sectionDecide  = "decide"
	sectionDone    = db.ProgressDoneForReview
	sectionWorking = "working"
)

// stands are the sections the tasks' to-do views and main chat tray put them in, by task (#23246, #23240, #25810 D6):
// the hub's view and tray, never the run's word on a task, place its row, so the card matches the To-dos list and the
// main chat's In progress chip. Waiting for your decision while the view says Needs you (a quiet task's is not counted,
// as the list's counts leave it out); In progress while the main chat tray's running entry counts the task's group
// (falling back to Working or Waiting before the manager's first tray round); Done while its work is finished and
// nobody ticked it. A task anywhere else (parked, under review, shelved, not started, put off, can wait) is in none.
func stands(tasks []db.ProgressTask, views map[string]assistantwire.TodoSummary, running *assistantwire.ConversationTrayEntry) map[string]string {
	inRunning := runningTaskIDs(running, tasks)
	out := map[string]string{}
	for _, t := range tasks {
		v, ok := views[t.ID]
		switch {
		case ok && v.Section == assistantwire.TodoListSectionNeedsYou && !t.Quiet:
			out[t.ID] = sectionDecide
		case running != nil && inRunning[t.ID]:
			out[t.ID] = sectionWorking
		case running == nil && ok && (v.Section == assistantwire.TodoListSectionWorking || v.Section == assistantwire.TodoListSectionWaiting):
			out[t.ID] = sectionWorking
		case ok && v.Phase == assistantwire.TodoPhaseReady:
			out[t.ID] = sectionDone
		}
	}
	return out
}

// runningTaskIDs returns one task ID per counted task group in the main chat tray's running entry (#23240, #25810 D6):
// uncounted rows (not started, or not counted open), shelved rows, and standalone Agent rows are left out, and subtasks
// fold onto their root task so the card's In progress section matches the chip's count.
func runningTaskIDs(running *assistantwire.ConversationTrayEntry, tasks []db.ProgressTask) map[string]bool {
	out := map[string]bool{}
	if running == nil {
		return out
	}
	known := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		known[t.ID] = true
	}
	seenRoot := map[string]bool{}
	for _, r := range running.Rows {
		if r.Uncounted {
			continue
		}
		id, ok := strings.CutPrefix(string(r.Key), "task:")
		if !ok || id == "" {
			continue
		}
		if root, hasRoot := strings.CutPrefix(string(r.Root), "task:"); hasRoot && root != "" {
			if seenRoot[root] {
				continue
			}
			if known[root] {
				seenRoot[root], out[root] = true, true
				continue
			}
			if known[id] {
				seenRoot[root], out[id] = true, true
			}
			continue
		}
		if known[id] {
			seenRoot[id], out[id] = true, true
		}
	}
	return out
}

// decisionRow is a decision the run put to the owner, with where its question card is.
type decisionRow struct {
	question, options     string
	machine, conversation string
}

// confirmations are the tasks the triage opened that the owner has not seen, the lines it left unsure (newest first),
// and the new tasks it suggested (each with the lines that join it, oldest first) that the owner has not settled: all
// of them, up to pendingMost of each, so the card counts them all (the confirm page offers the newest confirmMost).
type confirmations struct {
	tasks       []db.ProgressTask
	lines       []db.OwnerUtteranceRow
	suggestions []suggestion
}

// suggestion is a new task the triage suggested: the line that suggests it, its title, and every line about it.
type suggestion struct {
	line  db.OwnerUtteranceRow
	title string
	lines []db.OwnerUtteranceRow
}

// suggestionsOf groups rows (suggest:… and joins:…) by the suggestion they belong to, oldest first, at most most; a
// line that joins a suggestion not among rows is left out.
func suggestionsOf(rows []db.OwnerUtteranceRow, most int) []suggestion {
	var out []suggestion
	at := map[string]int{}
	for _, r := range rows {
		if title, ok := strings.CutPrefix(r.Triage, storedSuggest); ok {
			at[strconv.FormatInt(r.ID, 10)] = len(out)
			out = append(out, suggestion{line: r, title: title, lines: []db.OwnerUtteranceRow{r}})
		}
	}
	for _, r := range rows {
		if id, ok := strings.CutPrefix(r.Triage, storedJoins); ok {
			if i, ok := at[id]; ok {
				out[i].lines = append(out[i].lines, r)
			}
		}
	}
	return out[max(0, len(out)-most):]
}

// confirmations reads what waits for the owner to confirm.
func (p *Progress) confirmations(ctx context.Context, st Store) (confirmations, error) {
	var c confirmations
	tasks, err := withTimeout(ctx, func(ctx context.Context) ([]db.ProgressTask, error) { return st.ProgressTasks(ctx, tasksRead) })
	if err != nil {
		return c, err
	}
	for _, t := range tasks {
		if t.Opened && !t.Seen {
			c.tasks = append(c.tasks, t)
		}
	}
	c.lines, err = withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return st.UnsureOwnerUtterances(ctx, time.Now().Add(-unsureSince), pendingMost)
	})
	if err != nil {
		return c, err
	}
	rows, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return st.SuggestedOwnerUtterances(ctx, time.Now().Add(-unsureSince), pendingMost)
	})
	c.suggestions = suggestionsOf(rows, len(rows))
	return c, err
}

// offered is what of c the confirm page offers: the first confirmMost tasks, the newest confirmMost unsure lines and
// the latest confirmMost suggestions.
func (c confirmations) offered() confirmations {
	return confirmations{tasks: c.tasks[:min(len(c.tasks), confirmMost)], lines: c.lines[:min(len(c.lines), confirmMost)],
		suggestions: c.suggestions[max(0, len(c.suggestions)-confirmMost):]}
}

// facts reads what card n is drawn from: the database, and the decisions its run put to the owner (kept on the card's
// note, so they stay after the run).
func (p *Progress) facts(ctx context.Context, n *cardNote) cardFacts {
	f := cardFacts{whole: true, decisions: map[string][]decisionRow{}}
	st := p.store()
	if st == nil {
		return f
	}
	var err error
	if f.tasks, err = withTimeout(ctx, func(ctx context.Context) ([]db.ProgressTask, error) { return st.ProgressTasks(ctx, tasksRead) }); err != nil {
		p.host.Logf("assistant: owner words progress: card: tasks: %v", err)
		f.whole = false
	}
	if len(f.tasks) > 0 {
		all := make(map[string]bool, len(f.tasks))
		for _, t := range f.tasks {
			all[t.ID] = true
		}
		type taskState struct {
			views   map[string]assistantwire.TodoSummary
			running *assistantwire.ConversationTrayEntry
		}
		state, err := withTimeout(ctx, func(ctx context.Context) (taskState, error) {
			views, running, err := p.host.TaskViews(ctx, all)
			return taskState{views: views, running: running}, err
		})
		if err != nil {
			p.host.Logf("assistant: owner words progress: card: the tasks' views: %v", err)
			f.whole = false
		}
		f.stands = stands(f.tasks, state.views, state.running)
	}
	var ids []string
	for _, t := range f.tasks {
		if !t.LastAt.IsZero() && time.Since(t.LastAt) <= linesSince {
			ids = append(ids, t.ID)
		}
	}
	if f.lines, err = withTimeout(ctx, func(ctx context.Context) ([]db.ProgressLine, error) {
		return st.ProgressLines(ctx, ids, time.Now().Add(-linesSince), linesPerTask)
	}); err != nil {
		p.host.Logf("assistant: owner words progress: card: lines: %v", err)
		f.whole = false
	}
	if f.confirm, err = p.confirmations(ctx, st); err != nil {
		p.host.Logf("assistant: owner words progress: card: confirmations: %v", err)
		f.whole = false
	}
	for _, d := range n.Decisions {
		f.decisions[d.Task] = append(f.decisions[d.Task], decisionRow{question: d.Question, options: strings.Join(d.Options, " / "),
			machine: d.Machine, conversation: d.Conversation})
	}
	f.sort = p.loadState(ctx).Sort
	for _, e := range n.Record {
		if time.Since(e.At) <= sortKeep {
			f.record = append(f.record, e)
		}
	}
	return f
}

// view is card n of r (nil: a run that is over, whose status line n keeps) as stored now, with the rows the owner settled
// on it and whether it still needs their look; what its form offers, its status line, and whether every read held. It
// keeps the card's counted rows on n (Rows).
func (p *Progress) view(ctx context.Context, r *run, n *cardNote) (wire.View, map[string]offer, string, bool) {
	l := p.host.Lang(ctx)
	f := p.facts(ctx, n)
	b := builder{l: l, loc: p.host.Location(ctx), settled: n.Settled, offered: map[string]offer{}, pages: map[string]wire.View{}}
	status := n.Status
	if r != nil {
		status = b.statusOf(r)
	}
	if status != "" {
		b.sections = append(b.sections, wire.Section{Key: "status", Items: []wire.Component{{Type: "text", Text: status, Style: "caption"}}})
		b.fallback = append(b.fallback, status)
	}
	b.decide(f)
	b.unanswered(f)
	b.state(f, sectionDone, lookDone)
	b.working(f)
	b.confirm(f)
	n.Rows = b.rows
	head := cmpOr(n.Title, tr(l, "progress_title_asked"))
	if r != nil && !r.asked {
		head = tr(l, "progress_title_away")
	}
	if r != nil {
		n.Title = head
	}
	v := wire.View{Title: head, Sections: b.sections, Counts: b.counts, EntryCount: min(b.entry, 999), NeedsLook: fresh(b.rows, n.Looked)}
	if len(b.pages) > 0 {
		v.Pages = b.pages
	}
	return withFallback(v, strings.Join(append([]string{head}, b.fallback...), "\n")), b.offered, status, f.whole
}

// builder draws a card section by section: its first page's sections, its pages, its fallback lines and what its form
// offers.
type builder struct {
	l        i18n.Lang
	loc      *time.Location
	actions  int
	settled  map[string]settled
	sections []wire.Section
	pages    map[string]wire.View
	fallback []string
	offered  map[string]offer
	counts   []wire.ViewCount
	entry    int      // what waits for the owner's own hand: the card's entry_count (#25535)
	rows     []string // the counted rows, by key (mark)
}

// statusOf is the line that says where r stands.
func (b *builder) statusOf(r *run) string {
	tasks, waiting := r.counts()
	r.mu.Lock()
	ended, failed := r.ended, r.failed
	r.mu.Unlock()
	if !ended {
		if tasks > 0 {
			return tr(b.l, "progress_reading", i18n.Args{"count": tasks})
		}
		return tr(b.l, "progress_getting")
	}
	text := tr(b.l, "progress_updated", i18n.Args{"time": time.Now().In(b.loc).Format("15:04")})
	switch {
	case failed:
		text = tr(b.l, "progress_failed")
	case tasks == 0:
		text = tr(b.l, "progress_nothing_new")
	}
	if waiting > 0 {
		text += " · " + tr(b.l, "progress_not_read", i18n.Args{"count": waiting})
	}
	return text
}

// row is one row of a section, opening open ("" for nothing).
func (b *builder) row(title, subtitle, open string) wire.Component {
	c := wire.Component{Type: "row", Title: textfmt.Cut(oneLine(title), rowText), Subtitle: textfmt.Cut(oneLine(subtitle), rowText*2)}
	if open != "" {
		c.Action = &wire.Action{ID: b.action(), Open: open}
	}
	return c
}

// action is a new action id: ids are unique across every page of a card.
func (b *builder) action() string {
	b.actions++
	return fmt.Sprintf("a%d", b.actions)
}

// again is rows for another page: the same rows with actions of their own.
func (b *builder) again(rows []wire.Component) []wire.Component {
	out := slices.Clone(rows)
	for i := range out {
		if a := out[i].Action; a != nil {
			c := *a
			c.ID = b.action()
			out[i].Action = &c
		}
	}
	return out
}

// look is how a section of the card is drawn and counted (#23000): its title, its icon in its named color (the same color
// as its count), its page of more rows, its count's short label ("" for a section the card does not count), and whether
// its count is part of the card's entry_count, what only this card lists for the owner's own hand (#25535).
type look struct {
	title, icon, color, page, count string
	entry                           bool
}

// The card's sections, in the order drawn: blue is the owner's call (Needs you is blue on every client), orange what got
// no answer, green what is done, gray what is under way, purple what waits to be sorted. In progress is not in
// View.counts: it asks nothing of the owner, and its rows follow the main chat tray's running entry (#23240, #25810 D6).
var (
	lookDecide     = look{title: "progress_section_decide", icon: "bell", color: "blue", page: "more_decide", count: "progress_count_decide"}
	lookUnanswered = look{title: "progress_section_unanswered", icon: "chat", color: "orange", page: "more_unanswered", count: "progress_count_unanswered", entry: true}
	lookDone       = look{title: "progress_section_done", icon: "check", color: "green", page: "more_done", count: "progress_count_done"}
	lookWorking    = look{title: "progress_section_working", icon: "clock", color: "gray", page: "more_working"}
	lookConfirm    = look{title: "progress_section_confirm", icon: "tag", color: "purple", count: "progress_count_confirm", entry: true}
)

// section is a section of the card in its look, its icon and title before items.
func (b *builder) section(key string, lk look, items []wire.Component) wire.Section {
	return wire.Section{Key: key, Title: tr(b.l, lk.title), Icon: lk.icon, IconColor: lk.color, Items: items}
}

// count counts n of a section in its look, in the order the sections are drawn; a section it does not count, or with
// nothing to count, adds none.
func (b *builder) count(lk look, n int) {
	if lk.count != "" && n > 0 {
		b.counts = append(b.counts, wire.ViewCount{Label: tr(b.l, lk.count), Count: n, Color: lk.color})
		if lk.entry {
			b.entry += n
		}
	}
}

// mark keeps the keys of rows the card counts in section key: what a row says and opens, so a row that changed is
// another row.
func (b *builder) mark(key string, rows []wire.Component) {
	for _, r := range rows {
		open := ""
		if r.Action != nil {
			open = r.Action.Open
		}
		sum := sha256.Sum256([]byte(key + "\x00" + r.Title + "\x00" + r.Subtitle + "\x00" + open))
		b.rows = append(b.rows, hex.EncodeToString(sum[:8]))
	}
}

// fresh: the card counts a row that was not on it when an app last opened it (looked), so it still needs the owner's
// look (#23246); with no counted row left there is nothing for them.
func fresh(rows, looked []string) bool {
	return slices.ContainsFunc(rows, func(r string) bool { return !slices.Contains(looked, r) })
}

// add adds a section of rows, n of them counted: the first rowsMost on the first page, all on a page of their own when
// there are more.
func (b *builder) add(key string, lk look, rows []wire.Component, n int) {
	if len(rows) == 0 {
		return
	}
	head, page := tr(b.l, lk.title), lk.page
	b.fallback = append(b.fallback, head+": "+fmt.Sprint(n))
	b.count(lk, n)
	if lk.count != "" {
		b.mark(key, rows)
	}
	s := b.section(key, lk, slices.Clone(rows[:min(len(rows), rowsMost)]))
	if len(rows) > rowsMost {
		b.pages[page] = wire.View{Title: head, Sections: []wire.Section{{Items: b.again(rows[:min(len(rows), pageRowsMost)])}}}
		s.Items = append(s.Items, wire.Component{Type: "row", Title: tr(b.l, "progress_more", i18n.Args{"count": len(rows) - rowsMost}),
			Action: &wire.Action{ID: b.action(), Push: &wire.Push{Page: page, Title: head}}})
	}
	b.sections = append(b.sections, s)
}

// taskTitle is task id's title among f's tasks (its id when gone).
func (f cardFacts) taskTitle(id string) string {
	for _, t := range f.tasks {
		if t.ID == id {
			return t.Title
		}
	}
	return id
}

// decide is "Waiting for your decision": the tasks whose to-do view says they need the owner (stands), counted by task
// as the To-dos list counts Needs you. On them, the run's decisions (the question itself, its options under it) and the
// owner's lines an Agent waits on them for; a task neither speaks for is a row of its own, under the run's word on it.
// A decision or line on a task that no longer needs the owner is handled: it leaves the card.
func (b *builder) decide(f cardFacts) {
	var rows []wire.Component
	told, tasks := map[string]bool{}, 0
	for _, t := range f.tasks {
		if f.stands[t.ID] != sectionDecide {
			continue
		}
		tasks++
		for _, d := range f.decisions[t.ID] {
			rows = append(rows, b.row(d.question, tr(b.l, "progress_options", i18n.Args{"options": d.options}),
				sessionLink(d.machine, d.conversation)))
			told[t.ID] = true
		}
	}
	for _, line := range f.lines {
		if line.Response.Kind == db.ResponseWaitingOnYou && f.stands[line.TaskID] == sectionDecide {
			rows = append(rows, b.row(f.taskTitle(line.TaskID), line.Response.Summary, sessionLink(line.MachineID, line.SessionID)))
			told[line.TaskID] = true
		}
	}
	for _, t := range f.tasks {
		if f.stands[t.ID] == sectionDecide && !told[t.ID] {
			rows = append(rows, b.row(t.Title, cmpOr(t.ProgressOn, t.ProgressSummary), taskLink(t.ID)))
		}
	}
	b.add(sectionDecide, lookDecide, rows, tasks)
}

// unanswered is "Your messages with no answer": lines whose response says nothing came of them.
func (b *builder) unanswered(f cardFacts) {
	var rows []wire.Component
	for _, line := range f.lines {
		if line.Response.Kind == db.ResponseNoAnswer {
			rows = append(rows, b.row("“"+line.Text+"”", f.taskTitle(line.TaskID)+" · "+line.Response.Summary,
				sessionLink(line.MachineID, line.SessionID)))
		}
	}
	b.add("unanswered", lookUnanswered, rows, len(rows))
}

// state is a section of the tasks their to-do views put there (stands), a row each under the run's word on it.
func (b *builder) state(f cardFacts, section string, lk look) {
	var rows []wire.Component
	for _, t := range f.tasks {
		if f.stands[t.ID] == section {
			rows = append(rows, b.row(t.Title, t.ProgressSummary, taskLink(t.ID)))
		}
	}
	b.add(section, lk, rows, len(rows))
}

// working is "In progress": the task groups counted in the main chat tray's running entry (or Working/Waiting views
// before the first tray round), one line each under the run's word on it; one the run found stuck says what on under a
// Stuck badge in the caution tone (the run's word, which never moves a task between sections).
func (b *builder) working(f cardFacts) {
	var rows []wire.Component
	for _, t := range f.tasks {
		if f.stands[t.ID] != sectionWorking {
			continue
		}
		if t.ProgressState != db.ProgressStuck {
			rows = append(rows, b.row(t.Title, t.ProgressSummary, taskLink(t.ID)))
			continue
		}
		r := b.row(t.Title, t.ProgressOn, taskLink(t.ID))
		r.Badge = &wire.Badge{Text: tr(b.l, "progress_stuck"), Tone: "caution"}
		rows = append(rows, r)
	}
	b.add(sectionWorking, lookWorking, rows, len(rows))
}

// confirm is "New tasks and unsure sorting": the sort button for the items no sort asked the owner about (or, while the
// main chat sorts them, a line that says so), a row each on the first page (a new task's is its title under a New task
// badge; one a sort asked the owner about says so and opens the chat), the row of what sorts settled with its record
// and Undo, and the confirm page with a field each and Apply. A row the owner settled with the form stays, saying how,
// with no field; the count is of every item still to sort, not only the ones the page offers.
func (b *builder) confirm(f cardFacts) {
	var rows, fields []wire.Component
	asked, chat := f.asked()
	total, free := 0, 0 // every item still to sort, and those not waiting for the owner's answer to a sort's question
	count := func(name string) {
		if _, ok := b.settled[name]; !ok {
			total++
			if !asked[name] {
				free++
			}
		}
	}
	for _, t := range f.confirm.tasks {
		count(fieldTask + t.ID)
	}
	for _, x := range f.confirm.suggestions {
		count(fieldSuggest + strconv.FormatInt(x.line.ID, 10))
	}
	for _, l := range f.confirm.lines {
		count(fieldLine + strconv.FormatInt(l.ID, 10))
	}
	o := f.confirm.offered()
	for _, t := range o.tasks {
		name := fieldTask + t.ID
		if _, ok := b.settled[name]; ok {
			continue
		}
		title, open := tr(b.l, "progress_new_task", i18n.Args{"title": t.Title}), taskLink(t.ID)
		r := b.row(t.Title, "", open)
		if asked[name] {
			r = b.row(t.Title, tr(b.l, "sort_asked"), chat)
		}
		r.Badge = &wire.Badge{Text: tr(b.l, "progress_new_task_badge"), Color: lookConfirm.color}
		rows = append(rows, r)
		fields = append(fields, wire.Component{Type: "field", Kind: "choice", Name: name, Label: textfmt.Cut(oneLine(t.Title), rowText),
			Value: valueKeep, Choices: []wire.Choice{{Value: valueKeep, Title: tr(b.l, "progress_keep")}, {Value: valueNotTask, Title: tr(b.l, "progress_not_task")}}})
		b.offered[name] = offer{Title: title, Open: open, Values: []string{valueKeep, valueNotTask}}
	}
	for _, x := range o.suggestions { // a task only once the owner adds it (#25296)
		name := fieldSuggest + strconv.FormatInt(x.line.ID, 10)
		if _, ok := b.settled[name]; ok {
			continue
		}
		link := sessionLink(x.line.MachineID, x.line.SessionID)
		r := b.row(x.title, tr(b.l, "progress_suggested_line", i18n.Args{"count": len(x.lines)}), link)
		if asked[name] {
			r = b.row(x.title, tr(b.l, "sort_asked"), chat)
		}
		r.Badge = &wire.Badge{Text: tr(b.l, "progress_suggested_badge"), Color: lookConfirm.color}
		rows = append(rows, r)
		fields = append(fields, wire.Component{Type: "field", Kind: "choice", Name: name, Label: textfmt.Cut(oneLine(x.title), rowText),
			Value: valueSkip, Choices: []wire.Choice{{Value: valueSkip, Title: tr(b.l, "progress_leave")},
				{Value: valueAdd, Title: tr(b.l, "progress_add_task")}, {Value: valueNotTask, Title: tr(b.l, "progress_not_task")}}})
		b.offered[name] = offer{Title: x.title, Open: link, Values: []string{valueSkip, valueAdd, valueNotTask}}
	}
	open := f.openTasks()
	for _, line := range o.lines {
		name := fieldLine + fmt.Sprint(line.ID)
		if _, ok := b.settled[name]; ok {
			continue
		}
		words, link := "“"+line.Text+"”", sessionLink(line.MachineID, line.SessionID)
		r := b.row(words, tr(b.l, "progress_unsure_line"), link)
		if asked[name] {
			r = b.row(words, tr(b.l, "sort_asked"), chat)
		}
		rows = append(rows, r)
		choices := []wire.Choice{{Value: valueSkip, Title: tr(b.l, "progress_leave")}, {Value: valueNotTask, Title: tr(b.l, "progress_not_task")},
			{Value: valueNew, Title: tr(b.l, "progress_a_new_task")}}
		allowed := []string{valueSkip, valueNotTask, valueNew}
		for _, t := range open {
			choices = append(choices, wire.Choice{Value: valueTask + t.ID, Title: textfmt.Cut(oneLine(t.Title), optionText)})
			allowed = append(allowed, valueTask+t.ID)
		}
		fields = append(fields, wire.Component{Type: "field", Kind: "choice", Name: name, Label: textfmt.Cut(oneLine(words), rowText),
			Value: valueSkip, Choices: choices})
		b.offered[name] = offer{Title: words, Open: link, Values: allowed}
	}
	for _, name := range slices.Sorted(maps.Keys(b.settled)) {
		x := b.settled[name]
		rows = append(rows, b.row(x.Title, x.Done, x.Open))
	}
	sorting := f.sort.active(time.Now())
	if len(rows) == 0 && !sorting && len(f.record) == 0 {
		return
	}
	head := tr(b.l, lookConfirm.title)
	var items []wire.Component
	switch {
	case sorting:
		text := tr(b.l, "sort_working", i18n.Args{"count": f.sort.Count})
		items = append(items, wire.Component{Type: "loading", Title: text})
		b.fallback = append(b.fallback, text)
	case free > 0:
		n := i18n.Args{"count": min(free, sortMost)}
		items = append(items, wire.Component{Type: "button", Title: tr(b.l, "sort_button", n),
			Action: &wire.Action{ID: sortAction, Reply: tr(b.l, "sort_reply", n)}})
	}
	items = append(items, rows[:min(len(rows), rowsMost*2)]...)
	if len(f.record) > 0 {
		items = append(items, b.record(f.record, chat))
	}
	s := b.section("confirm", lookConfirm, items)
	b.fallback = append(b.fallback, head+": "+fmt.Sprint(total))
	b.count(lookConfirm, total)
	b.mark("confirm", rows[:len(fields)])
	if len(fields) > 0 && !sorting {
		s.Items = append(s.Items, wire.Component{Type: "button", Title: tr(b.l, "progress_review"),
			Action: &wire.Action{ID: b.action(), Push: &wire.Push{Page: confirmPage, Title: tr(b.l, "progress_confirm_title")}}})
		page := []wire.Component{{Type: "text", Text: tr(b.l, "progress_confirm_help"), Style: "caption"}}
		page = append(page, fields...)
		page = append(page, wire.Component{Type: "button", Title: tr(b.l, "progress_apply"),
			Action: &wire.Action{ID: applyAction, Reply: tr(b.l, "progress_applied"), Submit: true}})
		b.pages[confirmPage] = wire.View{Title: tr(b.l, "progress_confirm_title"), Sections: []wire.Section{{Items: page}}}
	}
	b.sections = append(b.sections, s)
}

// asked are the rows the latest sort asked the owner about and has not settled, by field name, and the conversation
// it went to ("" for none).
func (f cardFacts) asked() (map[string]bool, string) {
	out := map[string]bool{}
	if f.sort == nil {
		return out, ""
	}
	for _, it := range f.sort.Items {
		if it.Asked && it.Done == "" {
			out[it.field()] = true
		}
	}
	return out, sessionLink(f.sort.Machine, f.sort.Conversation)
}

// What a record entry did, in the owner's words, and what its count says on the record's row, by its do.
var (
	sortDid    = map[string]string{"attach": "sort_did_attach", "not_task": "sort_did_not_task", "keep": "sort_did_keep", "create": "sort_did_create", "close": "sort_did_close"}
	sortCounts = []struct{ key, do, also string }{{"sort_count_created", "create", ""}, {"sort_count_attached", "attach", ""},
		{"sort_count_not_task", "not_task", "close"}, {"sort_count_kept", "keep", ""}}
)

// record is the row of what sorts settled on this card (its counts under it), which opens their record: each entry,
// newest first, saying what became of it, whether on the owner's answer, and why, with Undo in its menu (asked first for
// a task created, which Undo closes). chat is the conversation the latest sort went to.
func (b *builder) record(record []sortEntry, chat string) wire.Component {
	n := map[string]int{}
	for _, e := range record {
		n[e.Do]++
	}
	var parts []string
	for _, c := range sortCounts {
		if k := n[c.do] + n[c.also]; k > 0 {
			parts = append(parts, tr(b.l, c.key, i18n.Args{"count": k}))
		}
	}
	title := tr(b.l, "sort_record_title")
	page := []wire.Component{{Type: "text", Text: tr(b.l, "sort_record_help"), Style: "caption"}}
	for i := len(record) - 1; i >= 0; i-- {
		e := record[i]
		said := []string{tr(b.l, sortDid[e.Do], i18n.Args{"task": textfmt.Cut(oneLine(e.TaskTitle), optionText)})}
		if e.Owner {
			said = append(said, tr(b.l, "sort_by_owner"))
		}
		open := chat
		if e.Task != "" {
			open = taskLink(e.Task)
		}
		r := b.row(e.Title, strings.Join(append(said, e.Why), " · "), open)
		undo := wire.Action{ID: undoPrefix + e.ID, Reply: tr(b.l, "sort_undo_reply", i18n.Args{"title": textfmt.Cut(oneLine(e.Title), optionText)})}
		if e.Do == "create" {
			undo.Confirm = tr(b.l, "sort_undo_confirm")
		}
		r.Actions = []wire.RowAction{{Title: tr(b.l, "sort_undo"), Action: undo}}
		page = append(page, r)
	}
	b.pages[recordPage] = wire.View{Title: title, Sections: []wire.Section{{Items: page}}}
	return wire.Component{Type: "row", Title: tr(b.l, "sort_record_row", i18n.Args{"count": len(record)}), Subtitle: strings.Join(parts, " · "),
		Action: &wire.Action{ID: b.action(), Push: &wire.Push{Page: recordPage, Title: title}}}
}

// openTasks are the open tasks an unsure line may go to: the most recently updated, at most choicesMost.
func (f cardFacts) openTasks() []db.ProgressTask {
	return f.tasks[:min(len(f.tasks), choicesMost)]
}

// sessionLink opens a session in the app; taskLink a task.
func sessionLink(machine, session string) string {
	if machine == "" || session == "" {
		return ""
	}
	return "persona://session/" + url.PathEscape(machine) + "/" + url.PathEscape(session)
}

func taskLink(id string) string { return "persona://task/" + url.PathEscape(id) }

// oneLine is text on one line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
