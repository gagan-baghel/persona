package minutesalgo

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Times is when each line, photo and shared artifact of lines is, by its number.
type Times struct{ line, photo, artifact map[int]float64 }

// TimesOf builds the time index for lines: a photo line is keyed by its photo
// number, an artifact line by its artifact number, otherwise by its line number.
func TimesOf(lines []Line) Times {
	t := Times{line: map[int]float64{}, photo: map[int]float64{}, artifact: map[int]float64{}}
	for _, l := range lines {
		switch {
		case l.Photo > 0:
			t.photo[l.Photo] = l.At
		case l.Artifact > 0:
			t.artifact[l.Artifact] = l.At
		default:
			t.line[l.N] = l.At
		}
	}
	return t
}

// At is when what an item cites is, as buildMinutes resolves it (a photo, else a
// line, else an artifact).
func (t Times) At(line, photo, artifact int) (float64, bool) {
	if sec, ok := t.photo[photo]; ok && photo > 0 {
		return sec, true
	}
	if sec, ok := t.line[line]; ok {
		return sec, true
	}
	if sec, ok := t.artifact[artifact]; ok && artifact > 0 {
		return sec, true
	}
	return 0, false
}

// Cited is when each item of a cites something of t, debates included; latest is
// the last of them (-1 none).
func (t Times) Cited(a Answer) (times []float64, latest float64) {
	latest = -1
	add := func(sec float64, ok bool) {
		if ok {
			times = append(times, sec)
			latest = max(latest, sec)
		}
	}
	for _, tp := range a.Topics {
		for _, x := range tp.Points {
			add(t.At(x.Line, x.Photo, x.Artifact))
		}
		for _, x := range tp.Decisions {
			add(t.At(x.Line, x.Photo, x.Artifact))
		}
	}
	for _, x := range a.Points {
		add(t.At(x.Line, x.Photo, x.Artifact))
	}
	for _, x := range a.Decisions {
		add(t.At(x.Line, x.Photo, x.Artifact))
	}
	for _, x := range a.Actions {
		add(t.At(x.Line, x.Photo, x.Artifact))
	}
	for _, x := range a.Open {
		add(t.At(x.Line, x.Photo, x.Artifact))
	}
	for _, d := range a.Debates {
		for _, p := range d.Positions {
			add(t.At(p.Line, 0, 0))
		}
		if o := d.Outcome; o != nil {
			add(t.At(o.Line, 0, 0))
		}
	}
	return times, latest
}

// PartTail is the lines of a part after the last one its answer cites, when they
// last PartTailSeconds or more and hold at least 1/PartTailShare of the part's
// text; nil otherwise. A model that stopped there is asked again for them.
func PartTail(lines []Line, a Answer) []Line {
	if len(lines) < 2 {
		return nil
	}
	_, latest := TimesOf(lines).Cited(a)
	if latest < 0 {
		return nil // nothing cited at all: the answer is what it is
	}
	i := slices.IndexFunc(lines, func(l Line) bool { return l.At > latest })
	if i < 1 || lines[len(lines)-1].At-lines[i].At < PartTailSeconds {
		return nil
	}
	all, tail := 0, 0
	for j, l := range lines {
		w := LineWeight(l)
		all += w
		if j >= i {
			tail += w
		}
	}
	if tail*PartTailShare < all {
		return nil
	}
	return lines[i:]
}

