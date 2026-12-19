package kb

import (
	"strings"
)

// Topic parents (the topic tree, a Labs trial: docs/web/web.md "Labs"): a topic may sit under another topic, its
// parent, a slug in meta.json. A group is a topic with no points of its own, only topics under it. The topic list
// leaves groups out, as it leaves out every topic without points (listTopics); a client drawing the tree asks for them
// (TopicGroups). The rules are the project tree's (project_tree.go): the user sets a parent through UserUpdate.Parent
// (PUT /api/v1/kb/topics/{id} from the app, and the assistant's kb_update at the user's word), and setting it locks it
// (locked_fields "parent"), so no organizing pass changes it. A pass (the built-in pipeline, or an extension's
// kb.update) sets a parent only through an organizing call against the topic's fingerprint, and only one nobody else
// holds (topic_organize.go). Depth is not limited: the hub refuses only a topic as its own parent, a cycle and a
// parent that does not exist. Past SuggestedTreeDepth the apps show a hint.

// TopicParents maps each topic to the topic it shows under: its parent when that topic exists and is not itself.
// A parent that would close a cycle (written by hand into the files) is dropped for the topic where the cycle is
// found, so every topic is reachable from the top, as the web client's treeOf does.
func TopicParents(all []*Topic) map[string]string {
	by := make(map[string]bool, len(all))
	for _, t := range all {
		by[t.Slug] = true
	}
	out := map[string]string{}
	for _, t := range all {
		if p := strings.TrimSpace(t.Parent); p != "" && p != t.Slug && by[p] {
			out[t.Slug] = p
		}
	}
	for _, t := range all {
		seen := map[string]bool{}
		for at := t.Slug; at != ""; at = out[at] {
			if seen[at] {
				delete(out, t.Slug)
				break
			}
			seen[at] = true
		}
	}
	return out
}

// TopicGroups are the topics with no points of their own that sit above a listed topic, at any height: what a client
// drawing the tree adds to the topic list (GET /api/v1/kb/topics?groups=1). The plain list stays as it was, so a client
// that does not ask, or does not draw the tree, gets exactly the topics that hold points.
func (e *Engine) TopicGroups(listed []Entry) []Entry {
	all := e.Store.Topics()
	parents := TopicParents(all)
	above := map[string]bool{}
	for _, en := range listed {
		for at := parents[en.ID]; at != "" && !above[at]; at = parents[at] {
			above[at] = true
		}
	}
	var out []Entry
	for _, t := range all {
		if above[t.Slug] && t.Points == 0 {
			out = append(out, topicEntry(t))
		}
	}
	return out
}

// TopicParentIndex is TopicParents over every topic in the store, for the topic list's rows.
func (e *Engine) TopicParentIndex() map[string]string {
	return TopicParents(e.Store.Topics())
}

// topicParent validates a user's parent for topic self: "" is the top level; otherwise a topic by slug, else by name
// or alias. Refused: a missing topic, the topic itself, a topic below it (a cycle). Callers hold topicMu.
func (s *Store) topicParent(self, want string) (string, error) {
	want = strings.TrimSpace(want)
	if want == "" {
		return "", nil
	}
	all := s.Topics()
	var p *Topic
	for _, t := range all {
		if t.Slug == want {
			p = t
			break
		}
	}
	if p == nil {
		p = s.findTopic(want, all)
	}
	if p == nil {
		return "", &TreeError{Code: CodeParentNotFound, Detail: want}
	}
	if p.Slug == self {
		return "", &TreeError{Code: CodeParentSelf}
	}
	parents := TopicParents(all)
	for at, seen := p.Slug, map[string]bool{}; at != "" && !seen[at]; at = parents[at] {
		seen[at] = true
		if at == self {
			return "", &TreeError{Code: CodeParentCycle, Detail: p.Name}
		}
	}
	return p.Slug, nil
}
