package inboxtranslate

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
)

// A reply's translation as it is written (#20453). POST /api/v1/translate/message with "stream": true splits the
// reply into blocks (inbox_translate_segments.go), answers at once with their layout, and translates them in the
// background with the model's own stream; the client then asks the same route for what came since its cursor
// ({"id", "after"}), and the manager holds that request until there is more, for at most translatePollHold, so
// every piece reaches the reader one round trip after the model wrote it. Each block's translation is kept by the
// model, target and text (the translation cache), so the same reply, or what is left of one that stopped,
// is translated again only where it was not before.
//
// Polling rather than a stream through the hub: the manager's answers reach the apps whole (one http.request on the
// bus), and the WebSocket's events go to every app and the hub's replay log. A held poll keeps the hub as it is and
// answers only the client that asked, in order and at its own pace. It stays under the hub's slow-request log line
// (2 s). A client that stops asking (a closed tab, a lost network) is noticed after translateIdle and the model's
// request is cancelled; {"id", "cancel": true} cancels at once.

const (
	translateKeep         = time.Minute     // an ended translation stays for a late poll this long
	replyTranslationsMost = 64              // translations kept at once; the oldest goes first
	replyTranslationTime  = 5 * time.Minute // a whole translation, all its model calls
	translateBatchRunes   = 8000            // the most text one model call translates
)

// Variables so tests can shorten them.
var (
	translatePollHold = 1500 * time.Millisecond // the longest a poll waits for something new
	translateIdle     = 10 * time.Second        // no poll for this long: the client is gone, the model is stopped
)

// ReplyEvent is one event of a reply's translation, in the order they happened.
type ReplyEvent struct {
	Type string `json:"type"` // start, delta, end, wait, error, done
	// ID is the block's (delta, end).
	ID string `json:"id,omitempty"`
	// Text is more of the block's translation (delta), or all of it (end): it replaces what the deltas said.
	Text string `json:"text,omitempty"`
	// Kept: the block has no translation of its own (already in the target language, or the model left it out);
	// its source stays.
	Kept bool `json:"kept,omitempty"`
	// Target, Blocks and Suffix are the start's: the language, and the reply as blocks.
	Target string               `json:"target,omitempty"`
	Blocks []translateBlockView `json:"blocks,omitempty"`
	Suffix *string              `json:"suffix,omitempty"`
	// Code, Error and RetryAfter say why the translation waits (wait) or stopped (error), as the JSON route would.
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	RetryAfter int    `json:"retry_after,omitempty"`
}

// translateBlockView is a block as the clients get it (segBlock).
type translateBlockView struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Prefix string `json:"prefix"`
	Source string `json:"source"`
	Cont   string `json:"cont,omitempty"`
}

// ReplyPoll is the route's answer while a translation runs: its id, the events after the client's cursor, and
// the cursor to send next.
type ReplyPoll struct {
	ID     string       `json:"id"`
	Events []ReplyEvent `json:"events"`
	Next   int          `json:"next"`
}

// replyTranslation is one reply's translation in the background.
type replyTranslation struct {
	id     string
	device string // the device that asked; only it may read or cancel it
	cancel context.CancelFunc

	mu      sync.Mutex
	events  []ReplyEvent
	ended   bool          // done or error was the last event
	wake    chan struct{} // closed and replaced when an event comes
	polling int           // polls waiting now
	idle    *time.Timer   // cancels the job when nobody asked for translateIdle
	created time.Time
	first   time.Time // when the first translated text was added (zero: none yet)
	blocks  int       // the reply's blocks, and how many of them the cache had (set before it runs)
	cached  int
}

// replyTranslations are the manager's running and recently ended translations.
type replyTranslations struct {
	mu   sync.Mutex
	jobs map[string]*replyTranslation
}

func (j *replyTranslation) add(ev ReplyEvent) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ended {
		return
	}
	j.events = append(j.events, ev)
	if j.first.IsZero() && (ev.Type == "delta" || ev.Type == "end" && ev.Text != "") {
		j.first = time.Now()
	}
	j.ended = ev.Type == "done" || ev.Type == "error"
	close(j.wake)
	j.wake = make(chan struct{})
}

