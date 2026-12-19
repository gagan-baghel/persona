package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	ownerReadPageBytes      = 16 << 20 // one raw session.items response; a larger one stops only that session at that page
	ownerLineWordsMax       = 1 << 20  // an owner line's words past this keep only its row text, sender runs and a prefix
	ownerRetainBytes        = 16 << 20 // hard cap on candidate rows, pending calls and proofs during the read
	ownerEvidencePruneEvery = 32       // the fewest new calls between two prunes; the interval grows with what stays pending
	// ownerMaxLookback bounds how long before a line any call that proves it may be (proto.SenderWindows' lookbacks).
	ownerMaxLookback = max(proto.SenderLookback, proto.SenderShortLookback)
	// ownerFrontierSlack is added to every frontier the prune assumes, for clocks and item times that are not quite
	// in page order; an item later than that is counted (ownerScan.disordered) and logged.
	ownerFrontierSlack = 5 * time.Minute
)

var errOwnerPageBytes = errors.New("owner_messages: a page exceeds the response limit")

// UnmarshalJSON refuses a large response before allocating its item tree; the transport still owns the raw frame.
func (p *ownerPage) UnmarshalJSON(raw []byte) error {
	if len(raw) > ownerReadPageBytes {
		return errOwnerPageBytes
	}
	type page ownerPage
	return json.Unmarshal(raw, (*page)(p))
}

// ownerReadState owns one session's progress. Only the coordinator changes it.
type ownerReadState struct {
	target        ownerTarget
	before, pages int
	oldestTS      time.Time // oldest item seen; a later page of this session holds only older items
	done          bool
	err           error
	pageTooLarge  bool         // this session stopped at a response that could not be decoded into an older position
	pending       bool         // a page of it is scheduled in this round and not consumed yet, even if its computer's budget is spent
	reading       bool         // its current page is being consumed: items later in that page may be newer than oldestTS,
	pageNewest    time.Time    // but none is newer than the newest item of that page
	cut           bool         // the retained-result limit stopped the read inside its page
	assumed       time.Time    // the lowest bounded frontier any prune assumed for it, slack included; zero: none yet
	kept          *ownerTarget // its own copy of the target, made with its first kept line and shared by the rest
}

// ownerRetain accounts the retained scan incrementally; used against limit is the hard cap that stops the read with a
// gap. Rows and pending calls are charged through charge, proofs and released calls through force.
type ownerRetain struct {
	limit, used int
}

func (r *ownerRetain) charge(n int) bool {
	if n <= 0 {
		return true
	}
	if r.used+n > r.limit {
		return false
	}
	r.used += n
	return true
}

// force counts n (possibly negative) even past the limit: a proof cannot be refused without changing a row, so the
// caller checks the limit afterwards and stops the read instead. Pruning gives calls back through it too.
func (r *ownerRetain) force(n int) { r.used += n }

func ownerScanTargets(ctx context.Context, targets []ownerTarget, from, until time.Time, read ownerReader, offline map[string]string, pages int) *ownerScan {
	return ownerScanBounded(ctx, targets, from, until, read, offline, pages, ownerReaders, ownerLineWordsMax, ownerRetainBytes)
}

