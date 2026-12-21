package minutesalgo

import (
	"cmp"
	"slices"
	"strings"
)

// BuildOverview is the overview of answer a given the points and decisions
// BuildMinutes kept of it (in time order, each with its topic in a and its bold
// places), or why there is none: every one of them must be under a topic with a
// title, and there may be at most Topics topics once same-titled ones are merged.
// Conclusions cite a line read (lineAt) or a photo read (photoAt) that a bullet
// cites; title is the minutes', which the headline must not repeat.
func BuildOverview(a Answer, points []PlacedPoint, decisions []PlacedItem, lineAt, photoAt, artifactAt map[int]float64,
	title string) (*Overview, string) {
	if len(points)+len(decisions) == 0 {
		return nil, "no point or decision"
	}
	bullets := map[int][]CardBullet{} // by the answer's topic
	for _, p := range points {
		if p.Topic < 0 {
			return nil, "points or decisions outside topics"
		}
		bullets[p.Topic] = append(bullets[p.Topic], CardBullet{Text: p.Text, Strong: p.Strong, At: p.At, Photo: p.Photo, Artifact: p.Artifact, Who: p.Who})
	}
	for _, d := range decisions {
		if d.Topic < 0 {
			return nil, "points or decisions outside topics"
		}
		bullets[d.Topic] = append(bullets[d.Topic], CardBullet{Text: d.Text, Strong: d.Strong, At: d.At, Photo: d.Photo, Artifact: d.Artifact, Decision: true})
	}
	// The topics with a bullet in the answer's order; one titled as an earlier one (any case) joins it, which keeps
	// its title, group and icon.
	var drafts []TopicDraft
	for i, t := range a.Topics {
		bs := bullets[i]
		if len(bs) == 0 {
			continue
		}
		name := CardLine(t.Title, TopicRunes)
		if name == "" {
			return nil, "a topic with items has no title"
		}
		j := slices.IndexFunc(drafts, func(d TopicDraft) bool { return strings.EqualFold(d.Topic.Title, name) })
		if j < 0 {
			drafts = append(drafts, TopicDraft{Topic: CardTopic{Title: name, Icon: TopicIcon(t.Icon)},
				Group: CardLine(t.Group, GroupRunes)})
			j = len(drafts) - 1
		}
		drafts[j].Topic.Bullets = append(drafts[j].Topic.Bullets, bs...)
	}
	if len(drafts) > Topics {
		return nil, "more than 12 topics"
	}
	cites := map[int]bool{}
	for i := range drafts {
		slices.SortStableFunc(drafts[i].Topic.Bullets, func(x, y CardBullet) int { return cmp.Compare(x.At, y.At) })
		for _, b := range drafts[i].Topic.Bullets {
			if b.Photo > 0 {
				cites[b.Photo] = true
			}
		}
	}
	o := &Overview{Groups: ArrangeTopics(drafts)}
	if h := CardLine(a.Headline, HeadlineRunes); h != "" && !strings.EqualFold(h, strings.TrimSpace(title)) {
		o.Headline = h
	}
	// The conclusions never count as what makes the answer usable (cited), and cite a photo only when a bullet does:
	// the photos the items cite stay all the photos the minutes cite.
	seen := map[string]bool{}
	for _, c := range a.Conclusions {
		if len(o.Conclusions) == Conclusions {
			break
		}
		text, strong := StrongText(c.Text, ConclusionRunes)
		if text == "" || seen[text] {
			continue
		}
		x := CardConclusion{Text: text, Strong: strong}
		artN := 0
		if _, ok := artifactAt[c.Artifact]; ok && c.Artifact > 0 {
			artN = c.Artifact
		}
		if sec, ok := photoAt[c.Photo]; ok && c.Photo > 0 && cites[c.Photo] {
			x.At, x.Photo, x.Artifact = sec, c.Photo, artN
		} else if sec, ok := lineAt[c.Line]; ok {
			x.At, x.Artifact = sec, artN
		} else if artN > 0 {
			x.At, x.Artifact = artifactAt[artN], artN
		} else {
			continue
		}
		seen[text] = true
		o.Conclusions = append(o.Conclusions, x)
	}
	return o, ""
}

// ArrangeTopics puts drafts (in the answer's order) into groups: their named
// groups when there are at least GroupedTopics topics, every one names a group,
// and there are 2 to GroupsMax of them (names compared ignoring case, the first
// topic's spelling kept); otherwise one group titled "". Bullets stay as they
// are; topics are ordered by their first bullet within a group, groups by their
// first topic, ties in drafts' order.
func ArrangeTopics(drafts []TopicDraft) []CardGroup {
	names := []string{} // the groups' titles, by first appearance in drafts
	named := len(drafts) >= GroupedTopics
	for _, d := range drafts {
		if d.Group == "" {
			named = false
			break
		}
		if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, d.Group) }) {
			names = append(names, d.Group)
		}
	}
	named = named && len(names) >= 2 && len(names) <= GroupsMax
	sorted := slices.Clone(drafts)
	slices.SortStableFunc(sorted, func(x, y TopicDraft) int { return cmp.Compare(FirstAt(x.Topic), FirstAt(y.Topic)) })
	if !named {
		g := CardGroup{Title: ""}
		for _, d := range sorted {
			g.Topics = append(g.Topics, d.Topic)
		}
		return []CardGroup{g}
	}
	var groups []CardGroup
	for _, d := range sorted {
		name := names[slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, d.Group) })]
		i := slices.IndexFunc(groups, func(g CardGroup) bool { return g.Title == name })
		if i < 0 {
			groups = append(groups, CardGroup{Title: name})
			i = len(groups) - 1
		}
		groups[i].Topics = append(groups[i].Topics, d.Topic)
	}
	return groups
}

// FirstAt is the time of a topic's first bullet (0 with none).
func FirstAt(t CardTopic) float64 {
	if len(t.Bullets) == 0 {
		return 0
	}
	return t.Bullets[0].At
}

// NormalizeOverview is o once bullets or conclusions left it (a photo deleted): a
// topic without bullets goes, then a group without topics, and the group rule is
// applied again (ArrangeTopics); nil when no topic is left.
func NormalizeOverview(o *Overview) *Overview {
	if o == nil {
		return nil
	}
	var drafts []TopicDraft
	for _, g := range o.Groups {
		for _, t := range g.Topics {
			if len(t.Bullets) > 0 {
				drafts = append(drafts, TopicDraft{Topic: t, Group: g.Title})
			}
		}
	}
	if len(drafts) == 0 {
		return nil
	}
	o.Groups = ArrangeTopics(drafts)
	if len(o.Conclusions) == 0 {
		o.Conclusions = nil
	}
	return o
}