// after is what came after cursor (consecutive deltas of one block as one), the cursor to send next, and whether the
// translation has ended.
func (j *replyTranslation) after(cursor int) ([]ReplyEvent, int, bool, <-chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	cursor = max(0, min(cursor, len(j.events)))
	var out []ReplyEvent
	for _, ev := range j.events[cursor:] {
		if n := len(out); ev.Type == "delta" && n > 0 && out[n-1].Type == "delta" && out[n-1].ID == ev.ID {
			out[n-1].Text += ev.Text
			continue
		}
		out = append(out, ev)
	}
	if out == nil {
		out = []ReplyEvent{}
	}
	return out, len(j.events), j.ended, j.wake
}

// seen marks a poll's start (true) or end: while none waits, the idle timer runs.
func (j *replyTranslation) seen(start bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if start {
		j.polling++
		j.idle.Stop()
		return
	}
	j.polling--
	if j.polling <= 0 && !j.ended {
		j.polling = 0
		j.idle.Reset(translateIdle)
	}
}

func (t *replyTranslations) put(j *replyTranslation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.jobs == nil {
		t.jobs = map[string]*replyTranslation{}
	}
	for len(t.jobs) >= replyTranslationsMost {
		var oldest *replyTranslation
		for _, o := range t.jobs {
			if oldest == nil || o.created.Before(oldest.created) {
				oldest = o
			}
		}
		oldest.cancel()
		delete(t.jobs, oldest.id)
	}
	t.jobs[j.id] = j
}

func (t *replyTranslations) get(id string) *replyTranslation {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.jobs[id]
}

func (t *replyTranslations) drop(j *replyTranslation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.jobs[j.id] == j {
		delete(t.jobs, j.id)
	}
}

// translateRequest is POST /api/v1/translate/message's body: a reply to translate (text, target; stream for the
// events), or a running translation's poll (id, after) or cancel (id, cancel).
type translateRequest struct {
	Text   string `json:"text"`
	Target string `json:"target"`
	Stream bool   `json:"stream"`
	ID     string `json:"id"`
	After  int    `json:"after"`
	Cancel bool   `json:"cancel"`
}

// serveTranslateStream answers a request with stream, id or cancel; false leaves the request to the whole reply's
// route.
func (c *Component) serveTranslateStream(w http.ResponseWriter, r *http.Request, in translateRequest) bool {
	switch {
	case in.ID != "":
		c.pollTranslation(w, r, in)
	case in.Stream:
		c.startTranslation(w, r, in)
	default:
		return false
	}
	return true
}

func (c *Component) startTranslation(w http.ResponseWriter, r *http.Request, in translateRequest) {
	if strings.TrimSpace(in.Text) == "" || utf8.RuneCountInString(in.Text) > MessageTextMax {
		apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.translation_message_size", i18n.Args{"max": MessageTextMax}))
		return
	}
	lang, ok := assistantwire.TranslateLanguages[in.Target]
	if !ok {
		apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.translation_target", i18n.Args{"target": strconv.Quote(in.Target)}))
		return
	}
	fingerprint, err := c.Fingerprint(r.Context())
	if err != nil {
		c.writeTranslateError(w, "message", err)
		return
	}
	reply := segmentReply(in.Text, in.Target)
	// The translation outlives this request (the client polls for it) but not the manager.
	words := i18n.From(r.Context()).Or(c.host.Lang(r.Context()))
	ctx, cancel := context.WithTimeout(i18n.With(c.host.RunCtx(), words), replyTranslationTime)
	j := &replyTranslation{id: replyTranslationID(), device: r.Header.Get(assistantwire.DeviceIDHeader), cancel: cancel,
		wake: make(chan struct{}), created: time.Now()}
	j.idle = time.AfterFunc(translateIdle, cancel)
	start := ReplyEvent{Type: "start", Target: in.Target, Blocks: make([]translateBlockView, len(reply.blocks)), Suffix: &reply.suffix}
	for i, b := range reply.blocks {
		start.Blocks[i] = translateBlockView{ID: b.id, Kind: b.kind, Prefix: b.prefix, Source: b.source, Cont: b.cont}
	}
	j.add(start)
	todo := c.cachedSegments(j, reply.blocks, fingerprint, in.Target)
	j.blocks, j.cached = len(reply.blocks), len(reply.blocks)-len(todo)
	c.replyTranslations.put(j)
	if len(todo) == 0 {
		c.finishTranslation(j, ReplyEvent{Type: "done"})
		c.endTranslation(j)
	} else {
		go c.runTranslation(ctx, j, todo, fingerprint, in.Target, lang, answerlang.Of(c.host.Hello(r.Context()).Locale))
	}
	events, next, _, _ := j.after(0)
	apierr.WriteJSON(w, ReplyPoll{ID: j.id, Events: events, Next: next})
}