// ownerScanBounded reads deterministic rounds: one page per active session, at most readers requests of this read in
// flight. Responses are consumed in target order, not completion order, so equal-time evidence agrees with serial
// reads. maxWords is the most of an owner line's words kept whole (ownerLineWordsMax); retainLimit is the hard
// retained-bytes cap, and reaching it even after pruning stops the read and is reported as a gap.
func ownerScanBounded(ctx context.Context, targets []ownerTarget, from, until time.Time, read ownerReader, offline map[string]string, pages, readers, maxWords, retainLimit int) *ownerScan {
	ctx, cancel := context.WithTimeout(ctx, ownerReadTimeout)
	defer cancel()
	sc := &ownerScan{}
	for id, name := range offline {
		sc.unread = append(sc.unread, ownerGap{machine: id, text: name + ": offline"})
	}
	states := make([]ownerReadState, 0, len(targets))
	for _, t := range targets {
		if _, off := offline[t.machine]; !off {
			states = append(states, ownerReadState{target: t})
		}
	}
	// The most recently changed sessions are read first (those whose list gives no time before them, as the newest
	// may be), so the frontiers the prune compares with fall as the read goes on and a first round over many sessions
	// can already drop calls. The order is fixed before any read: serial and parallel reads consume the same order.
	slices.SortStableFunc(states, func(a, b ownerReadState) int {
		switch {
		case a.target.updated.Equal(b.target.updated):
			return 0
		case a.target.updated.IsZero():
			return -1
		case b.target.updated.IsZero():
			return 1
		}
		return b.target.updated.Compare(a.target.updated)
	})
	sc.evidence.sessions = len(states)
	used := map[string]int{}
	retain := &ownerRetain{limit: retainLimit}
	prune := func() {
		sc.evidence.prune(sc.lines, states, used, pages, retain)
		if retain.used > retain.limit {
			sc.limited = true
		}
	}
	for !sc.limited && ctx.Err() == nil {
		var round []int
		for i := range states {
			s := &states[i]
			if !s.done && s.err == nil && used[s.target.machine] < pages {
				round = append(round, i)
				used[s.target.machine]++
				s.pending = true
			}
		}
		if len(round) == 0 {
			break
		}
		for start := 0; start < len(round) && !sc.limited && ctx.Err() == nil; start += readers {
			batch := round[start:min(start+readers, len(round))]
			results := make([]ownerPage, len(batch))
			errs := make([]error, len(batch))
			var wg sync.WaitGroup
			for j, i := range batch {
				wg.Go(func() {
					s := &states[i]
					results[j], errs[j] = read(ctx, s.target.machine, s.target.session, s.before)
				})
			}
			wg.Wait()
			for j, i := range batch {
				s := &states[i]
				if sc.limited {
					break
				}
				if errs[j] != nil {
					s.pending = false
					if errors.Is(errs[j], errOwnerPageBytes) {
						// The raw page could not be decoded into items, so there is no older position to continue
						// from. Stop this session only and name the gap; other computers keep reading.
						s.pageTooLarge, s.done = true, true
						continue
					}
					if ctx.Err() == nil {
						s.err = errs[j]
					}
					continue
				}
				s.pages++
				s.reading = true
				s.consume(sc, results[j], from, until, maxWords, retain, prune)
				s.reading, s.pending, s.cut = false, false, sc.limited
				results[j] = ownerPage{}
			}
		}
	}
	sc.readGaps(states, used, pages)
	sortGaps(sc.unread)
	sortGaps(sc.incomplete)
	sc.evidence.compact(sc.lines)
	return sc
}

func (s *ownerReadState) consume(sc *ownerScan, page ownerPage, from, until time.Time, maxWords int, retain *ownerRetain, prune func()) {
	t := s.target
	typed := map[int]bool{}
	for _, pos := range transcript.UserInputPositions(page.Items) {
		typed[pos.Seq] = true
	}
	s.pageNewest = time.Time{}
	for _, it := range page.Items {
		if it.TS.After(s.pageNewest) {
			s.pageNewest = it.TS
		}
	}
	first, reached := 0, false
	for _, it := range page.Items {
		if first == 0 || it.Seq < first {
			first = it.Seq
		}
		if it.TS.IsZero() {
			continue
		}
		if s.oldestTS.IsZero() || it.TS.Before(s.oldestTS) {
			s.oldestTS = it.TS
		}
		late := !s.assumed.IsZero() && it.TS.After(s.assumed)
		if late {
			sc.disordered++ // a call the prune dropped on this frontier might have proved it
		}
		if it.TS.Before(from.Add(-ownerLookback)) {
			reached = true
			continue
		}
		if !it.TS.Before(until) {
			continue
		}
		if it.Kind == proto.KindToolUse {
			var call ownerEvidence
			call.add(it, t.machine, t.session, t.machineName+" / "+t.title)
			if len(call.calls) == 0 {
				continue
			}
			c := call.calls[0]
			if !sc.keep(retain, ownerCallBytes(c, retain.limit), prune) {
				return
			}
			sc.evidence.calls = append(sc.evidence.calls, c)
			if sc.evidence.due() {
				prune()
				if sc.limited {
					return
				}
			}
			continue
		}
		if it.Role != "user" || it.TS.Before(from) {
			continue
		}
		line := ownerLine{item: it, machine: t.machine, session: t.session, pane: t.pane, persona: t.persona, typedTurn: typed[it.Seq]}
		kept, ok := newOwnerScanned(line, nil, maxWords)
		if !ok {
			continue // tool results and other non-rows are not retained and get no gap
		}
		kept.late = late
		n := ownerLineBytes(kept, retain.limit)
		target := s.kept
		if target == nil {
			// A copy of its own, made only for a session that yields a line, so that kept lines pin only the targets
			// of such sessions, never the read's state array.
			target = new(ownerTarget)
			*target = s.target
			n += ownerSize(*target, retain.limit)
		}
		if !sc.keep(retain, n, prune) {
			return
		}
		kept.target, s.kept = target, target
		sc.lines = append(sc.lines, kept)
	}
	s.done = reached || !page.HasMore || len(page.Items) == 0 || first <= 1 || (s.before > 0 && first >= s.before)
	s.before = first
}