// CoverParts adds to merged, the merging call's answer, the parts' own items in
// each CoverWindow of the meeting the parts cite something in and merged cites
// nothing in (counting only what it cites of read, the lines the notes carried),
// and those the merging call never read (the per-part cap left them out), with
// the lines they cite added to read. A point the merged answer has in about the
// same words stays out. A point or decision joins the merged topic titled as its
// part's topic, else a topic of their own while the summary card has room for one
// (Topics titles of topics that keep an item, as BuildOverview counts them; in
// the group of the merged topic closest in time when the merged topics are
// grouped), else the titled topic closest in time; one from a part answered in
// the old shape (no topics) joins the closest one. A decision or open question
// the merged answer has in about the same words is left out (SameText), and so is
// an action for the same person or for nobody named; the same task for two people
// is two actions. The items keep their part's words and marks.
func CoverParts(merged Answer, read []Line, parts []Part) (Answer, []Line, []Gap) {
	read = slices.Clip(read) // what it adds never lands in the caller's array
	readTimes := TimesOf(read)
	mergedAt, _ := readTimes.Cited(merged)
	covered := map[int]bool{}
	for _, sec := range mergedAt {
		covered[CoverSlot(sec)] = true
	}
	// due: an item at sec citing these is to be kept from its part when its stretch is bare, or when the merging call
	// never read it (the per-part cap left out every note citing it), so nothing in the merged answer can stand for it.
	noted := TimesOf(read)
	due := func(sec float64, c Citation) bool {
		if !covered[CoverSlot(sec)] {
			return true
		}
		_, seen := noted.At(c.Line, c.Photo, c.Artifact)
		return !seen
	}

	// The merged answer's topics with when their items kept are, so a kept item can join the closest one.
	type topicAt struct {
		title, group string
		at           []float64
	}
	var topics []topicAt
	for _, tp := range merged.Topics {
		t := topicAt{title: CardLine(tp.Title, TopicRunes), group: CardLine(tp.Group, GroupRunes)}
		for _, x := range tp.Points {
			if sec, ok := readTimes.At(x.Line, x.Photo, x.Artifact); ok {
				t.at = append(t.at, sec)
			}
		}
		for _, x := range tp.Decisions {
			if sec, ok := readTimes.At(x.Line, x.Photo, x.Artifact); ok {
				t.at = append(t.at, sec)
			}
		}
		topics = append(topics, t)
	}
	// counted is the titles (any case) of the topics that keep an item; grouped: every such topic names a group.
	counted, grouped := map[string]bool{}, false
	for _, t := range topics {
		if len(t.at) == 0 {
			continue
		}
		if len(counted) == 0 {
			grouped = true
		}
		counted[strings.ToLower(t.title)] = true
		grouped = grouped && t.group != ""
	}
	room := Topics - len(counted)
	// closest is the titled topic keeping an item closest in time to sec (-1 none).
	closest := func(sec float64) int {
		best, gap := -1, math.Inf(1)
		for i, t := range topics {
			if t.title == "" {
				continue
			}
			for _, a := range t.at {
				if d := math.Abs(a - sec); d < gap {
					best, gap = i, d
				}
			}
		}
		return best
	}
	joinAt := func(i int, sec float64) int {
		// An empty merged topic taken up: grouped as its neighbour, found before sec makes it its own closest.
		if grouped && topics[i].group == "" {
			if j := closest(sec); j >= 0 && j != i {
				topics[i].group = topics[j].group
				merged.Topics[i].Group = topics[j].group
			}
		}
		topics[i].at = append(topics[i].at, sec)
		return i
	}
	// topicFor is the index in merged.Topics a point or decision at sec from a part's topic titled title joins (-1: none,
	// it stays outside topics).
	topicFor := func(title, icon string, sec float64) int {
		if title != "" && len(merged.Topics) > 0 {
			key := strings.ToLower(title)
			if counted[key] || room > 0 {
				if i := slices.IndexFunc(topics, func(t topicAt) bool { return strings.EqualFold(t.title, title) }); i >= 0 {
					if !counted[key] {
						counted[key] = true
						room--
					}
					return joinAt(i, sec)
				}
			}
			if room > 0 {
				room--
				counted[key] = true
				group := ""
				if j := closest(sec); grouped && j >= 0 {
					group = topics[j].group
				}
				merged.Topics = append(merged.Topics, Topic{Title: title, Group: group, Icon: icon})
				topics = append(topics, topicAt{title: title, group: group, at: []float64{sec}})
				return len(topics) - 1
			}
		}
		if i := closest(sec); i >= 0 {
			return joinAt(i, sec)
		}
		return -1
	}
	var keptAt []float64
	var kept []Citation
	keep := func(sec float64, c Citation) {
		keptAt = append(keptAt, sec)
		kept = append(kept, c)
	}
	sameAs := func(texts []string, text string) bool {
		return slices.ContainsFunc(texts, func(t string) bool { return SameText(t, text) >= SameTextThreshold })
	}
	var pointTexts, decisionTexts, openTexts []string
	for _, tp := range merged.Topics {
		for _, x := range tp.Points {
			pointTexts = append(pointTexts, x.Text)
		}
		for _, x := range tp.Decisions {
			decisionTexts = append(decisionTexts, x.Text)
		}
	}
	for _, x := range merged.Points {
		pointTexts = append(pointTexts, x.Text)
	}
	for _, x := range merged.Decisions {
		decisionTexts = append(decisionTexts, x.Text)
	}
	for _, x := range merged.Open {
		openTexts = append(openTexts, x.Text)
	}
	actions := slices.Clone(merged.Actions)
	sameAction := func(x Action) bool {
		return slices.ContainsFunc(actions, func(y Action) bool {
			a, b := PlainLine(x.Who), PlainLine(y.Who)
			return (a == "" || b == "" || strings.EqualFold(a, b)) && SameText(x.What, y.What) >= SameTextThreshold
		})
	}
	addPoint := func(x Point, title, icon string, sec float64) {
		if !due(sec, x.Citation) || sameAs(pointTexts, x.Text) {
			return
		}
		pointTexts = append(pointTexts, x.Text)
		if i := topicFor(title, icon, sec); i >= 0 {
			merged.Topics[i].Points = append(merged.Topics[i].Points, x)
		} else {
			merged.Points = append(merged.Points, x)
		}
		keep(sec, x.Citation)
	}
	addDecision := func(x Item, title, icon string, sec float64) {
		if !due(sec, x.Citation) || sameAs(decisionTexts, x.Text) {
			return
		}
		decisionTexts = append(decisionTexts, x.Text)
		if i := topicFor(title, icon, sec); i >= 0 {
			merged.Topics[i].Decisions = append(merged.Topics[i].Decisions, x)
		} else {
			merged.Decisions = append(merged.Decisions, x)
		}
		keep(sec, x.Citation)
	}
	for _, p := range parts {
		pt := TimesOf(p.Lines) // an item counts only when it cites its own part
		for _, tp := range p.Answer.Topics {
			title, icon := CardLine(tp.Title, TopicRunes), tp.Icon
			for _, x := range tp.Points {
				if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok {
					addPoint(x, title, icon, sec)
				}
			}
			for _, x := range tp.Decisions {
				if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok {
					addDecision(x, title, icon, sec)
				}
			}
		}
		for _, x := range p.Answer.Points {
			if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok {
				addPoint(x, "", "", sec)
			}
		}
		for _, x := range p.Answer.Decisions {
			if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok {
				addDecision(x, "", "", sec)
			}
		}
		for _, x := range p.Answer.Actions {
			if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok && due(sec, x.Citation) && !sameAction(x) {
				actions = append(actions, x)
				merged.Actions = append(merged.Actions, x)
				keep(sec, x.Citation)
			}
		}
		for _, x := range p.Answer.Open {
			if sec, ok := pt.At(x.Line, x.Photo, x.Artifact); ok && due(sec, x.Citation) && !sameAs(openTexts, x.Text) {
				openTexts = append(openTexts, x.Text)
				merged.Open = append(merged.Open, x)
				keep(sec, x.Citation)
			}
		}
	}
	if len(kept) == 0 {
		return merged, read, nil
	}
	// The stretches for the log: the kept items in time order, neighbouring windows together.
	slices.Sort(keptAt)
	var gaps []Gap
	for _, sec := range keptAt {
		if n := len(gaps); n > 0 && CoverSlot(sec) <= CoverSlot(gaps[n-1].To)+1 {
			gaps[n-1].To = sec
			gaps[n-1].Items++
			continue
		}
		gaps = append(gaps, Gap{From: sec, To: sec, Items: 1})
	}
	// The lines, photos and artifacts the kept items cite become readable too (only theirs: a merged item citing a line
	// no note cites still goes).
	var all []Line
	for _, p := range parts {
		all = append(all, p.Lines...)
	}
	for _, c := range kept {
		for _, l := range all {
			var have bool
			switch {
			case l.Photo > 0:
				if l.Photo != c.Photo {
					continue
				}
				_, have = readTimes.photo[l.Photo]
				readTimes.photo[l.Photo] = l.At
			case l.Artifact > 0:
				if l.Artifact != c.Artifact {
					continue
				}
				_, have = readTimes.artifact[l.Artifact]
				readTimes.artifact[l.Artifact] = l.At
			default:
				if l.N != c.Line {
					continue
				}
				_, have = readTimes.line[l.N]
				readTimes.line[l.N] = l.At
			}
			if !have {
				read = append(read, l)
			}
		}
	}
	slices.SortStableFunc(read, func(a, b Line) int { return cmp.Compare(a.At, b.At) })
	return merged, read, gaps
}