func replyTranslationID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// pollTranslation answers a poll with what came after its cursor, waiting up to translatePollHold for something;
// a cancel stops the translation.
func (c *Component) pollTranslation(w http.ResponseWriter, r *http.Request, in translateRequest) {
	j := c.replyTranslations.get(in.ID)
	if j == nil || j.device != r.Header.Get(assistantwire.DeviceIDHeader) {
		apierr.WriteCode(w, http.StatusNotFound, "translation_gone", i18n.ErrEnglish("inbox-errors.translation_gone"))
		return
	}
	if in.Cancel {
		j.cancel()
		c.replyTranslations.drop(j)
		apierr.WriteJSON(w, ReplyPoll{ID: j.id, Events: []ReplyEvent{}, Next: in.After})
		return
	}
	j.seen(true)
	defer j.seen(false)
	events, next, ended, wake := j.after(in.After)
	if len(events) == 0 && !ended {
		hold := time.NewTimer(translatePollHold)
		select {
		case <-wake:
		case <-hold.C:
		case <-r.Context().Done():
		}
		hold.Stop()
		events, next, _, _ = j.after(in.After)
	}
	apierr.WriteJSON(w, ReplyPoll{ID: j.id, Events: events, Next: next})
}

// finishTranslation ends j with its last event (done or error), first logging how long the reader waited for the
// first translated text and for the whole (#21767), never any of the reply's text. The line comes before the event, so
// a client that has seen the end finds it in the log.
func (c *Component) finishTranslation(j *replyTranslation, last ReplyEvent) {
	c.host.Logf("translate: message: %s", j.timing(last, time.Now()))
	j.add(last)
}

// timing is how j ended (done, or the error's code) after how long, when its first text came, and its blocks.
func (j *replyTranslation) timing(last ReplyEvent, now time.Time) string {
	j.mu.Lock()
	first := j.first
	j.mu.Unlock()
	how := last.Type
	if how == "error" {
		how = cmp.Or(last.Code, how)
	}
	firstText := "no text"
	if !first.IsZero() {
		firstText = fmt.Sprintf("first text after %d ms", first.Sub(j.created).Milliseconds())
	}
	return fmt.Sprintf("%s in %d ms, %s; %d blocks, %d from the cache", how, now.Sub(j.created).Milliseconds(), firstText, j.blocks, j.cached)
}

// endTranslation lets an ended translation go after translateKeep.
func (c *Component) endTranslation(j *replyTranslation) {
	j.mu.Lock()
	j.idle.Stop()
	j.mu.Unlock()
	j.cancel()
	time.AfterFunc(translateKeep, func() { c.replyTranslations.drop(j) })
}

// segmentKey keys a block's translation in the translation cache: by model, target, kind (segFinish depends on it) and
// the text the model reads.
func segmentKey(fingerprint, target string, b segBlock) string {
	return translateKey("seg", fingerprint, target, b.kind, b.masked)
}