// keep charges n retained bytes. When the cap is reached it prunes once and tries again; false, with the read
// limited, when even that does not make room.
func (sc *ownerScan) keep(retain *ownerRetain, n int, prune func()) bool {
	if retain.charge(n) {
		return true
	}
	prune()
	if !sc.limited && retain.charge(n) {
		return true
	}
	sc.limited = true
	return false
}

// newOwnerScanned judges an owner line once, as it is read: its verdict, the record words and the sender runs are
// taken from all of its words, and only those and the line's identity are kept: never the raw item, images, tool
// results or views. A line whose words exceed maxWords keeps only a prefix of them (for the caller's anchored Agent
// prefix) and its row text clipped as every row's is; it is neither skipped nor a gap. false: no row.
func newOwnerScanned(line ownerLine, target *ownerTarget, maxWords int) (ownerScanned, bool) {
	v := judgeOwnerLine(line)
	if v.skip {
		return ownerScanned{}, false
	}
	l := ownerScanned{target: target, item: line.item.ID, seq: line.item.Seq, at: line.item.TS,
		machine: line.machine, session: line.session, pane: line.pane, persona: line.persona}
	if v.source == ownerSourceTyped || v.source == ownerSourceRoute {
		l.record = ownerRecordWords(v.words)
		l.windows, l.lookback = ownerWindows(v.words)
	}
	large := maxWords > 0 && len(v.words) > maxWords
	if large {
		v.words = strings.ToValidUTF8(v.words[:min(len(v.words), ownerEvidenceMax)], "")
	}
	// Cloned so that no retained string pins the page's decoded text; a short line's row text is its words, kept once.
	// why is a constant or a string built for it.
	words := strings.Clone(v.words)
	if v.text == v.words {
		v.text = words
	} else {
		v.text = strings.Clone(v.text)
	}
	v.words, v.ownText = words, strings.Clone(v.ownText)
	v.spoken = slices.Clone(v.spoken)
	for i, s := range v.spoken {
		if large {
			s = textfmt.Clip(s, ownerTextMax)
		}
		v.spoken[i] = strings.Clone(s)
	}
	l.verdict = v
	return l, true
}

// ownerLineBytes is what one kept line is charged: its own storage and one more element for the slice it grows. Its
// target is shared by every line of its session and charged once with the first of them.
func ownerLineBytes(l ownerScanned, limit int) int {
	l.target = nil
	return ownerSize(l, limit) + int(reflect.TypeFor[ownerScanned]().Size())
}

