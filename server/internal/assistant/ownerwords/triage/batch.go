package triage

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage/sorting/sortingadapt"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// taskOffer is the most tasks a batch offers (the most recently updated of those open while its lines were
	// written: 45 to 70 on a hub with a few weeks of work, #24292), latestPerTask how many of each one's latest lines it
	// shows, correctionsShown how many of the owner's corrections.
	taskOffer        = 80
	latestPerTask    = 3
	correctionsShown = 10
	// turnsBefore is how many turns before a line the model is shown; replyItems how many of the assistant's last items
	// of its reply, before the owner's next message (db.SearchTurnReply).
	turnsBefore = 1
	// laterExchanges is how many more of the owner's messages, each with the assistant's last reply, the model is
	// shown after a line's reply (db.SearchLaterTurns, #25154).
	laterExchanges = 2
	replyItems     = 2
	// hintSince is how far back a session's lines count for its hint.
	hintSince = 24 * time.Hour
	// How much of each text the model is shown, in characters.
	textMax    = 1500
	turnMax    = 300
	replyMax   = 800 // an item of the assistant's reply: its answer, which a line is judged done by (#24292)
	notesMax   = 300
	latestMax  = 200
	exampleMax = 300
	modelMax   = 200 // owner_utterances' triage_model
	// maxTokens is the room for one batch's answer (asked again with twice the room and thinking off once when it is
	// cut off).
	maxTokens = 4096
	// inputMax is the most bytes of input one call is sent (#28875): the lines a batch would show over it are sorted
	// in halves. A Persona conversation's lines bring the turns around them, and on a day of long replies 20 of them
	// with the 80 tasks came to 250 KB; a provider may cut a long message without an error (the Antigravity CLI keeps
	// about its first 192 KB), and the model then never sees the tasks after the cut.
	inputMax = 160 << 10
	// The ids a batch gives its lines, lanes and tasks: "m" and the line's id, "s" and a number, "t" and a number. A
	// task's own id is 20 characters of hex the model miscopied (#24292); a short one it writes back as given.
	lineIDPrefix      = "m"
	laneIDPrefix      = "s"
	taskIDPrefix      = "t"
	directionIDPrefix = "d"
)

// The evidence rules of owner_utterances a batch tells apart (modapi.OwnerUtteranceRule).
const (
	ruleChatSearch = string(modapi.OwnerUtteranceRuleChatSearch)
	ruleOwnerInput = string(modapi.OwnerUtteranceRuleOwnerInput)
)

// ground is what a batch reads and writes: the manager's database (liveGround), or the dry run's copy of it.
type ground interface {
	// openTasks are the tasks open while lines written from from to to were (db.TriageTasks): the taskOffer most
	// recently updated, or with direction set, that direction's directionOffer (#29256).
	openTasks(ctx context.Context, from, to time.Time, direction string) ([]db.TriageTask, error)
	// directions are which direction each filed session is under, and the directions' names (#29256).
	directions(ctx context.Context) (directionBook, error)
	latest(ctx context.Context, tasks []string) ([]db.TaskWordsLine, error)
	hints(ctx context.Context, since time.Time) ([]db.SessionTaskWords, error)
	corrections(ctx context.Context) ([]db.OwnerUtteranceRow, error)
	around(ctx context.Context, machine, session, item string) (before, after []db.SearchItemRow, err error)
	// later is how the conversation went on after the line's reply (db.SearchLaterTurns, #25154).
	later(ctx context.Context, machine, session, item string) ([]db.SearchItemRow, error)
	sorted(ctx context.Context, s db.OwnerUtteranceSorting) error
	// standing keeps that the line r, already sorted, is the owner's standing instruction for a direction (#29466).
	standing(ctx context.Context, r db.OwnerUtteranceRow, s standing)
	// suggestions are the lines that suggest a new task the owner has not settled yet (triage suggest:<title>).
	suggestions(ctx context.Context) ([]db.OwnerUtteranceRow, error)
	logf(format string, args ...any)
}

// judge is the model a batch asks, the language its reasons and titles are written in, for a dry run or a window run
// where the calls and what they spent are counted (nil: not counted), and for a window run how many more tasks it may
// open (nil: no limit).
type judge struct {
	model *ai.Client
	lang  i18n.Lang
	spent *spending
	limit *newLimit
}

// newLimit is how many more tasks a window run may open (left), and whether a batch stopped at a line that would have
// opened one more (reached).
type newLimit struct {
	left    int
	reached bool
}

