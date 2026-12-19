package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The organize lane's daily tidy (docs/assistant/knowledge.md "Daily tidying of topics (Labs)"). Once a day, after the
// user's day is over, it looks at the topics that changed since its last look and keeps their subtopics in order:
//
//  1. new points that sit at a topic's root go under the topic's subtopics, when one fits (never a new subtopic, and
//     never an old point: a path the model names that the topic does not have is dropped before anything is sent);
//  2. a subtopic of fewer than 2 points in a topic of 20 or more is folded into the level above;
//  3. a subtopic whose name is clearly wrong is renamed;
//  4. a topic made since the last look is filed under the topic it belongs to.
//
// It writes only through the topic organizing interface (kb.Engine.OrganizeTopic, as the pipeline), each call first as
// a dry run, with the fingerprint of the topic as the model was shown it: a topic that changed meanwhile is given up
// for the day, whole. All of a day's calls go into one batch, which the user can undo (UndoTopicBatch). It shares no
// state with the topics lane: both write topics/, and kb's locks and fingerprints keep their writes apart
// (topicMu; applyMu before it for this lane's). Its progress is its own settings document, kb.organizing_daily.
//
// It runs when the switch is on (kb.organizing, kb_organizing_settings.go), the topics are on, the user's local time
// is past organizeFrom, today was not tidied, the topics lane has no work left, the user did not change a topic in the
// last organizeQuiet, and something is new. Turned off, it stops at once (it asks before every model call and every
// topic) and keeps its state and its batches.

const (
	organizeDailyKey = "kb.organizing_daily"
	organizeVersion  = 1
	// organizeFrom is the local hour a day's tidy may start: the day's distilling is on disk by then.
	organizeFrom = 3
	// organizeQuiet: the user changed a topic more recently than this, so the lane waits.
	organizeQuiet = 10 * time.Minute
	// organizeRecheck: a look that found nothing new is not repeated sooner.
	organizeRecheck = 30 * time.Minute
	// organizeInputMax is the most one model call is sent, in bytes.
	organizeInputMax = 9 << 10
	// organizeTokens is the most one answer may be (it is a few lines of JSON per topic).
	organizeTokens  = 4000
	organizeTimeout = 6 * time.Minute // as the topics steps' (kb.topicModelTimeout)
	// organizeSampleRunes clips every point shown to the model, organizeSamples is how many a subtopic shows.
	organizeSampleRunes = 60
	organizeSamples     = 2
	organizeNameRunes   = 40 // a subtopic's name, as kb's paths take it
	organizeRenames     = 2  // renames the model may propose in one topic
	organizeFolds       = 10 // folds in one topic in a day
	organizeMoves       = 50 // moves (to as many subtopics) in one topic in a day: a call takes 60 edits in all
	organizeFoldFrom    = 20 // a topic of at least this many points has its small subtopics folded
	organizeRunsKept    = 30
	organizeParentsMax  = 12 // new topics asked about in one call
	organizeWhy         = "daily tidy"
)

// What the lane is waiting for, as its state says it (for the knowledge map's status line, a later change).
const (
	organizeWaitContent = "new_content" // nothing came in since the last tidy
	organizeWaitDone    = "done_today"
	organizeWaitTopics  = "topics_lane" // the topics lane has work left
	organizeWaitUser    = "user_editing"
	organizeWaitModel   = "model" // no model is set up, or the connection is paused
)

// organizeDaily is kb.organizing_daily: what the tidy keeps between runs. Only the organize lane writes it.
type organizeDaily struct {
	Version int `json:"version"`
	// Baseline is when the first look was taken: the points there were then are old, the tidy places the ones that come
	// after. A switch turned off and on again goes on from the marks.
	Baseline time.Time `json:"baseline,omitzero"`
	// Topics is each topic as the tidy last saw it.
	Topics map[string]organizeMark `json:"topics,omitempty"`
	// Checked is when the last look found nothing to do.
	Checked time.Time     `json:"checked,omitzero"`
	Wait    string        `json:"wait,omitempty"`
	Today   organizeDay   `json:"today"`
	Runs    []organizeRun `json:"runs,omitempty"`
}

// organizeMark is the watermark of a topic: the highest point number the tidy has seen, and a sum of the points, the
// name and the parent as they were after it. A topic is looked at when either changed, or while its parent question
// is still to be asked.
type organizeMark struct {
	Max   int    `json:"max"`
	Sum   string `json:"sum,omitempty"`
	Asked bool   `json:"asked,omitempty"` // the parent question was asked for it, or there is none to ask (it was there at the first look, or it has a parent)
}

// organizeTally is what a day's tidy did.
type organizeTally struct {
	Placed   int `json:"placed,omitempty"`   // points put under a subtopic
	Folded   int `json:"folded,omitempty"`   // subtopics folded into the level above
	Renamed  int `json:"renamed,omitempty"`  // subtopics renamed
	Parented int `json:"parented,omitempty"` // topics filed under a parent
	Dropped  int `json:"dropped,omitempty"`  // edits the lane or the interface refused
	Stale    int `json:"stale,omitempty"`    // topics given up: they changed after they were read
	Failed   int `json:"failed,omitempty"`   // model calls and topics that failed
}