// readGaps names every session the read did not finish, with the one reason that stopped it, in unread (nothing read)
// or incomplete (read part of the way). A computer none of whose sessions was read is listed once, with its reasons.
func (sc *ownerScan) readGaps(states []ownerReadState, used map[string]int, pages int) {
	type counts struct {
		total, failed, largePage, budget, retained int
		name                                       string
	}
	machines := map[string]counts{}
	for _, s := range states {
		t := s.target
		c := machines[t.machine]
		c.total++
		c.name = t.machineName
		where := t.machineName + " / " + t.title + " (" + t.session + "): "
		// The retained-result limit is named only for a session it stopped: one it cut inside a page, one whose
		// scheduled page was never consumed, or one whose computer still had pages left. Otherwise the page budget had
		// already ended it.
		retained := sc.limited && (s.cut || s.pending || used[t.machine] < pages)
		why := ""
		switch {
		case s.pageTooLarge:
			if s.pages == 0 {
				c.largePage++
				why = "not read (a page larger than the read limit was skipped)"
			} else {
				why = "not read back to the window's start (a page larger than the read limit was skipped)"
			}
		case s.err != nil:
			why = s.err.Error()
			if s.pages == 0 {
				c.failed++
			}
		case !s.done && retained:
			if s.pages == 0 {
				c.retained++
				why = "not read (the retained-result limit ran out first)"
			} else {
				why = "not read back to the window's start (the retained-result limit ran out)"
			}
		case !s.done:
			if s.pages == 0 {
				c.budget++
				why = "not read (the read's time or page budget ran out first)"
			} else {
				why = "not read back to the window's start (the read's time or page budget ran out)"
			}
		}
		if why != "" {
			gap := ownerGap{machine: t.machine, text: where + why}
			if s.pages == 0 {
				sc.unread = append(sc.unread, gap)
			} else {
				sc.incomplete = append(sc.incomplete, gap)
			}
		}
		machines[t.machine] = c
	}
	for m, c := range machines {
		if c.failed+c.largePage+c.budget+c.retained != c.total {
			continue
		}
		kept := sc.unread[:0]
		for _, gap := range sc.unread {
			if gap.machine != m {
				kept = append(kept, gap)
			}
		}
		sc.unread = kept
		var why string
		switch c.total {
		case c.failed:
			why = "every read failed"
		case c.largePage:
			why = "not read (a page larger than the read limit was skipped)"
		case c.budget:
			why = "not read (the read's time or page budget ran out first)"
		case c.retained:
			why = "not read (the retained-result limit ran out first)"
		default:
			var parts []string
			for _, p := range []struct {
				n    int
				what string
			}{
				{c.failed, "failed"},
				{c.largePage, "had a page larger than the read limit"},
				{c.budget, "were not reached before the read's time or page budget ran out"},
				{c.retained, "were not reached before the retained-result limit ran out"},
			} {
				if p.n > 0 {
					parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
				}
			}
			why = "no session could be read (" + strings.Join(parts, "; ") + ")"
		}
		sc.unread = append(sc.unread, ownerGap{machine: m, text: c.name + ": " + why})
	}
}

// ownerSize conservatively counts backing storage, including fields omitted from JSON, without marshaling another copy.
// Time's location is shared clock metadata, not scan-owned data. Stop counting as soon as the caller's limit is exceeded.
func ownerSize(value any, limit int) int {
	var size func(reflect.Value) int
	size = func(v reflect.Value) int {
		if !v.IsValid() {
			return 0
		}
		n := int(v.Type().Size())
		if v.Type() == reflect.TypeFor[time.Time]() {
			return n
		}
		switch v.Kind() {
		case reflect.String:
			n += v.Len()
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				n += size(v.Elem())
			}
		case reflect.Slice:
			n += (v.Cap() - v.Len()) * int(v.Type().Elem().Size())
			fallthrough
		case reflect.Array:
			for i := 0; i < v.Len() && n <= limit; i++ {
				n += size(v.Index(i))
			}
		case reflect.Struct:
			for i := 0; i < v.NumField() && n <= limit; i++ {
				n += size(v.Field(i))
			}
		case reflect.Map:
			it := v.MapRange()
			for n <= limit && it.Next() {
				n += 32 + size(it.Key()) + size(it.Value())
			}
		}
		return n
	}
	return size(reflect.ValueOf(value))
}

// The online pruning below rests on one property of session.items: a session is read from its newest page back, so
// every item of a later page is older than every item already read from that session (its oldestTS), while the
// items of the page being consumed are at most as new as that page's newest item. A call can prove only a line at or
// after its own time, so a pending call no open session can still yield such a line for is dropped once every line
// read so far has been matched against it.

// ownerCallBytes is what one pending call is charged: its storage, twice for the slice it grows.
func ownerCallBytes(c ownerCall, limit int) int { return 2 * ownerSize(c, limit) }

// ownerProofBytes is what one kept proof is charged: its entry in the proof map, key included, twice for growth.
func ownerProofBytes(id string, c ownerCall) int {
	return 2 * (32 + len(id) + ownerSize(c, ownerRetainBytes))
}

// due says whether enough calls arrived since the last refresh to prune: at least ownerEvidencePruneEvery, and at
// least as many as a prune's fixed work (the pending calls it filters, the sessions whose frontiers it finds, the
// candidate lines it merges), so the work of all prunes stays linear in the calls read. The retained cap prunes
// sooner when it is reached.
func (e *ownerEvidence) due() bool {
	return len(e.calls)-e.sorted >= max(ownerEvidencePruneEvery, e.sorted, e.sessions, len(e.byTime))
}