// spending is how many model calls a dry run made, what they spent, and on how many the upstream refused the answer's
// schema (ai.Reply.Unstructured: the answer then followed the prompt alone).
type spending struct {
	calls        int
	usage        ai.Usage
	unstructured int
}

// sortBatch sorts lines with one call to j's model and writes what each became through g. A failed call (no answer)
// leaves every line pending and is the error, with report.Left the lines it left so; an answer that does not hold for
// a line makes it not sure. Lines whose input would be over inputMax are sorted in halves instead (splitBatch).
func sortBatch(ctx context.Context, g ground, j judge, lines []db.OwnerUtteranceRow) (report modapi.OwnerUtteranceTriageReport, err error) {
	defer func() {
		if err != nil && report.Left == 0 {
			report.Left = len(lines)
		}
	}()
	b, err := newBatch(ctx, g, lines)
	if err != nil {
		return report, err
	}
	system := prompts.RenderJSONOnly(prompts.RenderOwnerWordsTriage(prompts.OwnerWordsTriage{Language: languageName(j.lang)}))
	var user bytes.Buffer
	enc := json.NewEncoder(&user)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(b.in); err != nil {
		return report, err
	}
	if user.Len() > inputMax && len(lines) > 1 {
		return splitBatch(ctx, g, j, lines)
	}
	answer, model, err := ask(ctx, j, system, strings.TrimSuffix(user.String(), "\n"), answerSchema(b.in))
	if err != nil {
		return report, err
	}
	sorted, err := b.offer.Sort(rowsOf(answer, b.in.Lines))
	if err != nil {
		return report, err
	}
	b.standing = b.standingOf(answer)
	if k, ok := g.(answerKeeper); ok {
		raw := rawRows(answer)
		for _, rec := range sorted {
			if l, ok := b.lines[rec.Line]; ok && rec.Doubt != "" && rec.Doubt != "model" {
				k.keepAnswer(l.ID, rec.Doubt, raw.of(rec.Line))
			}
		}
	}
	b.write(ctx, g, j, sorted, textfmt.Cut(cmp.Or(model, j.model.Config().Model, "unknown"), modelMax), &report)
	return report, nil
}

// splitBatch sorts lines whose input is over inputMax in two halves, the earlier lines first, each by sortBatch (so
// each half is split again while it is over): every line keeps its whole context and every task stays in view. A half
// whose call fails ends it, the lines of that half and of the half after it left pending (report.Left).
func splitBatch(ctx context.Context, g ground, j judge, lines []db.OwnerUtteranceRow) (modapi.OwnerUtteranceTriageReport, error) {
	var report modapi.OwnerUtteranceTriageReport
	ordered := slices.Clone(lines)
	slices.SortFunc(ordered, func(a, c db.OwnerUtteranceRow) int { return cmp.Or(a.At.Compare(c.At), cmp.Compare(a.ID, c.ID)) })
	half := len(ordered) / 2
	for i, part := range [][]db.OwnerUtteranceRow{ordered[:half], ordered[half:]} {
		got, err := sortBatch(ctx, g, j, part)
		add(&report, got)
		if err != nil {
			report.Left = got.Left
			if i == 0 {
				report.Left += len(ordered) - half
			}
			return report, err
		}
	}
	return report, nil
}

// batch is one batch: what the model is shown, what it may name, and the lines and lanes by the ids it is shown.
type batch struct {
	in     prompts.OwnerWordsTriageInput
	offer  *sortingadapt.Batch
	lines  map[string]db.OwnerUtteranceRow // by the id the model is shown
	lanes  map[string][2]string            // lane id → machine, session
	laneOf map[string]string               // machine \x00 session → lane id
	tasks  map[string]string               // the id the model is shown → the task's own
	taskOf map[string]string               // the task's own id → the id the model is shown
	// directions are the directions offered by the id the model is shown, standing what the answer took for a standing
	// instruction, by the line's id as shown (#29466).
	directions map[string]standing
	standing   map[string][]standing
}

// standing is a line's standing instruction for a direction (#29466): the direction's id and name, and why the model
// took the line for one.
type standing struct {
	Direction, Name, Reason string
}

