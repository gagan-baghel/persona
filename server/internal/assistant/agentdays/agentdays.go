// Package agentdays is what the Agents did on a day, read from their own conversations, for the weekly review's day
// digest (#23224): each turn an Agent ended in the window and the last reply it
// wrote in that turn, or its closeout's account when it wrote one. It makes no model call of its own: the digest
// condenses the day's lines in the one call it makes per day, where the per-turn triage would make one per turn.
//
// A busy day stays readable: the latest few turns of each Agent, taken one round at a time across the Agents so every
// Agent that worked appears, each line clipped, the day's lines capped in number and in bytes. The Agents are the
// computers' Agent sessions the assistant's host lists (no assistant conversation, subagent or deleted session) less
// any that works in a space, Health among them; a computer that cannot be reached is not read.
//
//persona:layer application
package agentdays

import (
	"context"
	"errors"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	turnsPerAgent = 4        // the latest turns of one Agent a day keeps
	lineRunes     = 300      // the most of one turn's line
	dayBytes      = 24 << 10 // the most of a day's lines together, as the digest reads a day's chats
	pageSize      = 500      // items per session.items page
	pageBudget    = 1500     // pages one day's reading takes at most, across the Agents
	readers       = 4        // sessions read at once
	readTimeout   = 3 * time.Minute
	callTimeout   = 30 * time.Second
	turnEndKind   = "turn_duration" // the item a transcript gives each turn's end (Claude Code and Codex)
)

// Host is what the reading goes through: the assistant's shared base (the computers, the calls to their nodes, the
// log) and the computers' Agent sessions.
type Host interface {
	platform.Base
	// AgentSessions are a computer's Agent sessions changed since since: no assistant conversation, subagent,
	// placeholder or deleted session.
	AgentSessions(machine string, since time.Time) []proto.Session
}

// Reader reads the Agents' days over its host. The zero Reader is not one: New makes it.
type Reader struct{ host Host }

// New is a Reader over h.
func New(h Host) *Reader { return &Reader{host: h} }

// turn is one turn an Agent ended: when, and what it said it did.
type turn struct {
	at   time.Time
	line string
}

// agent is one Agent session and the turns it ended in the window, oldest first.
type agent struct {
	name, dir string
	turns     []turn
}

type conclusion struct {
	At               time.Time
	Agent, Dir, Line string
}

// Lines are the turns the Agents ended in [from, to), at most limit, oldest first.
func (r *Reader) Lines(ctx context.Context, from, to time.Time, limit int) []conclusion {
	lines, _, _ := r.Read(ctx, from, to, limit, nil)
	return lines
}

func (r *Reader) Read(ctx context.Context, from, to time.Time, limit int, visible func(context.Context, proto.Session) bool) ([]conclusion, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var sessions []struct {
		machine string
		c       proto.Session
	}
	devices := r.host.DeviceList(ctx)
	unreachable := 0
	for _, d := range devices {
		if !d.Reachable {
			unreachable++
			r.host.Logf("assistant: weekly review: %s cannot be reached: its Agents' day is not read", d.ID)
			continue
		}
		for _, c := range r.host.AgentSessions(d.ID, from) {
			if c.Space == "" && identity.SpaceAt(c.Cwd) == "" && (visible == nil || visible(ctx, c)) {
				sessions = append(sessions, struct {
					machine string
					c       proto.Session
				}{d.ID, c})
			}
		}
	}
	if unreachable > 0 && unreachable == len(devices) {
		return nil, false, errors.New("no reachable Agent computers")
	}
	var (
		mu     sync.Mutex
		agents []agent
		budget atomic.Int64
		failed atomic.Bool
		wg     sync.WaitGroup
	)
	budget.Store(pageBudget)
	work := make(chan int)
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				s := sessions[i]
				items, err := r.read(ctx, s.machine, s.c.SessionID, from, &budget)
				if err != nil {
					failed.Store(true)
					r.host.Logf("assistant: weekly review: read an Agent's day on %s: %v", s.machine, err)
				}
				turns := turnsOf(items, from, to, s.c.Status != proto.StatusWorking)
				if len(turns) == 0 {
					continue
				}
				mu.Lock()
				agents = append(agents, agent{name: agentName(s.c), dir: s.c.Cwd, turns: turns})
				mu.Unlock()
			}
		}()
	}
	for i := range sessions {
		work <- i
	}
	close(work)
	wg.Wait()
	lines := pick(agents, limit)
	total := 0
	for _, session := range agents {
		total += len(session.turns)
	}
	err := ctx.Err()
	if failed.Load() && err == nil {
		err = errors.New("could not read an Agent session")
	}
	return lines, unreachable > 0 || len(lines) < total || budget.Load() < 0, err
}

type pageRequest struct {
	SessionID  string `json:"session_id"`
	Limit      int    `json:"limit"`
	LazyImages bool   `json:"lazy_images"`
	BeforeSeq  int    `json:"before_seq,omitempty"`
}