// mergeFresh sorts the calls read since the last refresh into the pending ones and returns them in order.
func (e *ownerEvidence) mergeFresh() []ownerCall {
	fresh := e.calls[e.sorted:]
	if len(fresh) == 0 {
		return nil
	}
	slices.SortStableFunc(fresh, ownerCallCmp)
	e.work += len(fresh)
	if e.sorted == 0 || !ownerCallLess(fresh[0], e.calls[e.sorted-1]) {
		e.sorted = len(e.calls)
		return fresh
	}
	out := slices.Clone(fresh)
	e.work += len(e.calls)
	i, j := e.sorted-1, len(out)-1
	for k := len(e.calls) - 1; j >= 0; k-- {
		if i >= 0 && ownerCallLess(out[j], e.calls[i]) {
			e.calls[k] = e.calls[i]
			i--
		} else {
			e.calls[k] = out[j]
			j--
		}
	}
	e.sorted = len(e.calls)
	return out
}

// refresh brings every candidate line's proof up to date with the pending calls, comparing only what is new since the
// last refresh: the lines read since then against every pending call, and the calls read since then against the
// earlier lines in their time range. charge, when set, is told the proof map's change in bytes.
func (e *ownerEvidence) refresh(lines []ownerScanned, charge func(int)) {
	fresh := e.mergeFresh()
	older := len(e.byTime)
	for i := e.seen; i < len(lines); i++ {
		l := &lines[i]
		if len(l.windows) == 0 {
			continue
		}
		if c, ok := e.senderBy(l.windows, l.lookback, l.at, l.machine, l.session); ok {
			e.offer(l.id(), c, charge)
		}
		e.byTime = append(e.byTime, i)
	}
	old := e.byTime[:older]
	for _, c := range fresh {
		lo := sort.Search(len(old), func(k int) bool { return !lines[old[k]].at.Before(c.at) })
		for _, i := range old[lo:] {
			l := &lines[i]
			if l.at.After(c.at.Add(ownerMaxLookback)) {
				break
			}
			e.work++
			if c.at.Before(l.at.Add(-l.lookback)) || (c.machine == l.machine && c.session == l.session) {
				continue
			}
			if ownerCarries(c.words, l.windows) {
				e.offer(l.id(), c, charge)
			}
		}
	}
	if newer := e.byTime[older:]; len(newer) > 0 {
		byTS := func(a, b int) int { return lines[a].at.Compare(lines[b].at) }
		slices.SortStableFunc(newer, byTS)
		e.work += len(newer)
		if older > 0 && byTS(newer[0], old[older-1]) < 0 {
			e.work += len(e.byTime)
			merged := make([]int, 0, len(e.byTime))
			i, j := 0, 0
			for i < len(old) || j < len(newer) {
				if j == len(newer) || (i < len(old) && byTS(old[i], newer[j]) <= 0) {
					merged = append(merged, old[i])
					i++
				} else {
					merged = append(merged, newer[j])
					j++
				}
			}
			e.byTime = merged
		}
	}
	e.seen = len(lines)
}

// offer keeps c as line id's proof when it is later, under the sender's total order, than the proof kept so far.
func (e *ownerEvidence) offer(id string, c ownerCall, charge func(int)) {
	if e.proofs == nil {
		e.proofs = map[string]ownerCall{}
	}
	c.words = ""
	old, exists := e.proofs[id]
	if exists && !ownerCallProofLess(old, c) {
		return
	}
	if charge != nil {
		n := ownerProofBytes(id, c)
		if exists {
			n -= ownerProofBytes(id, old)
		}
		charge(n)
	}
	e.proofs[id] = c
}

// ownerFrontier is the newest a line an open session may still yield can be, plus ownerFrontierSlack: its oldest item
// so far, or the newest item of the page it is consuming when that is later; before anything of it with a time was
// read, the time its session list says it last changed; unbounded (inf) when not even that is known.
type ownerFrontier struct {
	at               time.Time
	inf, ok          bool
	machine, session string
}

// newer says whether f bounds later lines than o does.
func (f ownerFrontier) newer(o ownerFrontier) bool {
	switch {
	case !f.ok:
		return false
	case !o.ok:
		return true
	case f.inf != o.inf:
		return f.inf
	}
	return f.at.After(o.at)
}

// ownerFrontiers are the two newest frontiers of the open sessions: a call's own session cannot use it, so the newest
// frontier of another session is the first of these two that is not the call's.
type ownerFrontiers [2]ownerFrontier