// cachedSegments ends the blocks translated before and returns the others.
func (c *Component) cachedSegments(j *replyTranslation, blocks []segBlock, fingerprint, target string) []segBlock {
	var todo []segBlock
	for _, b := range blocks {
		if done, ok := c.translations.get(segmentKey(fingerprint, target, b)); ok {
			j.add(segEnd(b, done))
			continue
		}
		todo = append(todo, b)
	}
	return todo
}

// segEnd is a block's end with its finished translation.
func segEnd(b segBlock, finished string) ReplyEvent {
	if segSame(b, finished) {
		return ReplyEvent{Type: "end", ID: b.id, Kept: true}
	}
	return ReplyEvent{Type: "end", ID: b.id, Text: segRestore(finished, b.spans)}
}

// runTranslation translates the blocks not cached, a batch at a time, then once more the ones the model left out.
func (c *Component) runTranslation(ctx context.Context, j *replyTranslation, todo []segBlock, fingerprint, target, lang, language string) {
	defer c.endTranslation(j)
	translated := 0
	var missing []segBlock
	for _, batch := range segBatches(todo) {
		left, n, err := c.translateBatch(ctx, j, batch, fingerprint, target, lang, language)
		translated += n
		if err != nil {
			c.failTranslation(ctx, j, err)
			return
		}
		missing = append(missing, left...)
	}
	if len(missing) > 0 {
		left, n, err := c.translateBatch(ctx, j, missing, fingerprint, target, lang, language)
		translated += n
		if err != nil {
			c.failTranslation(ctx, j, err)
			return
		}
		if translated == 0 && len(left) == len(todo) { // nothing came back at all
			c.failTranslation(ctx, j, i18n.ErrEnglish("inbox-errors.translation_empty"))
			return
		}
		for _, b := range left {
			j.add(ReplyEvent{Type: "end", ID: b.id, Kept: true})
		}
	}
	c.finishTranslation(j, ReplyEvent{Type: "done"})
}

