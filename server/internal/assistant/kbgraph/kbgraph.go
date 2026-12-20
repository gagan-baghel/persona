// Package kbgraph renders bounded, permission-filtered knowledge-graph neighborhoods for the read-only kb_graph
// tool. It has no host surface of its own: the knowledge engine, outward flag and entity predicate are passed by the
// existing knowledge-tool component.
//
//persona:layer library
package kbgraph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/meetingtools"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

const (
	DefaultMaxBytes = 6000
	MinMaxBytes     = 1024
	MaxMaxBytes     = 9000
)

type args struct {
	Entity   string          `json:"entity"`
	Kind     string          `json:"kind,omitempty"`
	ID       string          `json:"id,omitempty"`
	Depth    int             `json:"depth,omitempty"`
	Kinds    json.RawMessage `json:"kinds,omitempty"`
	MaxBytes int             `json:"max_bytes,omitempty"`
}

type header struct {
	Entity    string `json:"entity"`
	Depth     int    `json:"depth"`
	Nodes     int    `json:"nodes"`
	Edges     int    `json:"edges"`
	Truncated bool   `json:"truncated"`
}

type query struct {
	engine *kb.Engine
	allow  func(string) bool
}

// Run executes kb_graph. outward is the host's outward-reader answer; all other caller policy comes from the context
// attached by the assistant root.
func Run(ctx context.Context, engine *kb.Engine, raw json.RawMessage, outward bool, allowEntity func(string) bool) (string, error) {
	if engine == nil || engine.Store == nil {
		return "", errors.New("knowledge base is unavailable")
	}
	if meetingtools.IsRoomScope(ctx) {
		return "", errors.New("kb_graph is not available in meeting rooms")
	}
	caller := kbrel.CallerFromContext(ctx)
	if caller == nil || caller.Guest {
		return "", errors.New("kb_graph is only available in a private assistant session")
	}
	if outward {
		return "", errors.New("kb_graph is not available to outward-facing sessions")
	}
	var a args
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return "", fmt.Errorf("invalid kb_graph parameters: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", errors.New("invalid kb_graph parameters: one object only")
	}
	if a.Depth == 0 {
		a.Depth = 1
	}
	if a.Depth != 1 && a.Depth != 2 {
		return "", errors.New("depth must be 1 or 2")
	}
	maxBytes := a.MaxBytes
	if maxBytes == 0 {
		maxBytes = DefaultMaxBytes
	}
	maxBytes = min(max(maxBytes, MinMaxBytes), MaxMaxBytes)
	entity := strings.TrimSpace(a.Entity)
	if entity == "" && (a.Kind != "" || a.ID != "") {
		entity = strings.TrimSpace(a.Kind) + "/" + strings.TrimSpace(a.ID)
	}
	rootKind, rootID, err := parseEntity(entity)
	if err != nil {
		return "", err
	}
	q := query{engine: engine, allow: allowEntity}
	root, ok := q.resolve(rootKind, rootID)
	if !ok {
		return "", fmt.Errorf("%s: %w", entity, kb.ErrNotFound)
	}
	allowedKinds, err := parseKinds(a.Kinds)
	if err != nil {
		return "", err
	}
	visible := kbrel.Visible(caller)
	if len(allowedKinds) > 0 {
		baseVisible := visible
		visible = func(edge kbwire.Relation) bool { return allowedKinds[edge.Kind] && baseVisible(edge) }
	}
	resolveRef := func(ref string) (string, bool) {
		kind, id, ok := kbrel.SplitRef(ref)
		if !ok {
			return "", false
		}
		return q.resolve(kind, id)
	}
	result := kbrel.Traverse(engine.Store.Relations(), root, a.Depth, visible, resolveRef)
	lines := q.entityLines(root)
	out, in, second := edgeLines(root, result)
	lines = append(lines, out...)
	lines = append(lines, in...)
	lines = append(lines, second...)
	if result.More > 0 {
		lines = append(lines, fmt.Sprintf("more: %d visible relation(s) omitted by traversal limits", result.More))
	}
	byteTruncated := false
	for {
		h := header{Entity: root, Depth: a.Depth, Nodes: len(result.Nodes), Edges: len(result.Edges), Truncated: result.More > 0 || byteTruncated}
		encoded, err := json.Marshal(h)
		if err != nil {
			return "", err
		}
		prefix := string(encoded) + "\n"
		body := strings.Join(lines, "\n")
		if len(prefix)+len(body) <= maxBytes || len(lines) == 0 {
			return prefix + body, nil
		}
		byteTruncated = true
		lines = lines[:len(lines)-1]
	}
}

// Tool is an alias for Run for callers that name the operation after its tool.
func Tool(ctx context.Context, engine *kb.Engine, raw json.RawMessage, outward bool, allowEntity func(string) bool) (string, error) {
	return Run(ctx, engine, raw, outward, allowEntity)
}