// JoinParts is the parts' answers as one, for when the merging call's answer
// can't be used: their topics (one titled as an earlier one joins it when the card
// is made), points, decisions, actions and open questions in the parts' order,
// the first title, and the lines they read. It has no headline or conclusions,
// which only a merge writes.
func JoinParts(parts []Part) (Answer, []Line) {
	var a Answer
	var read []Line
	for _, p := range parts {
		read = append(read, p.Lines...)
		x := p.Answer
		a.Title = cmp.Or(a.Title, x.Title)
		a.Where = cmp.Or(a.Where, x.Where)
		for _, n := range x.Attendees {
			if !slices.Contains(a.Attendees, n) {
				a.Attendees = append(a.Attendees, n)
			}
		}
		a.Topics = append(a.Topics, x.Topics...)
		a.Points = append(a.Points, x.Points...)
		a.Decisions = append(a.Decisions, x.Decisions...)
		a.Actions = append(a.Actions, x.Actions...)
		a.Open = append(a.Open, x.Open...)
		a.Debates = append(a.Debates, x.Debates...)
	}
	return a, read
}

// CoverSlot is the coverage window index a second belongs to.
func CoverSlot(sec float64) int { return int(sec / CoverWindow) }

// GapsText is gaps for the log: "HH:MM–HH:MM (n items)" each, in the user's zone.
func GapsText(gaps []Gap, start time.Time, zone *time.Location) string {
	var out []string
	for _, g := range gaps {
		out = append(out, fmt.Sprintf("%s–%s (%d)", start.Add(time.Duration(g.From*float64(time.Second))).In(zone).Format("15:04"),
			start.Add(time.Duration(g.To*float64(time.Second))).In(zone).Format("15:04"), g.Items))
	}
	return strings.Join(out, ", ")
}