// segBatches splits blocks into model calls of at most translateBatchRunes characters (a longer block alone).
func segBatches(blocks []segBlock) [][]segBlock {
	var out [][]segBlock
	var cur []segBlock
	size := 0
	for _, b := range blocks {
		n := utf8.RuneCountInString(b.masked)
		if len(cur) > 0 && size+n > translateBatchRunes {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = append(cur, b)
		size += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// translateBatch asks the model for blocks with its stream, ending each block as its segment closes. It returns the
// blocks the model left out and how many it translated. A busy model that answered nothing yet is waited out once,
// as translateWaitingOut does, the reader told why (wait).
func (c *Component) translateBatch(ctx context.Context, j *replyTranslation, blocks []segBlock, fingerprint, target, lang, language string) ([]segBlock, int, error) {
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	segs := make([]prompts.TranslateSegment, len(blocks))
	byID := map[string]segBlock{}
	total := 0
	for i, b := range blocks {
		segs[i] = prompts.TranslateSegment{ID: b.id, Text: b.masked}
		byID[b.id] = b
		total += utf8.RuneCountInString(b.masked)
	}
	system := prompts.RenderTranslateSegments(prompts.Translation{Language: language, Target: lang})
	input := prompts.RenderTranslateSegmentsInput(segs)
	done := map[string]bool{}
	translated := 0
	// ask sends the batch once; told says whether the model answered any text.
	ask := func() (told bool, err error) {
		restorers := map[string]*segRestorer{}
		p := newSegStream(func(id, piece string) {
			b, ok := byID[id]
			if !ok || done[id] {
				return
			}
			r := restorers[id]
			if r == nil {
				r = &segRestorer{spans: b.spans}
				restorers[id] = r
			}
			if shown := r.add(piece); shown != "" {
				j.add(ReplyEvent{Type: "delta", ID: id, Text: shown})
			}
		}, func(id, whole string) {
			b, ok := byID[id]
			if !ok || done[id] {
				return
			}
			finished := segFinish(b, whole)
			if finished == "" {
				return
			}
			done[id] = true
			translated++
			c.translations.put(segmentKey(fingerprint, target, b), finished)
			j.add(segEnd(b, finished))
		})
		// The effort is the Translation row's, as text and mail translation send it (#21578): thinking is off only
		// where that row says so (a Claude Messages connection's Haiku, translateBaseline).
		reply, err := c.host.Models().PurposeModel(models.PurposeTranslate).Chat(ctx, ai.Request{System: system,
			Messages: []ai.Message{{Role: ai.RoleUser, Content: input}}, MaxTokens: min(4000+total*3, 32000),
			OnText: func(piece string) { told = true; p.feed(piece) }})
		if err == nil && !told { // a whole answer (a launcher's CLI): its segments at once
			told = reply.Text != ""
			p.feed(reply.Text)
		}
		if err == nil {
			p.close()
		}
		return told, err
	}
	told, err := ask()
	if pause := busyPause(err); pause != nil && !told {
		wait := time.Until(pause.Until)
		if wait <= translateBusyWait {
			j.add(ReplyEvent{Type: "wait", Code: CodeModelBusy, RetryAfter: max(1, int(math.Ceil(wait.Seconds()))),
				Error: i18n.Localize(i18n.ErrEnglish("inbox-errors.translation_busy"), i18n.From(ctx))})
			c.host.Logf("translate: message: %s: %v; sent again when the pause ends", CodeModelBusy, err)
			pauseEnds := time.NewTimer(max(wait, 0))
			select {
			case <-ctx.Done():
				pauseEnds.Stop()
				return nil, translated, ctx.Err()
			case <-pauseEnds.C:
			}
			_, err = ask()
		}
	}
	if err != nil {
		return nil, translated, err
	}
	var left []segBlock
	for _, b := range blocks {
		if !done[b.id] {
			left = append(left, b)
		}
	}
	return left, translated, nil
}

// failTranslation ends a translation with its error as the JSON route would say it. One that was cancelled (the
// client said so, stopped asking, or the manager stops) ends with code "cancelled" and no words: nobody reads them.
func (c *Component) failTranslation(ctx context.Context, j *replyTranslation, err error) {
	if ctx.Err() != nil {
		c.host.Logf("translate: message: stopped: %v", context.Cause(ctx))
		c.finishTranslation(j, ReplyEvent{Type: "error", Code: "cancelled"})
		return
	}
	f := translateFailureOf(err)
	code := cmp.Or(f.code, "internal")
	c.host.Logf("translate: message: %s: %v", code, err)
	ev := ReplyEvent{Type: "error", Code: code, RetryAfter: f.retryAfter}
	ev.Error, _ = apierr.LocalizedBody(f.status, f.code, f.words, i18n.From(ctx))["error"].(string)
	c.finishTranslation(j, ev)
}

// segStream reads the model's answer as it comes: <seg id="N">…</seg> after <seg id="N">…</seg>, anything outside
// them ignored. text gets each piece of a segment's translation as it arrives, end the segment's whole translation
// when it closes (or the answer ends inside it, or the next one opens).
type segStream struct {
	text  func(id, piece string)
	end   func(id, whole string)
	buf   string
	open  string // the segment being read, "" between segments
	whole strings.Builder
}

func newSegStream(text func(id, piece string), end func(id, whole string)) *segStream {
	return &segStream{text: text, end: end}
}

var segOpenTag = lazyre.New(`(?i)<seg\s+id\s*=\s*["']?(\d+)["']?\s*>`)

const segCloseTag = "</seg>"

// indexASCIICase returns the first byte index of lower (an all-lowercase ASCII needle) in s,
// matching ASCII letters case-insensitively without shifting byte offsets across Unicode characters.
func indexASCIICase(s, lower string) int {
	n := len(lower)
	if n == 0 {
		return 0
	}
	for i := 0; i+n <= len(s); i++ {
		match := true
		for j := 0; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lower[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// feed takes the next piece of the answer.
func (p *segStream) feed(piece string) {
	p.buf += piece
	for {
		if p.open == "" {
			loc := segOpenTag.FindStringSubmatchIndex(p.buf)
			if loc == nil {
				if i := strings.LastIndexByte(p.buf, '<'); i >= 0 {
					p.buf = p.buf[i:] // a tag may be coming
				} else {
					p.buf = ""
				}
				return
			}
			p.open = p.buf[loc[2]:loc[3]]
			p.whole.Reset()
			p.buf = p.buf[loc[1]:]
			continue
		}
		closeAt := indexASCIICase(p.buf, segCloseTag)
		next := segOpenTag.FindStringIndex(p.buf)
		if closeAt >= 0 && (next == nil || closeAt <= next[0]) {
			p.say(p.buf[:closeAt])
			p.buf = p.buf[closeAt+len(segCloseTag):]
			p.close1()
			continue
		}
		if next != nil { // the next segment opens without this one closing
			p.say(p.buf[:next[0]])
			p.buf = p.buf[next[0]:]
			p.close1()
			continue
		}
		// Hold back what could still become a tag: from the last '<' when it is near the end.
		keep := 0
		if i := strings.LastIndexByte(p.buf, '<'); i >= 0 && len(p.buf)-i < 24 {
			keep = len(p.buf) - i
		}
		p.say(p.buf[:len(p.buf)-keep])
		p.buf = p.buf[len(p.buf)-keep:]
		return
	}
}

func (p *segStream) say(s string) {
	if s == "" {
		return
	}
	if p.whole.Len() == 0 {
		s = strings.TrimLeft(s, " \t\r\n") // a segment's first line may start after the tag's line
		if s == "" {
			return
		}
	}
	p.whole.WriteString(s)
	p.text(p.open, s)
}

func (p *segStream) close1() {
	id, whole := p.open, p.whole.String()
	p.open = ""
	p.whole.Reset()
	p.end(id, whole)
}

// close ends the answer: a segment still open ends with it.
func (p *segStream) close() {
	if p.open != "" {
		p.say(p.buf)
		p.buf = ""
		p.close1()
	}
}

// translateFailure is how a failed translation is told: its HTTP status, its code ("" for a gateway error), the
// error whose words the reader gets, and for a busy model the seconds until it may be asked again.
type translateFailure struct {
	gateway    bool // none of the known failures: 502 with the error's own words
	status     int
	code       string
	words      error
	retryAfter int
}

// translateFailureOf sorts a translation's error (writeTranslateError).
func translateFailureOf(err error) translateFailure {
	var failure interface {
		error
		Code() string
		HTTPStatus() int
	}
	var quota *models.ModelQuotaError
	paused, pausedQuota := modelPaused(err)
	busy := busyPause(err)
	switch {
	case errors.As(err, &failure):
		return translateFailure{status: failure.HTTPStatus(), code: failure.Code(), words: failure}
	case errors.Is(err, ai.ErrRefused):
		return translateFailure{status: http.StatusUnprocessableEntity, code: assistantwire.CodeModelRefused, words: i18n.ErrEnglish("inbox-errors.translation_refused")}
	case errors.As(err, &quota):
		return translateFailure{status: http.StatusTooManyRequests, code: CodeModelQuota, words: quota}
	case paused && pausedQuota:
		return translateFailure{status: http.StatusTooManyRequests, code: CodeModelQuota, words: i18n.ErrEnglish("inbox-errors.translation_quota")}
	case busy != nil:
		left := time.Until(busy.Until)
		words := i18n.ErrEnglish("inbox-errors.translation_busy")
		if left > time.Minute {
			words = i18n.ErrEnglish("inbox-errors.translation_busy_minutes", i18n.Args{"minutes": int(math.Ceil(left.Minutes()))})
		}
		return translateFailure{status: http.StatusTooManyRequests, code: CodeModelBusy, words: words, retryAfter: max(1, int(math.Ceil(left.Seconds())))}
	}
	return translateFailure{status: http.StatusBadGateway, words: err, gateway: true}
}