// organizeDay is the day in progress or done.
type organizeDay struct {
	Day    string        `json:"day,omitempty"`   // the user's local date
	Batch  string        `json:"batch,omitempty"` // the batch all the day's writes went into
	Calls  int           `json:"calls,omitempty"` // model calls made
	Topics int           `json:"topics,omitempty"`
	Tried  []string      `json:"tried,omitempty"` // topics looked at today, written or not: not looked at again today
	Done   bool          `json:"done,omitempty"`
	Tally  organizeTally `json:"tally"`
}

// organizeRun is one finished day in the history (the last organizeRunsKept).
type organizeRun struct {
	Day    string        `json:"day"`
	At     time.Time     `json:"at"`
	Batch  string        `json:"batch,omitempty"`
	Topics int           `json:"topics"`
	Calls  int           `json:"calls"`
	Tally  organizeTally `json:"tally"`
}

// kbOrganizeRuns is what the organize lane keeps between its runs (only that lane touches it).
type kbOrganizeRuns struct {
	// topics is the topics lane's bookkeeping: read for whether it left work, never written.
	topics *kbScans
	// clock is the lane's clock; nil is time.Now (a test sets it).
	clock func() time.Time
	// state is the stored document, read at the first run and kept: only this lane writes it.
	state *organizeDaily
	// organize makes an organizing call; nil is the engine's own (OrganizeTopic). A test puts one in to see the calls.
	organize func(e *kb.Engine, slug string, o kb.TopicOrganize, now time.Time) (kb.TopicOrganizeResult, error)
}

func (r *kbOrganizeRuns) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

// kbOrganizeLane is one run of the organize lane: the daily tidy, when it is due. It reports whether it did any work.
func (c *Component) kbOrganizeLane(ctx context.Context, e *kb.Engine, r *kbOrganizeRuns) bool {
	if !c.host.TopicsNow() {
		return false
	}
	set := c.kbOrganizingNow()
	if !set.Enabled {
		return false // off: no model, no read of the topics, no write
	}
	st, err := c.organizeState(ctx, r)
	if err != nil {
		c.host.Logf("kb: organize: the daily state does not read, the tidy waits: %v", err)
		return false
	}
	now := r.now()
	if st.Baseline.IsZero() { // the first look: what is there now is old; the tidy is for what comes after
		c.organizeBaseline(ctx, e, r, now)
		return false
	}
	loc, ok := c.host.SavedZone(ctx)
	if !ok {
		return false
	}
	local := now.In(loc)
	if local.Hour() < organizeFrom {
		return false // the user's day is not over
	}
	if day := local.Format(time.DateOnly); st.Today.Day != day {
		st.Today = organizeDay{Day: day}
	}
	switch at := e.TopicEditedByUserAt(); {
	case st.Today.Done:
		return c.organizeWait(ctx, r, organizeWaitDone)
	case r.topics == nil || !r.topics.settled():
		return c.organizeWait(ctx, r, organizeWaitTopics)
	case !at.IsZero() && now.Sub(at) >= 0 && now.Sub(at) < organizeQuiet:
		return c.organizeWait(ctx, r, organizeWaitUser)
	case !st.Checked.IsZero() && now.Sub(st.Checked) < organizeRecheck:
		return false
	}
	topics := e.Store.Topics()
	for slug := range st.Topics { // a topic that is gone leaves no mark
		if !slices.ContainsFunc(topics, func(t *kb.Topic) bool { return t.Slug == slug }) {
			delete(st.Topics, slug)
		}
	}
	j := &organizeJob{c: c, e: e, r: r, st: st, set: set, lang: c.organizeLanguage(), owner: c.host.Owner(ctx)}
	return j.run(ctx, organizeCandidates(e, st, topics))
}

// organizeBaseline is the first look: every topic as it is now is seen (its points are old, its parent is not asked
// for), so the tidy works on what the topics lane files after the switch was turned on, not on what the user has
// arranged by hand. It reads, and writes only the state.
func (c *Component) organizeBaseline(ctx context.Context, e *kb.Engine, r *kbOrganizeRuns, now time.Time) {
	st := r.state
	st.Baseline, st.Wait, st.Topics = now, organizeWaitContent, map[string]organizeMark{}
	topics := e.Store.Topics()
	for _, t := range topics {
		pts := e.Store.TopicPoints(t.Slug)
		st.Topics[t.Slug] = organizeMark{Max: organizeMax(pts), Sum: organizeSum(t, pts), Asked: true}
	}
	c.organizeSave(ctx, r)
	c.host.Logf("kb: organize: switched on: the %d topic(s) there are now are left as they are; the tidy places what comes after", len(topics))
}

// organizeWait records why the lane is not working, when that changed, and says it did nothing.
func (c *Component) organizeWait(ctx context.Context, r *kbOrganizeRuns, reason string) bool {
	if st := r.state; st != nil && st.Wait != reason {
		st.Wait = reason
		c.organizeSave(ctx, r)
	}
	return false
}

// organizeState is the stored document, read once.
func (c *Component) organizeState(ctx context.Context, r *kbOrganizeRuns) (*organizeDaily, error) {
	if r.state != nil {
		return r.state, nil
	}
	st := c.host.Store()
	if st == nil {
		return nil, errKBOrganizingNoDB
	}
	var raw json.RawMessage
	found, err := st.Setting(ctx, organizeDailyKey, &raw)
	if err != nil {
		return nil, err
	}
	d := &organizeDaily{Version: organizeVersion}
	if found && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, d); err != nil {
			return nil, err
		}
	}
	if d.Topics == nil {
		d.Topics = map[string]organizeMark{}
	}
	r.state = d
	return d, nil
}