func parseEntity(entity string) (kind, id string, err error) {
	entity = strings.TrimSpace(entity)
	if !strings.Contains(entity, "/") {
		kind, id = kb.KindProject, entity
	} else {
		kind, id, _ = strings.Cut(entity, "/")
	}
	if kind != kb.KindProject && kind != kb.KindPerson && kind != kb.KindTopic {
		return "", "", fmt.Errorf("entity must be projects/<id>, people/<id> or topics/<id>")
	}
	if id == "" || strings.Contains(id, "/") {
		return "", "", errors.New("entity id is required")
	}
	return kind, id, nil
}

func (q query) resolve(kind, id string) (string, bool) {
	resolved, _ := q.engine.ResolveEntityID(kind, id, nil)
	resolved = strings.TrimSpace(resolved)
	if resolved == "" {
		return "", false
	}
	ref := kind + "/" + resolved
	var exists bool
	switch kind {
	case kb.KindProject:
		p, ok := q.engine.Store.Project(resolved)
		exists = ok && p != nil && p.Live()
	case kb.KindPerson:
		p, ok := q.engine.Store.Person(resolved)
		exists = ok && p != nil
	case kb.KindTopic:
		topic, ok := q.engine.Store.Topic(resolved)
		exists = ok && topic != nil
	}
	if !exists {
		return "", false
	}
	if q.allow != nil && !q.allow(resolved) {
		return "", false
	}
	return ref, true
}

func parseKinds(raw json.RawMessage) (map[string]bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		var joined string
		if err2 := json.Unmarshal(raw, &joined); err2 != nil {
			return nil, errors.New("kinds must be a relation kind or an array of relation kinds")
		}
		values = strings.Split(joined, ",")
	}
	allowed := map[string]bool{}
	for _, value := range values {
		for _, kind := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' }) {
			kind = strings.TrimSpace(kind)
			switch kind {
			case kbwire.RelationOwns, kbwire.RelationReportsTo, kbwire.RelationDependsOn, kbwire.RelationConsumesFrom,
				kbwire.RelationOverlapsWith, kbwire.RelationDecidesFor:
				allowed[kind] = true
			default:
				return nil, fmt.Errorf("unknown relation kind %q", kind)
			}
		}
	}
	return allowed, nil
}

func (q query) entityLines(root string) []string {
	kind, id, _ := kbrel.SplitRef(root)
	switch kind {
	case kb.KindProject:
		if p, ok := q.engine.Store.Project(id); ok && p != nil {
			tree := p.Parent
			if tree == "" {
				tree = "-"
			}
			members := boundedRefs(kb.KindPerson, p.People)
			return []string{
				fmt.Sprintf("entity: %s %s", root, p.Name),
				"tree: parent=" + tree,
				"members: " + members,
			}
		}
	case kb.KindTopic:
		if topic, ok := q.engine.Store.Topic(id); ok && topic != nil {
			tree := topic.Parent
			if tree == "" {
				tree = "-"
			}
			return []string{fmt.Sprintf("entity: %s %s", root, topic.Name), "tree: parent=" + tree, "members: -"}
		}
	case kb.KindPerson:
		if p, ok := q.engine.Store.Person(id); ok && p != nil {
			return []string{fmt.Sprintf("entity: %s %s", root, p.Name), "tree: -", "members: " + boundedRefs(kb.KindProject, p.Projects)}
		}
	}
	return []string{"entity: " + root, "tree: -", "members: -"}
}

func boundedRefs(kind string, ids []string) string {
	const max = 20
	if len(ids) == 0 {
		return "-"
	}
	shown := ids[:min(max, len(ids))]
	parts := make([]string, 0, len(shown))
	for _, id := range shown {
		parts = append(parts, kind+"/"+id)
	}
	if len(ids) > max {
		parts = append(parts, fmt.Sprintf("(+%d more)", len(ids)-max))
	}
	return strings.Join(parts, ", ")
}

func edgeLines(root string, result kbrel.Result) (out, in, second []string) {
	for _, edge := range result.First {
		if edge.From == root || edge.Kind == kbwire.RelationOverlapsWith {
			other := edge.To
			if edge.To == root {
				other = edge.From
			}
			out = append(out, fmt.Sprintf("out: - %s %s %s", edge.Kind, other, relationNote(edge)))
		} else {
			in = append(in, fmt.Sprintf("in: - %s %s %s", edge.From, edge.Kind, relationNote(edge)))
		}
	}
	for _, edge := range result.Second {
		second = append(second, fmt.Sprintf("hop 2: - %s %s %s %s", edge.From, edge.Kind, edge.To, relationNote(edge)))
	}
	return out, in, second
}

func relationNote(edge kbwire.Relation) string {
	parts := []string{"origin=" + edge.Origin}
	if edge.Weight != 0 {
		parts = append(parts, fmt.Sprintf("weight=%d", edge.Weight))
	}
	if edge.Basis != "" {
		parts = append(parts, "basis="+edge.Basis)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