// read is a session's items from its latest page back to the first page that reaches before from, oldest first.
func (r *Reader) read(ctx context.Context, machine, session string, from time.Time, budget *atomic.Int64) ([]proto.Item, error) {
	var pages [][]proto.Item
	before := 0
	for {
		if ctx.Err() != nil || budget.Add(-1) < 0 {
			break
		}
		params := pageRequest{SessionID: session, Limit: pageSize, LazyImages: true, BeforeSeq: before}
		var page struct {
			Items   []proto.Item `json:"items"`
			HasMore bool         `json:"has_more"`
		}
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		err := r.host.Call(cctx, machine, assistantwire.DeviceSessionItems, params, &page)
		cancel()
		if err != nil {
			return flatten(pages), err
		}
		pages = append(pages, page.Items)
		first, reached := 0, false
		for _, it := range page.Items {
			if first == 0 || it.Seq < first {
				first = it.Seq
			}
			if !it.TS.IsZero() && it.TS.Before(from) {
				reached = true
			}
		}
		if reached || !page.HasMore || len(page.Items) == 0 || first <= 1 || (before > 0 && first >= before) {
			break
		}
		before = first
	}
	return flatten(pages), nil
}

// flatten is pages read newest first as one list, oldest first.
func flatten(pages [][]proto.Item) []proto.Item {
	var out []proto.Item
	for i := len(pages) - 1; i >= 0; i-- {
		out = append(out, pages[i]...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// turnsOf are the turns items (a session's, oldest first) show ending in [from, to), with what the Agent said it did.
// A turn ends at its turn-end marker or, for a runtime that writes none, at the next typed line; with idle set (the
// session is not working), a turn still open at the end of the items has ended with its last reply. A turn's line is
// its last reply that is not progress narration (the last narration when there is no other), or its closeout's
// account; a turn with no reply has none.
func turnsOf(items []proto.Item, from, to time.Time, idle bool) []turn {
	var out []turn
	var reply, narration *proto.Item
	end := func(at time.Time) {
		it := reply
		if it == nil {
			it = narration
		}
		if it != nil && !at.IsZero() && !at.Before(from) && at.Before(to) {
			if line := lineOf(it.Text); line != "" {
				out = append(out, turn{at: at, line: line})
			}
		}
		reply, narration = nil, nil
	}
	for i := range items {
		it := &items[i]
		switch {
		case it.Kind == turnEndKind:
			end(it.TS)
		case it.Role == "user" && it.Kind == proto.KindText && (reply != nil || narration != nil):
			if reply != nil {
				end(reply.TS)
			} else {
				end(narration.TS)
			}
		case it.Role == "assistant" && it.Kind == proto.KindText && !it.IsError && strings.TrimSpace(it.Text) != "":
			if it.Narration {
				narration = it
			} else {
				reply = it
			}
		}
	}
	if idle {
		if reply != nil {
			end(reply.TS)
		} else if narration != nil {
			end(narration.TS)
		}
	}
	return out
}

// lineOf is what a turn's reply says it did: its closeout's status and did lines when it has one, else its words, on
// one line, clipped to lineRunes.
func lineOf(reply string) string {
	if c, _, ok := closeout.Parse(reply); ok && len(c.Did) > 0 {
		line := strings.Join(c.Did, " ")
		if c.Status != proto.CloseoutDone {
			line = string(c.Status) + ": " + line
		}
		return textfmt.Clip(strings.Join(strings.Fields(line), " "), lineRunes)
	}
	return textfmt.Clip(strings.Join(strings.Fields(reply), " "), lineRunes)
}

// agentName is the session's own title, "" when it has none (the node then gives the directory's name or Claude
// Code's default).
func agentName(c proto.Session) string {
	if t := strings.TrimSpace(c.Title); t != "" && t != "Claude Code" && t != cwdBase(c.Cwd) {
		return t
	}
	return ""
}

func cwdBase(cwd string) string {
	if cwd == "" {
		return ""
	}
	if proto.WindowsPath(cwd) {
		clean := proto.NodeClean(cwd)
		if strings.HasSuffix(clean, `\`) {
			return `\`
		}
		return path.Base(strings.ReplaceAll(clean, `\`, "/"))
	}
	return path.Base(cwd)
}

// pick takes the latest turnsPerAgent turns of each Agent, one round at a time across the Agents (the latest turn of
// each first), until limit lines or dayBytes, and gives them oldest first.
func pick(agents []agent, limit int) []conclusion {
	sort.SliceStable(agents, func(i, j int) bool {
		a, b := agents[i].turns, agents[j].turns
		return a[len(a)-1].at.After(b[len(b)-1].at)
	})
	var out []conclusion
	used := 0
	for round := 0; round < turnsPerAgent; round++ {
		for _, a := range agents {
			k := len(a.turns) - 1 - round
			if k < 0 {
				continue
			}
			t := a.turns[k]
			if len(out) >= limit || used+len(t.line) > dayBytes {
				return sorted(out)
			}
			used += len(t.line)
			out = append(out, conclusion{At: t.at, Agent: a.name, Dir: a.dir, Line: t.line})
		}
	}
	return sorted(out)
}

func sorted(lines []conclusion) []conclusion {
	slices.SortStableFunc(lines, func(a, b conclusion) int { return a.At.Compare(b.At) })
	return lines
}