// organizeSave stores the state; a failure is logged and the tidy goes on from memory.
func (c *Component) organizeSave(ctx context.Context, r *kbOrganizeRuns) {
	st := c.host.Store()
	if st == nil || r.state == nil {
		return
	}
	r.state.Version = organizeVersion
	if err := st.PutSetting(ctx, organizeDailyKey, r.state); err != nil {
		c.host.Logf("kb: organize: the daily state was not saved: %v", err)
	}
}

// organizeLanguage is the owner's language as the knowledge base's prompts take it ("" is Chinese).
func (c *Component) organizeLanguage() string {
	if l := c.host.OwnerLanguage(); i18n.Valid(l) && l != i18n.ZhHans {
		return l.Name()
	}
	return ""
}

// organizeCand is a topic the tidy looks at.
type organizeCand struct {
	slug  string
	topic *kb.Topic
	d     *kb.Detail

	// placement: what the model was shown and what it answered
	block  prompts.KBOrganizeTopic
	paths  map[int][]string // subtopic numbers shown → their paths
	shown  []kb.TopicPoint  // the new points the block lists
	moves  []kb.TopicMove
	rename []kb.TopicRename
	max    int // the highest point number the tidy has seen of this topic once it is done
	asked  bool
	parent string

	needsModel bool // new points and subtopics to put them in
	answered   bool // the model answered for it (or it needs no answer)
	deferred   bool // no call left for it today: left alone, looked at again tomorrow
}

// wantsParent: a topic made since the first look (the topics of the first look count as asked), with no parent, that
// was not asked about yet.
func (c *organizeCand) wantsParent() bool {
	return !c.asked && c.topic != nil && c.topic.Parent == ""
}

// organizeCandidates are the topics that changed since the tidy last saw them, or were made since: most new root
// points first, then by slug.
func organizeCandidates(e *kb.Engine, st *organizeDaily, topics []*kb.Topic) []*organizeCand {
	var out []*organizeCand
	for _, t := range topics {
		if slices.Contains(st.Today.Tried, t.Slug) {
			continue
		}
		pts := e.Store.TopicPoints(t.Slug)
		mark, seen := st.Topics[t.Slug]
		if seen && mark.Asked && organizeMax(pts) <= mark.Max && organizeSum(t, pts) == mark.Sum {
			continue
		}
		out = append(out, &organizeCand{slug: t.Slug, topic: t, asked: mark.Asked, max: mark.Max,
			shown: organizeNewRoot(pts, mark.Max)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := len(out[i].shown), len(out[j].shown); a != b {
			return a > b
		}
		return out[i].slug < out[j].slug
	})
	return out
}

// organizeNewRoot are the points at a topic's root numbered above max, in number order.
func organizeNewRoot(pts []kb.TopicPoint, max int) []kb.TopicPoint {
	var out []kb.TopicPoint
	for _, p := range pts {
		if len(p.Path) == 0 && organizeNumber(p.ID) > max {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return organizeNumber(out[i].ID) < organizeNumber(out[j].ID) })
	return out
}

// organizeNumber is the number of a point id ("p12" is 12); 0 for an id of another shape.
func organizeNumber(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "p"))
	if err != nil || !strings.HasPrefix(id, "p") || n < 0 {
		return 0
	}
	return n
}

// organizeMax is the highest point number of a topic.
func organizeMax(pts []kb.TopicPoint) int {
	m := 0
	for _, p := range pts {
		m = max(m, organizeNumber(p.ID))
	}
	return m
}

