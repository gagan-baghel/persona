package kb

import (
	"os"
	"slices"
	"strings"
	"time"
)

// compressWindow is how far one compression reads into a chat's pending messages. One call reads at most
// compressInput bytes of them; a chat that has more (the pacing lets fewer than chat_min_lines long messages wait up to
// chat_min_interval, a flood can bring more than that between two rounds, and a late message or a reaction to an old
// one reopens the coverage back to it) is compressed oldest first in as many calls as it takes, so every pending
// message reaches a summary. The calls go on at once (Chat.CompressMore) only through the backlog there was when the
// first of them read (bound, kept as Chat.CompressUntil): what is written from bound on waits for the pacing, as any
// news does, so a chat that keeps getting long messages is not compressed at every round. The zero window read them all.
type compressWindow struct {
	bound time.Time // where the backlog this window reads ends: the messages from it on are left for the pacing
	until time.Time // where the messages left start: the coverage boundary after this window
	rest  int       // the messages left before bound: the next window goes on with them at once
	after int       // the messages from bound on
}

// readPending returns the messages written at or after t and before bound (minute precision, as stored), oldest first,
// at most max bytes of them in whole minutes. A zero bound is the first window of a backlog: it reads up to the newest
// minute written, and the window says where that backlog ends (compressWindow.bound) for the windows that go on.
//
// The minutes are read in time order, not in the order the day file holds them: a message that came late is written
// after newer ones, and a window that stopped at its minute by position would start there next time and stop there
// again. The window stops before the first minute that does not fit, so the next read starts at that minute, past every
// minute read: each window gets further. A first minute longer than max on its own is kept cut to its newest max bytes
// (cutTail, as a first compression's long history is), and the next read starts after it. Nothing from t on is passed
// over: coverage reopened far back is read again from there, in as many windows as it takes.
func (s *Store) readPending(chatID string, t, bound time.Time, max int) (string, compressWindow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, readErr := s.settleChatLocked(chatID)
	zone := s.chatReadZoneLocked(chatID)
	from := t.In(zone).Format("2006-01-02")
	days, err := s.messageDays(chatID)
	if readErr == nil {
		readErr = err
	}
	var groups []minuteGroup
	for _, day := range days {
		if day < from {
			continue
		}
		raw, err := os.ReadFile(s.path(KindChat, chatID, "messages", day+".md"))
		if err != nil {
			if readErr == nil {
				readErr = err
			}
			continue
		}
		block := sinceDay(string(raw), day, zone, t)
		groups = append(groups, dayMinutes(strings.TrimPrefix(block, "## "+day+"\n"), day, zone)...)
	}
	w := compressWindow{bound: bound}
	if w.bound.IsZero() {
		for _, g := range groups {
			if g.at.After(w.bound) {
				w.bound = g.at
			}
		}
		w.bound = w.bound.Add(time.Minute)
	}
	left := 0 // the messages before bound not read yet
	for i, g := range groups {
		if !g.at.IsZero() && !g.at.Before(w.bound) {
			for _, later := range groups[i:] { // the minutes are in time order: the rest are from bound on too
				w.after += later.messages
			}
			groups = groups[:i]
			break
		}
		left += g.messages
	}
	var b strings.Builder
	open, timed := "", false // timed: the window holds a minute with a time
	for _, g := range groups {
		add := g.text
		if g.day != open {
			add = "## " + g.day + "\n" + add
		}
		switch {
		case b.Len()+len(add) <= max || g.at.IsZero():
			// fits, or has no time to stop at: an untimed line goes with the window
		case !timed:
			// one minute longer than a whole call, alone or after untimed lines (which every read of their day takes
			// again, so stopping here would read the same again): its newest part, and the next read starts after it
			w.until, w.rest = g.at.Add(time.Minute), left-g.messages
			return cutTail(b.String()+add, max), w.ended(), readErr
		default:
			w.until, w.rest = g.at, left
			return b.String(), w, readErr
		}
		b.WriteString(add)
		open, timed = g.day, timed || !g.at.IsZero()
		left -= g.messages
	}
	return b.String(), w.ended(), readErr
}

// ended is w once it has read every message before its bound: the messages left, if any, start at the bound.
func (w compressWindow) ended() compressWindow {
	if w.rest == 0 {
		w.until = time.Time{}
		if w.after > 0 {
			w.until = w.bound
		}
	}
	return w
}

// minuteGroup is the messages of one day block written in one minute ("HH:MM"), with their continuation lines.
type minuteGroup struct {
	minute   string
	text     string
	messages int
	day      string    // the day block's date (dayMinutes)
	at       time.Time // the minute, in the chat's zone; zero for lines without a time (dayMinutes)
}

// dayMinutes is a day block's minutes (minuteGroups) in time order, each minute once: the lines of a minute the file
// holds in more than one place (a message that came late, written after newer ones) are joined in file order. Lines
// without a time stay first, where a block that starts with them has them.
func dayMinutes(lines, day string, zone *time.Location) []minuteGroup {
	groups := minuteGroups(lines)
	for i := range groups {
		groups[i].day = day
		if at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+groups[i].minute, zone); err == nil {
			groups[i].at = at
		}
	}
	slices.SortStableFunc(groups, func(a, b minuteGroup) int { return a.at.Compare(b.at) })
	out := groups[:0]
	for _, g := range groups {
		if n := len(out); n > 0 && !g.at.IsZero() && g.at.Equal(out[n-1].at) {
			out[n-1].text += g.text
			out[n-1].messages += g.messages
			continue
		}
		out = append(out, g)
	}
	return out
}

// minuteGroups splits a day block's lines (sinceDay, without its "## " line) into its minutes, in file order. A message
// line without a time ("- " shorter than a time) goes with the minute before it. Each group is a slice of lines, not a
// copy built line by line (a long paste would be copied again per line).
func minuteGroups(lines string) []minuteGroup {
	var out []minuteGroup
	start := 0
	for at := 0; at < len(lines); {
		end := strings.IndexByte(lines[at:], '\n') + 1
		if end == 0 {
			end = len(lines) - at
		}
		l := lines[at : at+end]
		isMsg := strings.HasPrefix(l, "- ")
		minute := ""
		if isMsg && len(l) >= 7 {
			minute = l[2:7]
		}
		if len(out) == 0 || isMsg && minute != "" && minute != out[len(out)-1].minute {
			if len(out) > 0 {
				out[len(out)-1].text = lines[start:at]
			}
			out = append(out, minuteGroup{minute: minute})
			start = at
		}
		if isMsg {
			out[len(out)-1].messages++
		}
		at += end
	}
	if len(out) > 0 {
		out[len(out)-1].text = lines[start:]
	}
	return out
}