// ownerFrontiersOf finds them in one pass and notes each open session's lowest bounded frontier so far as assumed. A
// session is open until it is done, failed or stopped at an oversized page; a computer's spent page budget closes it
// only when no scheduled page of it is still waiting to be consumed. A Persona conversation is left out: its lines are the owner's app's and
// never looked up by a sender's call.
func ownerFrontiersOf(states []ownerReadState, used map[string]int, pageLimit int) ownerFrontiers {
	var top ownerFrontiers
	for i := range states {
		s := &states[i]
		if s.target.persona || s.done || s.err != nil || s.pageTooLarge || (used[s.target.machine] >= pageLimit && !s.pending) {
			continue
		}
		at := s.oldestTS
		if s.reading && s.pageNewest.After(at) {
			at = s.pageNewest
		}
		if at.IsZero() {
			at = s.target.updated
		}
		if !at.IsZero() {
			at = at.Add(ownerFrontierSlack)
			// The lowest bounded frontier any prune assumed: a later, higher one (the page being read) does not
			// undo what an earlier prune already let go on the lower one.
			if s.assumed.IsZero() || at.Before(s.assumed) {
				s.assumed = at
			}
		}
		f := ownerFrontier{at: at, inf: at.IsZero(), ok: true, machine: s.target.machine, session: s.target.session}
		switch {
		case f.newer(top[0]):
			top[1], top[0] = top[0], f
		case f.newer(top[1]):
			top[1] = f
		}
	}
	return top
}

// needs says whether a line some open session other than c's may still yield can be at or after c's time.
func (top ownerFrontiers) needs(c ownerCall) bool {
	f := top[0]
	if f.ok && f.machine == c.machine && f.session == c.session {
		f = top[1]
	}
	return f.ok && (f.inf || !f.at.Before(c.at))
}

// prune refreshes the proofs of every line read so far, then drops the pending calls no future line can use, in
// O(sessions + pending calls) after the refresh. The dropped calls' storage is cleared, not just resliced away, and a
// slice left mostly empty is replaced by a smaller one.
func (e *ownerEvidence) prune(lines []ownerScanned, states []ownerReadState, used map[string]int, pageLimit int, retain *ownerRetain) {
	e.refresh(lines, retain.force)
	top := ownerFrontiersOf(states, used, pageLimit)
	e.work += len(states) + len(e.calls)
	kept := e.calls[:0]
	for _, c := range e.calls {
		if top.needs(c) {
			kept = append(kept, c)
		} else {
			retain.force(-ownerCallBytes(c, retain.limit))
		}
	}
	clear(e.calls[len(kept):])
	if cap(kept) > 4*max(len(kept), ownerEvidencePruneEvery) {
		kept = append(make([]ownerCall, 0, 2*len(kept)), kept...)
	}
	e.calls, e.sorted = kept, len(kept)
}

// compact finishes the online pruning: every candidate keeps its latest proof and pending argument words are gone.
func (e *ownerEvidence) compact(lines []ownerScanned) {
	e.refresh(lines, nil)
	if e.proofs == nil {
		e.proofs = map[string]ownerCall{}
	}
	e.calls, e.sorted, e.seen, e.byTime, e.sessions = nil, 0, 0, nil, 0
}

// ownerCallProofLess orders two possible proofs by time and identity, never by their now-empty argument words.
func ownerCallProofLess(a, b ownerCall) bool {
	if !a.at.Equal(b.at) {
		return a.at.Before(b.at)
	}
	for _, pair := range [][2]string{{a.machine, b.machine}, {a.session, b.session}, {a.name, b.name}, {a.who, b.who}} {
		if pair[0] != pair[1] {
			return pair[0] < pair[1]
		}
	}
	return false
}

// ownerCallLess orders equal-time calls by their identity too, never by which reader finished first.
func ownerCallLess(a, b ownerCall) bool {
	if !a.at.Equal(b.at) {
		return a.at.Before(b.at)
	}
	for _, pair := range [][2]string{{a.machine, b.machine}, {a.session, b.session}, {a.name, b.name}, {a.who, b.who}, {a.words, b.words}} {
		if pair[0] != pair[1] {
			return pair[0] < pair[1]
		}
	}
	return false
}

// ownerCallCmp is ownerCallLess as a comparison.
func ownerCallCmp(a, b ownerCall) int {
	switch {
	case ownerCallLess(a, b):
		return -1
	case ownerCallLess(b, a):
		return 1
	}
	return 0
}

// proof is the latest call proving l: the kept proof once the read is compacted, else a search of the sorted calls.
func (e *ownerEvidence) proof(words string, l ownerLine) (ownerCall, bool) {
	if e.proofs != nil {
		c, ok := e.proofs[ownerLineID(l)]
		return c, ok
	}
	return e.sender(words, l.item.TS, l.machine, l.session)
}