// organizeSum is a short sum of what a topic holds that the tidy goes by: its points as they are, its name, its parent.
func organizeSum(t *kb.Topic, pts []kb.TopicPoint) string {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode([]any{t.Name, t.Parent, pts})
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// organizeLine is s on one line, at most n runes.
func organizeLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// organizeJob is one day's tidy in progress.
type organizeJob struct {
	c     *Component
	e     *kb.Engine
	r     *kbOrganizeRuns
	st    *organizeDaily
	set   kbOrganizingDoc
	lang  string
	owner string

	callsLeft int
	stopped   bool   // the run ends here and the day is not done: the model is not there, or the user or the switch said stop
	waitFor   string // why, when it is the model
}

func (j *organizeJob) day() *organizeDay { return &j.st.Today }

func (j *organizeJob) now() time.Time { return j.r.now().UTC() }

// more says whether the run goes on: not stopped, still switched on, the topics still on and the user not at their topics.
func (j *organizeJob) more(ctx context.Context) bool {
	if j.stopped || ctx.Err() != nil {
		return false
	}
	if !j.c.kbOrganizingNow().Enabled || !j.c.host.TopicsNow() {
		j.stopped = true
		return false
	}
	if at := j.e.TopicEditedByUserAt(); !at.IsZero() {
		if d := j.r.now().Sub(at); d >= 0 && d < organizeQuiet {
			j.stopped, j.waitFor = true, organizeWaitUser
			return false
		}
	}
	return true
}

// run does the day's work on cands: reads the topics, marks those with nothing to do, asks the model where new points
// go and where new topics hang, then writes topic by topic. Its end is Done unless it was stopped. It reports whether
// there was work: a look that finds none is not a day's pass.
func (j *organizeJob) run(ctx context.Context, cands []*organizeCand) bool {
	d := j.day()
	j.callsLeft = j.set.calls() - d.Calls
	room := j.set.topics() - d.Topics
	if room <= 0 { // the day's topics are used up (a run before this one was stopped): what is left waits for tomorrow
		d.Done = true
		j.finish()
		j.st.Wait = organizeWaitDone
		j.c.organizeSave(ctx, j.r)
		return true
	}
	var work []*organizeCand
	for _, cand := range cands {
		if len(work) >= room {
			break // the rest wait for tomorrow: not read, their marks do not move
		}
		det, err := j.e.Get(kb.KindTopic, cand.slug, 0)
		if err != nil || !j.prepare(cand, det) {
			continue
		}
		if cand.needsModel || cand.wantsParent() || len(organizeFoldsOf(det.Points)) > 0 {
			work = append(work, cand)
			continue
		}
		j.mark(cand) // nothing to place, hang or fold: seen, and no room spent on it
	}
	if len(work) == 0 {
		j.st.Checked, j.st.Wait = j.now(), organizeWaitContent
		j.c.organizeSave(ctx, j.r)
		return false
	}
	j.st.Checked, j.st.Wait = time.Time{}, ""
	j.place(ctx, work)
	j.hang(ctx, work)
	j.c.organizeSave(ctx, j.r)
	for _, cand := range work {
		if !j.more(ctx) {
			break
		}
		j.write(ctx, cand)
	}
	if !j.stopped && ctx.Err() == nil {
		d.Done = true
		j.finish()
	}
	switch {
	case j.waitFor != "":
		j.st.Wait = j.waitFor
	case d.Done:
		j.st.Wait = organizeWaitDone
	}
	j.c.organizeSave(ctx, j.r)
	return true
}

// finish puts the day in the history.
func (j *organizeJob) finish() {
	d := j.day()
	j.st.Runs = append([]organizeRun{{Day: d.Day, At: j.now(), Batch: d.Batch, Topics: d.Topics, Calls: d.Calls, Tally: d.Tally}}, j.st.Runs...)
	if len(j.st.Runs) > organizeRunsKept {
		j.st.Runs = j.st.Runs[:organizeRunsKept]
	}
	t := d.Tally
	j.c.host.Logf("kb: organize: tidied %d topic(s) in %d model call(s): %d point(s) placed, %d subtopic(s) folded, %d renamed, %d topic(s) filed under a parent; %d edit(s) refused, %d topic(s) given up as changed, %d failed",
		d.Topics, d.Calls, t.Placed, t.Folded, t.Renamed, t.Parented, t.Dropped, t.Stale, t.Failed)
}

// prepare sets up cand from its topic as read now: what the model is shown, if it has new points and subtopics to put
// them in. False when the topic is no longer there.
func (j *organizeJob) prepare(cand *organizeCand, det *kb.Detail) bool {
	var t kb.Topic
	if json.Unmarshal(det.Meta, &t) != nil || t.Slug == "" {
		return false
	}
	cand.topic, cand.d = &t, det
	mark := j.st.Topics[cand.slug]
	cand.max = organizeMax(det.Points)
	cand.shown = organizeNewRoot(det.Points, mark.Max)
	nodes := organizeNodes(det.Points)
	if len(cand.shown) > 0 && len(nodes) > 0 {
		blk, paths, shown, fits := organizeFit(j.lang, &t, nodes, cand.shown, organizeInputMax)
		// A topic whose top-level subtopics alone do not fit one call has nothing the model could place a point in: its
		// new points stay where they are, seen.
		if fits {
			cand.needsModel = true
			cand.block, cand.paths, cand.shown = blk, paths, shown
			if all := organizeNewRoot(det.Points, mark.Max); len(cand.shown) < len(all) { // some wait for tomorrow
				cand.max = organizeNumber(cand.shown[len(cand.shown)-1].ID)
			}
		}
	}
	cand.answered = !cand.needsModel
	return true
}

// organizeTreeNode is a subtopic of a topic as the tidy counts it.
type organizeTreeNode struct {
	path   []string
	total  int      // the points at or under it
	direct []string // the points exactly at it, as lines
}

// organizeNodes are a topic's subtopics, parents before their children, by path.
func organizeNodes(pts []kb.TopicPoint) []*organizeTreeNode {
	byPath := map[string]*organizeTreeNode{}
	var out []*organizeTreeNode
	for _, p := range pts {
		for i := 1; i <= len(p.Path); i++ {
			key := strings.Join(p.Path[:i], "\x00")
			n := byPath[key]
			if n == nil {
				n = &organizeTreeNode{path: slices.Clone(p.Path[:i])}
				byPath[key] = n
				out = append(out, n)
			}
			n.total++
			if i == len(p.Path) {
				n.direct = append(n.direct, organizeLine(p.Text, organizeSampleRunes))
			}
		}
	}
	slices.SortFunc(out, func(a, b *organizeTreeNode) int { return slices.Compare(a.path, b.path) })
	return out
}

// organizeBlock is the topic as the placement prompt lists it: its subtopics down to depth levels, each with up to
// samples lines, and the new points. Those below depth are counted into the subtopic at depth; they have no number.
func organizeBlock(t *kb.Topic, nodes []*organizeTreeNode, newPts []kb.TopicPoint, samples, depth int) (prompts.KBOrganizeTopic, map[int][]string) {
	blk := prompts.KBOrganizeTopic{Slug: t.Slug, Name: organizeLine(t.Name, organizeSampleRunes), Note: organizeLine(t.Note, organizeSampleRunes)}
	paths := map[int][]string{}
	at := map[string]int{} // a listed subtopic's place in blk.Nodes
	for _, nd := range nodes {
		if len(nd.path) > depth {
			if i, ok := at[strings.Join(nd.path[:depth], "\x00")]; ok {
				blk.Nodes[i].Folded++
				blk.Nodes[i].FoldedPoints += len(nd.direct)
			}
			continue
		}
		n := len(blk.Nodes) + 1
		paths[n] = nd.path
		at[strings.Join(nd.path, "\x00")] = len(blk.Nodes)
		node := prompts.KBOrganizeNode{N: n, Path: strings.Join(nd.path, " › "), Points: nd.total}
		node.Samples = nd.direct[:min(samples, len(nd.direct))]
		blk.Nodes = append(blk.Nodes, node)
	}
	for _, p := range newPts {
		blk.New = append(blk.New, prompts.KBOrganizePoint{ID: p.ID, Kind: p.Kind, Text: organizeLine(p.Text, organizeSampleRunes)})
	}
	return blk, paths
}

// organizeFit is organizeBlock made to fit limit bytes alone: samples go first, then the subtopics deeper than two
// levels and than one, and, as the last resort, the newest of the new points (which wait for the next day). fits is
// false when even that is over limit (the top-level subtopics alone are).
func organizeFit(lang string, t *kb.Topic, nodes []*organizeTreeNode, newPts []kb.TopicPoint, limit int) (blk prompts.KBOrganizeTopic, paths map[int][]string, shown []kb.TopicPoint, fits bool) {
	size := func(b prompts.KBOrganizeTopic) int {
		return len(prompts.RenderKBOrganizePlaceInput(prompts.KBOrganizePlaceInput{Language: lang, Topics: []prompts.KBOrganizeTopic{b}}))
	}
	for _, lv := range []struct{ samples, depth int }{{organizeSamples, 1 << 10}, {1, 1 << 10}, {0, 1 << 10}, {0, 2}, {0, 1}} {
		blk, paths = organizeBlock(t, nodes, newPts, lv.samples, lv.depth)
		if size(blk) <= limit {
			return blk, paths, newPts, true
		}
	}
	k := len(newPts)
	for k > 1 && size(blk) > limit {
		k--
		blk, paths = organizeBlock(t, nodes, newPts[:k], 0, 1)
	}
	return blk, paths, newPts[:k], size(blk) <= limit
}

// organizeModel is the model of the topics steps (purpose kb.topics, the cheapest: placing is a small choice).
func organizeModel(e *kb.Engine) kb.Model {
	if e.ModelFor != nil {
		return e.ModelFor("kb.topics")
	}
	return e.Model
}

// ask makes one model call, thinking off as the other structured writes of the knowledge base. It counts a call
// against today's room, but not one that never went out (no model set up, the connection paused).
func (j *organizeJob) ask(ctx context.Context, system, user string, out any) error {
	m := organizeModel(j.e)
	if m == nil {
		j.stopped, j.waitFor = true, organizeWaitModel
		return errors.New("no model")
	}
	j.callsLeft--
	j.day().Calls++
	cctx, cancel := context.WithTimeout(ctx, organizeTimeout)
	defer cancel()
	var err error
	if nt, ok := m.(interface {
		JSONMaxNoThinking(context.Context, string, string, int, any) error
	}); ok {
		err = nt.JSONMaxNoThinking(cctx, system, user, organizeTokens, out)
	} else {
		err = m.JSONMax(cctx, system, user, organizeTokens, out)
	}
	switch {
	case err == nil:
	case ai.IsPaused(err) || ai.IsNotConfigured(err):
		j.callsLeft++
		j.day().Calls--
		j.stopped, j.waitFor = true, organizeWaitModel
	case errors.Is(err, context.Canceled):
		j.callsLeft++
		j.day().Calls--
		j.stopped = true
	default:
		j.day().Tally.Failed++
	}
	return err
}

// organizePlaceAnswer is the placement prompt's answer: for each topic, where its new points go (a subtopic's number, 0
// to stay at the root) and which subtopics to rename.
type organizePlaceAnswer struct {
	Topics []organizePlaceTopic `json:"topics"`
}

type organizePlaceTopic struct {
	Topic  string                `json:"topic"`
	Place  []organizePlaceEntry  `json:"place"`
	Rename []organizeRenameEntry `json:"rename"`
}

type organizePlaceEntry struct {
	ID   string          `json:"id"`
	Node json.RawMessage `json:"node"`
}

type organizeRenameEntry struct {
	Node json.RawMessage `json:"node"`
	Name string          `json:"name"`
}

// organizeNodeNumber reads the number the model gave for a subtopic: 3, "3" or "#3".
func organizeNodeNumber(raw json.RawMessage) (int, bool) {
	s := strings.TrimLeft(strings.Trim(strings.TrimSpace(string(raw)), `"`), "#[ ")
	s = strings.TrimRight(s, "] ")
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}

// place asks where the new points of the topics that have some go, a call for as many topics as fit organizeInputMax.
func (j *organizeJob) place(ctx context.Context, cands []*organizeCand) {
	var group []*organizeCand
	size := 0
	flush := func() {
		if len(group) > 0 {
			j.placeGroup(ctx, group, false)
			group, size = nil, 0
		}
	}
	for _, cand := range cands {
		if !cand.needsModel {
			continue
		}
		n := len(prompts.RenderKBOrganizePlaceInput(prompts.KBOrganizePlaceInput{Language: j.lang, Topics: []prompts.KBOrganizeTopic{cand.block}}))
		if len(group) > 0 && size+n > organizeInputMax {
			flush()
		}
		group, size = append(group, cand), size+n
	}
	flush()
}

// placeGroup is one placement call for group. A call whose answer ran out of room is made again once: a group of
// several topics in two halves, one topic with half its new points.
func (j *organizeJob) placeGroup(ctx context.Context, group []*organizeCand, retried bool) {
	if !j.more(ctx) {
		return
	}
	if j.callsLeft <= 0 {
		for _, cand := range group {
			cand.deferred = true // no call left today: they are looked at again tomorrow
		}
		return
	}
	in := prompts.KBOrganizePlaceInput{Language: j.lang}
	for _, cand := range group {
		in.Topics = append(in.Topics, cand.block)
	}
	var ans organizePlaceAnswer
	system := prompts.RenderKBOrganizePlace(prompts.KBOrganizePlace{Language: j.lang, Owner: j.owner, MaxRenames: organizeRenames})
	err := j.ask(ctx, system, prompts.RenderKBOrganizePlaceInput(in), &ans)
	if errors.Is(err, ai.ErrTruncated) && !retried {
		j.day().Tally.Failed-- // the call is made again: it counts once, if it fails again
		switch {
		case len(group) > 1:
			j.placeGroup(ctx, group[:len(group)/2], true)
			j.placeGroup(ctx, group[len(group)/2:], true)
			return
		case len(group[0].shown) > 1:
			cand := group[0]
			half := cand.shown[:len(cand.shown)/2]
			cand.block.New = cand.block.New[:len(half)]
			cand.shown = half
			cand.max = organizeNumber(half[len(half)-1].ID)
			j.placeGroup(ctx, group, true)
			return
		}
		j.day().Tally.Failed++
	}
	if err != nil {
		for _, cand := range group {
			if j.stopped { // the call never went out: the topics stay for the next try today
				cand.deferred = true
			} else {
				j.giveUp(cand)
			}
		}
		return
	}
	j.takePlacement(group, ans)
}

// giveUp ends today's look at a topic with no write: its mark does not move.
func (j *organizeJob) giveUp(cand *organizeCand) {
	cand.deferred = true
	j.day().Tried = append(j.day().Tried, cand.slug)
}

// takePlacement checks the model's answer against what each topic was shown, and keeps what holds: only a point that
// was listed as new, only a subtopic that was listed (a number the topic has no subtopic for is dropped here, before
// anything is sent), no rename onto a sibling's name.
func (j *organizeJob) takePlacement(group []*organizeCand, ans organizePlaceAnswer) {
	tally := &j.day().Tally
	for _, cand := range group {
		var mine *organizePlaceTopic
		for i := range ans.Topics {
			if ans.Topics[i].Topic == cand.slug {
				mine = &ans.Topics[i]
				break
			}
		}
		if mine == nil { // the model left the topic out: nothing is known about it today
			j.giveUp(cand)
			continue
		}
		cand.answered = true
		listed := map[string]bool{}
		for _, p := range cand.shown {
			listed[p.ID] = true
		}
		to := map[string][]string{}
		var order []string
		done := map[string]bool{}
		for _, pl := range mine.Place {
			n, ok := organizeNodeNumber(pl.Node)
			path := cand.paths[n]
			switch {
			case !listed[pl.ID] || done[pl.ID]: // not a new point of this topic, or answered twice
				tally.Dropped++
			case !ok || (n != 0 && path == nil): // a subtopic the topic does not have
				tally.Dropped++
			case n == 0: // stays at the root
				done[pl.ID] = true
			default:
				done[pl.ID] = true
				key := strings.Join(path, "\x00")
				if _, seen := to[key]; !seen {
					order = append(order, key)
				}
				to[key] = append(to[key], pl.ID)
			}
		}
		sort.Strings(order)
		for _, key := range order[:min(len(order), organizeMoves)] { // the points of the rest stay where they are
			ids := make([]kb.TopicPointID, len(to[key]))
			for i, id := range to[key] {
				ids[i] = kb.TopicPointID(id)
			}
			cand.moves = append(cand.moves, kb.TopicMove{IDs: ids, To: strings.Split(key, "\x00")})
		}
		for _, rn := range mine.Rename {
			n, ok := organizeNodeNumber(rn.Node)
			path := cand.paths[n]
			name := organizeLine(rn.Name, 1<<10)
			if !ok || n == 0 || len(path) == 0 { // a subtopic the topic does not have
				tally.Dropped++
				continue
			}
			switch {
			case name == "" || utf8.RuneCountInString(name) > organizeNameRunes, name == path[len(path)-1],
				len(cand.rename) >= organizeRenames, organizeSibling(cand.paths, path, name):
				tally.Dropped++
			default:
				cand.rename = append(cand.rename, kb.TopicRename{Path: slices.Clone(path), Name: name})
			}
		}
	}
}

// organizeSibling: another listed subtopic under the same parent already has name.
func organizeSibling(paths map[int][]string, path []string, name string) bool {
	if len(path) == 0 {
		return true
	}
	for _, q := range paths {
		if len(q) == len(path) && slices.Equal(q[:len(q)-1], path[:len(path)-1]) && q[len(q)-1] == name {
			return true
		}
	}
	return false
}

// organizeParentAnswer is the parent prompt's answer.
type organizeParentAnswer struct {
	Parents []struct {
		Topic  string `json:"topic"`
		Parent string `json:"parent"`
	} `json:"parents"`
}

// hang asks which topic each new topic belongs under, in one call: the new topics that have no parent and were never
// asked, against the other topics, as many as fit organizeInputMax. A parent the model names that was not listed is
// dropped. The question is asked once for a topic, whatever the answer.
func (j *organizeJob) hang(ctx context.Context, cands []*organizeCand) {
	var asking []*organizeCand
	listedNew := map[string]bool{}
	for _, cand := range cands {
		if cand.wantsParent() && len(asking) < organizeParentsMax {
			asking = append(asking, cand)
			listedNew[cand.slug] = true
		}
	}
	if len(asking) == 0 || !j.more(ctx) {
		return
	}
	if j.callsLeft <= 0 {
		return // asked tomorrow: the topic is new still
	}
	in := prompts.KBOrganizeParentInput{Language: j.lang}
	for _, cand := range asking {
		nt := prompts.KBOrganizeNewTopic{Slug: cand.slug, Name: organizeLine(cand.topic.Name, organizeSampleRunes), Note: organizeLine(cand.topic.Note, organizeSampleRunes)}
		for _, p := range cand.d.Points[:min(len(cand.d.Points), 3)] {
			nt.Points = append(nt.Points, organizeLine(p.Text, organizeSampleRunes))
		}
		in.New = append(in.New, nt)
	}
	kids := map[string]int{}
	all := j.e.Store.Topics()
	for _, t := range all {
		if t.Parent != "" {
			kids[t.Parent]++
		}
	}
	sort.SliceStable(all, func(a, b int) bool { // the groups that already hold topics first, then the biggest
		if ka, kb := kids[all[a].Slug], kids[all[b].Slug]; ka != kb {
			return ka > kb
		}
		return all[a].Points > all[b].Points
	})
	listed := map[string]bool{}
	for _, t := range all {
		if listedNew[t.Slug] || t.Points == 0 && kids[t.Slug] == 0 {
			continue
		}
		in.Parents = append(in.Parents, prompts.KBOrganizeParentChoice{Slug: t.Slug, Name: organizeLine(t.Name, organizeSampleRunes), Note: organizeLine(t.Note, organizeSampleRunes), Children: kids[t.Slug]})
		if len(prompts.RenderKBOrganizeParentInput(in)) > organizeInputMax {
			in.Parents = in.Parents[:len(in.Parents)-1]
			break
		}
		listed[t.Slug] = true
	}
	if len(in.Parents) == 0 {
		return
	}
	var ans organizeParentAnswer
	system := prompts.RenderKBOrganizeParent(prompts.KBOrganizeParent{Language: j.lang, Owner: j.owner})
	if err := j.ask(ctx, system, prompts.RenderKBOrganizeParentInput(in), &ans); err != nil {
		return
	}
	for _, cand := range asking {
		cand.asked = true
		for _, p := range ans.Parents {
			switch {
			case p.Topic != cand.slug:
			case p.Parent == "" || p.Parent == cand.slug || !listed[p.Parent]:
				if p.Parent != "" {
					j.day().Tally.Dropped++
				}
			default:
				cand.parent = p.Parent
			}
		}
	}
}

// write puts one topic's edits through the interface: the moves and renames the model gave and the parent, then the
// folds of what the topic is then. Each call is a dry run first, with the fingerprint of the topic as it was read, then
// the call; a stale answer gives the topic up whole.
func (j *organizeJob) write(ctx context.Context, cand *organizeCand) {
	d := j.day()
	if cand.deferred || !cand.answered {
		return
	}
	d.Topics++
	d.Tried = append(d.Tried, cand.slug)
	det := cand.d
	edits := kb.TopicEdits{MovePoints: cand.moves, RenamePath: cand.rename}
	if cand.parent != "" {
		p := cand.parent
		edits.Parent = &p
	}
	if len(edits.MovePoints)+len(edits.RenamePath) > 0 || edits.Parent != nil {
		wrote, ok := j.send(cand.slug, det.Fingerprint, edits)
		if !ok {
			return
		}
		if wrote { // the folds are worked out on the topic as it is now
			next, err := j.e.Get(kb.KindTopic, cand.slug, 0)
			if err != nil {
				return
			}
			det = next
		}
	}
	if folds := organizeFoldsOf(det.Points); len(folds) > 0 {
		if _, ok := j.send(cand.slug, det.Fingerprint, kb.TopicEdits{FoldPath: folds}); !ok {
			return
		}
	}
	j.mark(cand)
	j.c.organizeSave(ctx, j.r)
}

// mark moves a topic's watermark over what the tidy has seen of it.
func (j *organizeJob) mark(cand *organizeCand) {
	pts := j.e.Store.TopicPoints(cand.slug)
	t, ok := j.e.Store.Topic(cand.slug)
	if !ok {
		return
	}
	// A topic with a parent has nothing to ask; one that was not asked yet (no call was left today) is looked at again.
	asked := cand.asked || j.st.Topics[cand.slug].Asked || t.Parent != ""
	j.st.Topics[cand.slug] = organizeMark{Max: cand.max, Sum: organizeSum(t, pts), Asked: asked}
}

// send makes one organizing call for a topic: a dry run, then the call. wrote: something was written. ok false: the
// topic was given up (it changed since fp, or the call failed), and its mark stays.
func (j *organizeJob) send(slug, fp string, edits kb.TopicEdits) (wrote, ok bool) {
	d := j.day()
	o := kb.TopicOrganize{TopicEdits: edits, Why: organizeWhy, ExpectedFingerprint: fp}
	call := func(o kb.TopicOrganize) (kb.TopicOrganizeResult, error) {
		if j.r.organize != nil {
			return j.r.organize(j.e, slug, o, j.now())
		}
		return j.e.OrganizeTopic(slug, o, kb.PipelineWriter, true, j.now())
	}
	dry := o
	dry.DryRun = true
	res, err := call(dry)
	if !j.settled(slug, res, err) {
		return false, false
	}
	if !organizeApplied(res) {
		j.tally(res, edits)
		return false, true
	}
	o.Batch = kb.TopicBatchID(d.Batch)
	res, err = call(o)
	if errors.Is(err, kb.ErrInvalidOrganize) && o.Batch != "" { // the day's batch is not open any more: another one
		d.Batch, o.Batch = "", ""
		res, err = call(o)
	}
	if !j.settled(slug, res, err) {
		return false, false
	}
	if res.Batch != "" && d.Batch != string(res.Batch) {
		d.Batch = string(res.Batch)
	}
	j.tally(res, edits)
	return organizeApplied(res), true
}

// settled says whether an answer lets the topic go on: it does not when the topic changed since it was read (stale:
// given up whole, the interface wrote nothing) or the call failed.
func (j *organizeJob) settled(slug string, res kb.TopicOrganizeResult, err error) bool {
	tally := &j.day().Tally
	switch {
	case err == nil && !res.Stale:
		return true
	case err == nil:
		tally.Stale++
	case errors.Is(err, kb.ErrReadOnly):
		j.stopped = true
	case errors.Is(err, kb.ErrNotFound), errors.Is(err, kb.ErrConflict): // gone, or waiting for a stopped write to be settled
		tally.Failed++
	default:
		tally.Failed++
		j.c.host.Logf("kb: organize: a topic was not written: %v", err)
	}
	return false
}

// organizeApplied: some edit of the answer applied (on a dry run, would).
func organizeApplied(res kb.TopicOrganizeResult) bool {
	return slices.ContainsFunc(res.Ops, func(op kb.TopicOpResult) bool { return op.Outcome == kb.TopicOpApplied })
}

// tally counts what an answer applied and what it refused.
func (j *organizeJob) tally(res kb.TopicOrganizeResult, edits kb.TopicEdits) {
	t := &j.day().Tally
	for _, op := range res.Ops {
		switch {
		case op.Outcome == kb.TopicOpDropped:
			t.Dropped++
		case op.Outcome != kb.TopicOpApplied:
		case op.Op == kbwire.TopicOpMovePoints && op.Index < len(edits.MovePoints):
			t.Placed += len(edits.MovePoints[op.Index].IDs)
		case op.Op == kbwire.TopicOpRenamePath:
			t.Renamed++
		case op.Op == kbwire.TopicOpFoldPath:
			t.Folded++
		case op.Op == kbwire.TopicOpParent:
			t.Parented++
		}
	}
}

// organizeFoldsOf are the subtopics to fold into the level above: in a topic of organizeFoldFrom points or more, the
// ones with no subtopic of their own and fewer than 2 points, deepest first, at most organizeFolds.
func organizeFoldsOf(pts []kb.TopicPoint) []kb.TopicFold {
	if len(pts) < organizeFoldFrom {
		return nil
	}
	var small []*organizeTreeNode
	nodes := organizeNodes(pts)
	for _, nd := range nodes {
		leaf := !slices.ContainsFunc(nodes, func(o *organizeTreeNode) bool {
			return len(o.path) > len(nd.path) && slices.Equal(o.path[:len(nd.path)], nd.path)
		})
		if leaf && nd.total < 2 {
			small = append(small, nd)
		}
	}
	sort.SliceStable(small, func(i, j int) bool { return len(small[i].path) > len(small[j].path) })
	var out []kb.TopicFold
	for _, nd := range small[:min(len(small), organizeFolds)] {
		out = append(out, kb.TopicFold{Path: nd.path})
	}
	return out
}