// newBatch reads what the model is shown about lines: the lines oldest first with their place, the turns around a
// Persona conversation's line, their lane, their session's hint and the direction it is filed under; the open tasks
// with their latest lines, sessions and direction, and each line's direction's own besides (#29256); the projects;
// and the owner's latest corrections.
func newBatch(ctx context.Context, g ground, lines []db.OwnerUtteranceRow) (*batch, error) {
	b := &batch{offer: &sortingadapt.Batch{}, lines: map[string]db.OwnerUtteranceRow{}, lanes: map[string][2]string{},
		laneOf: map[string]string{}, tasks: map[string]string{}, taskOf: map[string]string{}, directions: map[string]standing{}}
	b.in.Lines, b.in.Tasks, b.in.Projects, b.in.Lanes, b.in.Corrections =
		[]prompts.OwnerWordsTriageLine{}, []prompts.OwnerWordsTriageTask{}, []string{}, []prompts.OwnerWordsTriageLane{},
		[]prompts.OwnerWordsTriageCorrection{}
	from, to := lines[0].At, lines[0].At
	for _, l := range lines {
		from, to = minTime(from, l.At), maxTime(to, l.At)
	}
	b.in.SortedAt = clock().UTC().Format(time.RFC3339)
	ordered := slices.Clone(lines)
	slices.SortFunc(ordered, func(a, c db.OwnerUtteranceRow) int { return cmp.Or(a.At.Compare(c.At), cmp.Compare(a.ID, c.ID)) })
	book, err := g.directions(ctx)
	if err != nil { // only a hint: the batch is sorted without it
		g.logf("assistant: owner words triage: the directions: %v", err)
	}
	var directions []string // the lines' directions, in the order of the lines
	for _, r := range ordered {
		if d := book.of(r.MachineID, r.SessionID); d != "" && !slices.Contains(directions, d) {
			directions = append(directions, d)
		}
	}
	tasks, err := g.openTasks(ctx, from, to, "")
	if err != nil {
		return nil, err
	}
	offered := map[string]bool{}
	for _, t := range tasks {
		offered[t.ID] = true
	}
	for _, d := range directions {
		more, err := g.openTasks(ctx, from, to, d)
		if err != nil {
			return nil, err
		}
		for _, t := range more {
			if !offered[t.ID] {
				offered[t.ID] = true
				tasks = append(tasks, t)
			}
		}
	}
	ids := make([]string, len(tasks))
	titles := map[string]string{}
	for i, t := range tasks {
		ids[i], titles[t.ID] = t.ID, t.Title
	}
	latest, err := g.latest(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, t := range tasks {
		short := taskIDPrefix + strconv.Itoa(i+1)
		b.tasks[short], b.taskOf[t.ID] = t.ID, short
		task := prompts.OwnerWordsTriageTask{ID: short, Title: textfmt.OneLine(t.Title),
			Notes: textfmt.Clip(strings.TrimSpace(t.Notes), notesMax), Project: t.Project, Direction: book.names[t.DirectionID],
			Created: day(t.CreatedAt), Done: day(t.Finished)}
		for _, l := range latest {
			if l.TaskID == t.ID {
				task.Latest = append(task.Latest, textfmt.Clip(textfmt.OneLine(l.Text), latestMax))
			}
		}
		for _, s := range t.Sessions {
			task.Sessions = append(task.Sessions, prompts.OwnerWordsTriageSession{Title: textfmt.OneLine(s.Title), Directory: s.Dir})
		}
		b.in.Tasks = append(b.in.Tasks, task)
		b.offer.Task(short)
		if t.Project != "" && !slices.Contains(b.in.Projects, t.Project) {
			b.in.Projects = append(b.in.Projects, t.Project)
		}
	}
	// The tasks suggested and not settled yet: a line about the same matter joins one instead of suggesting it again.
	suggested, err := g.suggestions(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range suggested {
		title, ok := strings.CutPrefix(r.Triage, storedSuggest)
		if !ok {
			continue
		}
		short := taskIDPrefix + strconv.Itoa(len(b.in.Tasks)+1)
		b.tasks[short] = storedSuggest + strconv.FormatInt(r.ID, 10)
		b.in.Tasks = append(b.in.Tasks, prompts.OwnerWordsTriageTask{ID: short, Title: textfmt.OneLine(title), Suggested: true,
			Latest: []string{textfmt.Clip(textfmt.OneLine(r.Text), latestMax)}})
		b.offer.Task(short)
	}
	slices.Sort(b.in.Projects)
	for _, p := range b.in.Projects {
		b.offer.Project(p)
	}
	for i, d := range book.led { // the directions a standing instruction may name (#29466)
		short := directionIDPrefix + strconv.Itoa(i+1)
		b.directions[short] = standing{Direction: d, Name: book.names[d]}
		b.in.Directions = append(b.in.Directions, prompts.OwnerWordsTriageDirection{ID: short, Name: book.names[d], Project: book.projects[d]})
	}
	hints, err := g.hints(ctx, time.Now().Add(-hintSince))
	if err != nil {
		return nil, err
	}
	for _, r := range ordered {
		line := b.line(ctx, g, r, hints, titles)
		line.Direction = book.names[book.of(r.MachineID, r.SessionID)]
		b.in.Lines = append(b.in.Lines, line)
		b.offer.Line(line.ID)
	}
	corrections, err := g.corrections(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range corrections {
		kind, task := verdictOf(c.Corrected)
		was, _ := verdictOf(c.Triage)
		b.in.Corrections = append(b.in.Corrections, prompts.OwnerWordsTriageCorrection{
			Text: textfmt.Clip(textfmt.OneLine(c.Text), exampleMax), Was: cmp.Or(was, "pending"), Now: kind, Title: titles[task]})
	}
	return b, nil
}

// line is the line r as the model is shown it, its lane added to the batch's.
func (b *batch) line(ctx context.Context, g ground, r db.OwnerUtteranceRow, hints []db.SessionTaskWords, titles map[string]string) prompts.OwnerWordsTriageLine {
	id := lineIDPrefix + strconv.FormatInt(r.ID, 10)
	b.lines[id] = r
	line := prompts.OwnerWordsTriageLine{ID: id, At: r.At.UTC().Format(time.RFC3339), Channel: r.Channel,
		Tab: r.TabTitle, Directory: r.Directory, Conversation: r.ConversationTitle, Text: textfmt.Clip(r.Text, textMax)}
	rule := evidenceRule(r.Evidence)
	if r.Channel == db.UtteranceChannelTerminal && strings.TrimSpace(r.Reply) != "" {
		// What the Agent said right before a terminal line, its end: what a short answer such as "ok" answers (#29254).
		line.Before = []prompts.OwnerWordsTriageTurn{{Role: "assistant", Text: textfmt.TailClip(textfmt.OneLine(r.Reply), replyMax)}}
	}
	if rule == ruleChatSearch {
		before, after, err := g.around(ctx, r.MachineID, r.SessionID, r.ItemID)
		if err != nil {
			g.logf("assistant: owner words triage: turns around a line on %s: %v", r.MachineID, err)
		}
		line.Before, line.After = turns(before, false), turns(after, true)
		if len(after) > 0 && after[len(after)-1].Role == "user" { // the owner wrote on: how it went from there
			later, err := g.later(ctx, r.MachineID, r.SessionID, r.ItemID)
			if err != nil {
				g.logf("assistant: owner words triage: later turns of a line on %s: %v", r.MachineID, err)
			}
			line.Later = turns(later, true)
		}
	}
	if r.Channel == db.UtteranceChannelTerminal || rule == ruleOwnerInput {
		key := r.MachineID + "\x00" + r.SessionID
		lane, ok := b.laneOf[key]
		if !ok {
			lane = laneIDPrefix + strconv.Itoa(len(b.in.Lanes)+1)
			b.laneOf[key], b.lanes[lane] = lane, [2]string{r.MachineID, r.SessionID}
			b.in.Lanes = append(b.in.Lanes, prompts.OwnerWordsTriageLane{ID: lane, Tab: r.TabTitle, Directory: r.Directory,
				Title: r.ConversationTitle})
			b.offer.Lane(lane)
		}
		line.Lane = lane
	}
	for _, h := range hints {
		if short, ok := b.taskOf[h.TaskID]; ok && h.MachineID == r.MachineID && h.SessionID == r.SessionID && titles[h.TaskID] != "" {
			line.SessionHint = &prompts.OwnerWordsTriageHint{Task: short, Lines: h.Lines}
		}
	}
	return line
}

// turns are the turns around a line as the model is shown them, each cut short: an assistant's reply after it less so,
// since it says whether the line was done then and there (#24292).
func turns(rows []db.SearchItemRow, reply bool) []prompts.OwnerWordsTriageTurn {
	var out []prompts.OwnerWordsTriageTurn
	for _, t := range rows {
		limit := turnMax
		if reply && t.Role == "assistant" {
			limit = replyMax
		}
		out = append(out, prompts.OwnerWordsTriageTurn{Role: t.Role, Text: textfmt.Clip(textfmt.OneLine(t.Body), limit)})
	}
	return out
}

// write writes what each line became, through g: a new task is created before the lines that join it, and a line
// whose new task could not be created stays pending, with the lines that join it. Once j's limit is used up, the line
// that would open one more task and every line after it stay pending (j.limit.reached).
func (b *batch) write(ctx context.Context, g ground, j judge, sorted []sortingadapt.Record, model string, report *modapi.OwnerUtteranceTriageReport) {
	now := time.Now().UTC()
	opened := map[string]string{} // line id → the task it opened
	for _, rec := range sorted {
		r, ok := b.lines[rec.Line]
		if !ok {
			continue
		}
		s := db.OwnerUtteranceSorting{Triage: db.OwnerUtteranceTriage{ID: r.ID, State: db.UtteranceStateSorted,
			Reason: rec.Reason, Model: model, PromptVersion: PromptVersion, At: now}}
		switch rec.Verdict {
		case modapi.OwnerUtteranceVerdictTask:
			task := b.tasks[rec.Task]
			if rec.Opener != "" {
				if task, ok = opened[rec.Opener]; !ok {
					continue // its new task was not suggested: both stay pending
				}
			}
			if line, ok := strings.CutPrefix(task, storedSuggest); ok { // joins a suggestion: on no list yet
				s.Triage.Triage = storedJoins + line
				break
			}
			s.Triage.Triage = "task:" + task
			s.Link = &db.TaskWordsLink{UtteranceID: r.ID, TaskID: task, By: db.TaskWordsByTriage, At: now}
		case modapi.OwnerUtteranceVerdictNewTask:
			if j.limit != nil && j.limit.left <= 0 {
				j.limit.reached = true
				return // a window run opens no more: this line and the rest of the batch stay pending
			}
			// A suggestion, not a task: the owner confirms it on the progress card, where it is created (#25296). A wrong
			// task is one more thing on their list to clear; a wrong suggestion is one row they dismiss.
			if j.limit != nil {
				j.limit.left--
			}
			opened[rec.Line] = storedSuggest + strconv.FormatInt(r.ID, 10)
			s.Triage.Triage = storedSuggest + rec.Title
		case modapi.OwnerUtteranceVerdictNotTask:
			s.Triage.Triage = "not_task"
		default:
			s.Triage.Triage = "unsure"
			if rec.Doubt != "model" {
				s.Triage.Reason = i18n.T(j.lang, "assistant-owner_words.doubt_"+rec.Doubt)
			}
		}
		if err := g.sorted(ctx, s); err != nil {
			if !errors.Is(err, db.ErrUtteranceCorrected) && !errors.Is(err, db.ErrUtteranceMissing) {
				g.logf("assistant: owner words triage: keep a line on %s: %v", r.MachineID, err)
			}
			continue
		}
		for _, st := range b.standing[rec.Line] {
			g.standing(ctx, r, st)
		}
		count(report, rec)
	}
}

// count adds what a line became to a report.
// How a suggestion is stored (owner_utterances.triage): the line that suggests a new task, with its title, and a line
// that joins it, with the suggesting line's id.
const (
	storedSuggest = "suggest:"
	storedJoins   = "joins:"
)

func count(r *modapi.OwnerUtteranceTriageReport, rec sortingadapt.Record) {
	switch rec.Verdict {
	case modapi.OwnerUtteranceVerdictTask:
		r.Attached++
	case modapi.OwnerUtteranceVerdictNewTask:
		r.Opened++
	case modapi.OwnerUtteranceVerdictNotTask:
		r.NotTask++
	default:
		r.Unsure++
		if rec.Doubt != "model" {
			r.Invalid++
		}
	}
}

// ask asks j's model once (twice when the answer is cut off), its answer held to schema where the model's protocol
// enforces one (ai.Request.Schema), and is the JSON object it answered ("" for none) and the model's name. Only a
// failed call is an error: an answer that holds no object is an answer that does not hold.
//
// The first ask keeps the connection's effort, as a long-reasoning use does (docs/lessons/assistant.md, #17207). The
// one ask after an answer cut off has twice the room and thinking off (ai.Request.DisableThinking): a thinking model
// behind a gateway spent all of 4096 and then 8192 tokens on thinking and wrote no answer in 42 calls out of 42, and
// with thinking off answered a batch of 20 lines in seconds (#28731). More room alone does not stop a model that
// thinks until the room runs out.
func ask(ctx context.Context, j judge, system, user string, schema *ai.Schema) (string, string, error) {
	req := ai.Request{System: system, Messages: []ai.Message{{Role: ai.RoleUser, Content: user}}, MaxTokens: maxTokens,
		Schema: schema}
	for attempt, tries := 0, 1; ; {
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		r, err := j.model.Chat(cctx, req)
		cancel()
		if j.spent != nil {
			j.spent.calls++
			j.spent.usage = j.spent.usage.Add(r.Usage)
			j.spent.unstructured += boolInt(r.Unstructured)
		}
		if err != nil {
			if !retryable(err) || tries == callTries {
				return "", "", err
			}
			select {
			case <-ctx.Done():
				return "", "", err
			case <-time.After(retryWait << (tries - 1)):
			}
			tries++
			continue
		}
		obj, oerr := ai.FirstObject(r.Text)
		if oerr == nil {
			return obj, r.Model, nil
		}
		if !r.Truncated || attempt > 0 {
			return "", r.Model, nil
		}
		req.MaxTokens *= 2
		req.DisableThinking = true
		attempt++
	}
}

// callTries is how many times one call is made when it fails in a way the same call may not (#24292): a stream that
// stopped partway ("unexpected EOF"), a reset connection, an upstream's 5xx (ai.Transient). retryWait is the wait
// before the second, doubled before the third; a var so tests shorten it.
const callTries = 3

var retryWait = 5 * time.Second

// retryable: err is worth the same call once more. A call that ran out of its own time is not: callTimeout is long,
// and the next would likely too.
func retryable(err error) bool {
	return ai.Transient(err) && !errors.Is(err, context.DeadlineExceeded)
}

// answerRow is one line's answer in the model's answer, decoded strictly. New is a join written the other way round:
// an attach naming the line whose new task it joins in a field of its own ({"new":"m12"} for "task":"new:m12"), which
// a model wrote for most joins on a real hub before the answer had a schema (it still may where none is sent).
type answerRow struct {
	Reason  string `json:"reason"`
	Outcome string `json:"decision"`
	Task    string `json:"task"`
	New     string `json:"new"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Lane    string `json:"lane"`
}

// rowsOf is the model's answer as rows for the adapter, in the order written. An answer that is not
// {"lines":{<line id>:{…}}} with nothing else is one that does not hold for any line; an answer with a field it should
// not have, or one of the wrong kind, does not hold for its line (its outcome left empty), and a line written twice
// has two rows.
func rowsOf(answer string, lines []prompts.OwnerWordsTriageLine) []sortingadapt.Record {
	var top struct {
		Lines    json.RawMessage `json:"lines"`
		Standing json.RawMessage `json:"standing"` // read by standingOf
	}
	var answered []rawMember
	err := strict(answer, &top)
	if err == nil {
		answered, err = members(top.Lines)
	}
	if err != nil {
		out := make([]sortingadapt.Record, len(lines))
		for i, l := range lines {
			out[i] = sortingadapt.Record{Line: l.ID}
		}
		return out
	}
	shown := make(map[string]bool, len(lines))
	for _, l := range lines {
		shown[l.ID] = true
	}
	out := make([]sortingadapt.Record, 0, len(answered))
	for _, m := range answered {
		var r answerRow
		if strict(string(m.value), &r) != nil {
			out = append(out, sortingadapt.Record{Line: m.key})
			continue
		}
		out = append(out, sortingadapt.Record{Line: m.key, Outcome: r.Outcome, Task: joinOf(r, shown), Title: textfmt.OneLine(r.Title),
			Project: r.Project, Lane: r.Lane, Reason: strings.TrimSpace(r.Reason)})
	}
	return out
}

// answerAttach and answerJoin are the prompt's words for an attach row and the prefix of a join to another line's new
// task (prompts/assistant/owner_words_triage.md).
const (
	answerAttach = "attach"
	answerJoin   = "new:"
)

// joinOf is the task an attach row names, with the two ways a model writes a join to another line's new task read as
// the one the prompt asks for ("new:<line>"): the line in a field of its own ("new"), or a line of the batch named in
// "task" without the prefix. Which task the line belongs to stays the model's answer; only its spelling is read here.
func joinOf(r answerRow, shown map[string]bool) string {
	task := strings.TrimSpace(r.Task)
	if strings.TrimSpace(r.Outcome) != answerAttach {
		return r.Task
	}
	if line := strings.TrimPrefix(strings.TrimSpace(r.New), answerJoin); task == "" && line != "" {
		return answerJoin + line
	}
	if shown[task] {
		return answerJoin + task
	}
	return r.Task
}

// standingOf is what the answer lists under "standing" (#29466), by the line's id as shown: each entry that names a
// line of the batch and a direction it offered, the first for each line and direction. An entry that does not hold is
// left out, never guessed: a standing instruction only tells a direction's leader more, and none is the outcome of a
// line.
func (b *batch) standingOf(answer string) map[string][]standing {
	var top struct {
		Standing []json.RawMessage `json:"standing"`
	}
	if json.Unmarshal([]byte(answer), &top) != nil {
		return nil
	}
	out := map[string][]standing{}
	for _, raw := range top.Standing {
		var e struct {
			Direction string `json:"direction"`
			Line      string `json:"line"`
			Reason    string `json:"reason"`
		}
		if strict(string(raw), &e) != nil {
			continue
		}
		d, offered := b.directions[e.Direction]
		twice := slices.ContainsFunc(out[e.Line], func(s standing) bool { return s.Direction == d.Direction })
		if offered && !twice {
			d.Reason = textfmt.OneLine(e.Reason)
			out[e.Line] = append(out[e.Line], d)
		}
	}
	return out
}

// answerKeeper is a ground that keeps, for a hand check, what the model answered for a line whose answer did not
// hold: a dry run's, which prints it only in its rows (the owner's words are there too); a round keeps nothing.
type answerKeeper interface {
	keepAnswer(id int64, doubt, raw string)
}

// answerRows is a model's answer read loosely, for a hand check: each line's answer as it was written, by the line.
type answerRows struct {
	whole string
	rows  map[string][]string
}

// rawRows is answer's rows as written; an answer that is not {"lines":{…}} keeps the whole of it instead.
func rawRows(answer string) answerRows {
	var top struct {
		Lines json.RawMessage `json:"lines"`
	}
	if json.Unmarshal([]byte(answer), &top) != nil {
		return answerRows{whole: answer}
	}
	answered, err := members(top.Lines)
	if err != nil {
		return answerRows{whole: answer}
	}
	out := answerRows{rows: map[string][]string{}}
	for _, m := range answered {
		out.rows[m.key] = append(out.rows[m.key], string(m.value))
	}
	return out
}

// of is what the answer wrote for line: its answers, or the whole answer when it held none, or "" for none.
func (a answerRows) of(line string) string {
	if a.rows == nil {
		return textfmt.Cut(a.whole, answerKeptMax)
	}
	return strings.Join(a.rows[line], "\n")
}

// answerKeptMax is how much of an answer that is not {"lines":{…}} a hand check keeps, in characters.
const answerKeptMax = 4000

// strict decodes s into v, refusing a field v does not have and anything after the object.
func strict(s string, v any) error {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("more after the answer")
	}
	return nil
}

// evidenceRule is the rule an owner_utterances row's evidence names.
func evidenceRule(evidence json.RawMessage) string {
	var e struct {
		Rule string `json:"rule"`
	}
	_ = json.Unmarshal(evidence, &e)
	return e.Rule
}

// verdictOf reads a stored triage or correction (task:<id>, new:<id>, not_task, unsure) as the prompt's words (attach,
// new, not_task, unsure) and the task it names.
func verdictOf(stored string) (string, string) {
	if task, ok := strings.CutPrefix(stored, "task:"); ok {
		return "attach", task
	}
	if task, ok := strings.CutPrefix(stored, "new:"); ok {
		return "new", task
	}
	if strings.HasPrefix(stored, storedSuggest) {
		return "new", "" // a suggested task, not created yet
	}
	if strings.HasPrefix(stored, storedJoins) {
		return "attach", "" // on a suggested task
	}
	return stored, ""
}

// languageName is l as the prompt names the language to write in: its own name, "" for Simplified Chinese.
func languageName(l i18n.Lang) string {
	if !i18n.Valid(l) || l == i18n.ZhHans {
		return ""
	}
	return l.Name()
}

// liveGround is the manager's database and the Task Kernel's create path, as a round reads and writes them. attached,
// when set, collects the links it writes, and standings the standing instructions it finds (a round's, for the
// supervisors and leaders it wakes: wake.go).
type liveGround struct {
	st        Store
	host      Host
	attached  *[]db.TaskWordsLink
	standings *[]standingLine
}

// openTasks are a round's: the tasks open now or done since the batch's earliest line.
func (g liveGround) openTasks(ctx context.Context, from, _ time.Time, direction string) ([]db.TriageTask, error) {
	return g.tasksOf(ctx, db.TriageTaskSpan{From: from, To: clock(), Direction: direction})
}

func (g liveGround) tasksOf(ctx context.Context, span db.TriageTaskSpan) ([]db.TriageTask, error) {
	return withTimeout(ctx, func(ctx context.Context) ([]db.TriageTask, error) {
		return g.st.TriageTasks(ctx, span, offerOf(span.Direction))
	})
}

// offerOf is how many tasks a batch is offered: the most recently updated, or one direction's (direction set).
func offerOf(direction string) int {
	if direction != "" {
		return directionOffer
	}
	return taskOffer
}

func (g liveGround) directions(ctx context.Context) (directionBook, error) {
	return withTimeout(ctx, func(ctx context.Context) (directionBook, error) { return readDirections(ctx, g.st) })
}

// taskMadeAfter is how long after a line the task it made then and there may have been made (a to-do the reply
// wrote down, the task an Agent was handed): a batch of the past is offered the tasks made up to that long after its
// latest line.
const taskMadeAfter = time.Hour

// clock is now: the batch's "sorted_at" and a round's latest task (fixed in tests, for the goldens).
var clock = time.Now

// day is t as the model reads a to-do's dates: 2026-11-20, "" for none.
func day(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.DateOnly)
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (g liveGround) latest(ctx context.Context, tasks []string) ([]db.TaskWordsLine, error) {
	return withTimeout(ctx, func(ctx context.Context) ([]db.TaskWordsLine, error) {
		return g.st.LatestTaskWords(ctx, tasks, latestPerTask)
	})
}

func (g liveGround) hints(ctx context.Context, since time.Time) ([]db.SessionTaskWords, error) {
	return withTimeout(ctx, func(ctx context.Context) ([]db.SessionTaskWords, error) { return g.st.SessionTaskHints(ctx, since) })
}

func (g liveGround) corrections(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
	return withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return g.st.OwnerUtteranceCorrections(ctx, correctionsShown)
	})
}

// suggestionsSince is how far back a suggestion the owner has not settled is still offered to the triage (as the
// progress card's confirm page offers unsure lines), and suggestionsMost how many.
const (
	suggestionsSince = 7 * 24 * time.Hour
	suggestionsMost  = 40
)

func (g liveGround) suggestions(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
	rows, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
		return g.st.SuggestedOwnerUtterances(ctx, time.Now().Add(-suggestionsSince), 4*suggestionsMost)
	})
	return openers(rows), err
}

// openers are the rows that suggest a task (not the ones that join one), the latest suggestionsMost.
func openers(rows []db.OwnerUtteranceRow) []db.OwnerUtteranceRow {
	out := slices.DeleteFunc(slices.Clone(rows), func(r db.OwnerUtteranceRow) bool { return !strings.HasPrefix(r.Triage, storedSuggest) })
	return out[max(0, len(out)-suggestionsMost):]
}

func (g liveGround) later(ctx context.Context, machine, session, item string) ([]db.SearchItemRow, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return g.st.SearchLaterTurns(ctx, machine, session, item, laterExchanges)
}

func (g liveGround) around(ctx context.Context, machine, session, item string) ([]db.SearchItemRow, []db.SearchItemRow, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return g.st.SearchTurnReply(ctx, machine, session, item, turnsBefore, replyItems)
}

func (g liveGround) sorted(ctx context.Context, s db.OwnerUtteranceSorting) error {
	_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, g.st.SortOwnerUtteranceInto(ctx, s) })
	if err == nil && s.Link != nil && g.attached != nil {
		*g.attached = append(*g.attached, *s.Link)
	}
	return err
}

func (g liveGround) standing(_ context.Context, r db.OwnerUtteranceRow, s standing) {
	if g.standings == nil {
		return
	}
	g.host.Logf("assistant: owner words triage: line %d is a standing instruction for direction %s", r.ID, s.Direction)
	*g.standings = append(*g.standings, standingLine{row: r, standing: s})
}

func (g liveGround) logf(format string, args ...any) { g.host.Logf(format, args...) }
