package journey

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const graphNodeCap = 24

type graphCandidate struct {
	node     assistantwire.TodoJourneyNode
	priority int
}

func buildGraph(in Input) assistantwire.TodoJourneyGraph {
	t := in.Todo
	out := assistantwire.TodoJourneyGraph{Nodes: []assistantwire.TodoJourneyNode{}, Edges: []assistantwire.TodoJourneyEdge{}}
	candidates := map[string]graphCandidate{}
	edges := map[string]assistantwire.TodoJourneyEdge{}
	addNode := func(node assistantwire.TodoJourneyNode, priority int) {
		if node.ID == "" {
			return
		}
		node.ID = assistantwire.TodoJourneyNodeID(string(node.Kind) + ":" + string(node.ID))
		candidates[string(node.ID)] = graphCandidate{node: node, priority: priority}
	}
	addEdge := func(from, to assistantwire.TodoJourneyNodeID, relation assistantwire.TodoJourneyRelation) {
		if from == "" || to == "" {
			return
		}
		edge := assistantwire.TodoJourneyEdge{From: from, To: to, Relation: relation}
		edges[string(from)+"\x00"+string(to)+"\x00"+string(relation)] = edge
	}
	currentID := assistantwire.TodoJourneyNodeID(string(assistantwire.TodoJourneyNodeTodo) + ":" + string(t.ID))
	for _, neighbor := range in.Neighbors {
		if neighbor.ID == "" || neighbor.ID == t.ID {
			continue
		}
		id := assistantwire.TodoJourneyNodeID(string(assistantwire.TodoJourneyNodeTodo) + ":" + string(neighbor.ID))
		addNode(assistantwire.TodoJourneyNode{ID: assistantwire.TodoJourneyNodeID(neighbor.ID), Kind: assistantwire.TodoJourneyNodeTodo, Label: neighbor.Title,
			Status: todoStatus(neighbor), DeepLink: "/todos/" + url.PathEscape(string(neighbor.ID))}, 0)
		addTodoEdges(addEdge, t, neighbor, currentID, id)
	}
	conversations := []string{t.Origin, string(t.ConversationID)}
	slices.Sort(conversations)
	for _, conversation := range slices.Compact(conversations) {
		conversation = strings.TrimSpace(conversation)
		if conversation == "" {
			continue
		}
		id := assistantwire.TodoJourneyNodeID(string(assistantwire.TodoJourneyNodeConversation) + ":" + conversation)
		addNode(assistantwire.TodoJourneyNode{ID: assistantwire.TodoJourneyNodeID(conversation), Kind: assistantwire.TodoJourneyNodeConversation, Label: conversation,
			DeepLink: "/persona/" + url.PathEscape(conversation)}, 1)
		addEdge(id, currentID, assistantwire.TodoJourneyRelationOrigin)
	}
	for i, pr := range allPRs(t) {
		raw := strings.TrimSpace(pr.URL)
		identity := cmp.Or(raw, strings.TrimSpace(string(pr.HeadOID)), fmt.Sprintf("%d", i))
		id := assistantwire.TodoJourneyNodeID(string(assistantwire.TodoJourneyNodePR) + ":" + identity)
		addNode(assistantwire.TodoJourneyNode{ID: assistantwire.TodoJourneyNodeID(identity), Kind: assistantwire.TodoJourneyNodePR,
			Label: cmp.Or(strings.TrimSpace(pr.Title), raw, strings.TrimSpace(string(pr.HeadOID))), Status: assistantwire.TodoJourneyNodeStatus(strings.TrimSpace(string(pr.State))), DeepLink: safeURL(raw)}, 2)
		addEdge(currentID, id, assistantwire.TodoJourneyRelationPR)
	}
	for _, agent := range t.Agents {
		identity := string(agent.MachineID) + "/" + string(agent.SessionID)
		id := assistantwire.TodoJourneyNodeID(string(assistantwire.TodoJourneyNodeSession) + ":" + identity)
		status := assistantwire.TodoJourneyNodeStatus("active")
		if strings.TrimSpace(string(agent.StartError)) != "" {
			status = "failed"
		} else if !agent.DismissedAt.IsZero() {
			status = "dismissed"
		} else if !agent.ReleasedAt.IsZero() {
			status = "released"
		}
		addNode(assistantwire.TodoJourneyNode{ID: assistantwire.TodoJourneyNodeID(identity), Kind: assistantwire.TodoJourneyNodeSession,
			Label: cmp.Or(strings.TrimSpace(agent.Title), identity), Status: status, DeepLink: sessionDeepLink(string(agent.MachineID), string(agent.SessionID))}, 3)
		addEdge(currentID, id, assistantwire.TodoJourneyRelationRun)
	}
	ordered := make([]graphCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		ordered = append(ordered, candidate)
	}
	slices.SortFunc(ordered, func(a, b graphCandidate) int {
		return cmp.Or(cmp.Compare(a.priority, b.priority), strings.Compare(string(a.node.ID), string(b.node.ID)))
	})
	out.Nodes = append(out.Nodes, assistantwire.TodoJourneyNode{ID: currentID, Kind: assistantwire.TodoJourneyNodeTodo,
		Label: t.Title, Status: todoStatus(t), DeepLink: "/todos/" + url.PathEscape(string(t.ID))})
	visible := map[assistantwire.TodoJourneyNodeID]bool{currentID: true}
	for _, candidate := range ordered {
		if len(out.Nodes) >= graphNodeCap {
			out.Truncated = true
			break
		}
		out.Nodes = append(out.Nodes, candidate.node)
		visible[candidate.node.ID] = true
	}
	orderedEdges := make([]assistantwire.TodoJourneyEdge, 0, len(edges))
	for _, edge := range edges {
		if visible[edge.From] && visible[edge.To] {
			orderedEdges = append(orderedEdges, edge)
		}
	}
	slices.SortFunc(orderedEdges, func(a, b assistantwire.TodoJourneyEdge) int {
		return cmp.Or(strings.Compare(string(a.From), string(b.From)), strings.Compare(string(a.To), string(b.To)), strings.Compare(string(a.Relation), string(b.Relation)))
	})
	out.Edges = append(out.Edges, orderedEdges...)
	return out
}

func addTodoEdges(add func(assistantwire.TodoJourneyNodeID, assistantwire.TodoJourneyNodeID, assistantwire.TodoJourneyRelation), current, neighbor Todo, currentID, neighborID assistantwire.TodoJourneyNodeID) {
	// Every edge points from upstream cause to downstream consequence, independent of the relation's storage direction.
	if current.PartOf == neighbor.ID {
		add(neighborID, currentID, assistantwire.TodoJourneyRelationPartOf)
	}
	if neighbor.PartOf == current.ID {
		add(currentID, neighborID, assistantwire.TodoJourneyRelationPartOf)
	}
	if slices.Contains(current.After, neighbor.ID) {
		add(neighborID, currentID, assistantwire.TodoJourneyRelationAfter)
	}
	if slices.Contains(neighbor.After, current.ID) {
		add(currentID, neighborID, assistantwire.TodoJourneyRelationAfter)
	}
	if current.SplitFrom == neighbor.ID {
		add(neighborID, currentID, assistantwire.TodoJourneyRelationSplitFrom)
	}
	if neighbor.SplitFrom == current.ID {
		add(currentID, neighborID, assistantwire.TodoJourneyRelationSplitFrom)
	}
	if current.MergedInto == neighbor.ID {
		add(currentID, neighborID, assistantwire.TodoJourneyRelationMergedInto)
	}
	if neighbor.MergedInto == current.ID {
		add(neighborID, currentID, assistantwire.TodoJourneyRelationMergedInto)
	}
}

func allPRs(todo Todo) []PRStatus {
	var out []PRStatus
	if todo.PRStatus != nil {
		out = append(out, *todo.PRStatus)
	}
	return append(out, todo.OtherPRs...)
}

func todoStatus(todo Todo) assistantwire.TodoJourneyNodeStatus {
	if strings.TrimSpace(string(todo.StartError)) != "" {
		return "failed"
	}
	if !todo.CancelledAt.IsZero() || todo.DoneBy == "cancelled" {
		return "cancelled"
	}
	if !todo.DoneAt.IsZero() {
		return "closed"
	}
	return "open"
}

func sessionDeepLink(machineID, sessionID string) string {
	if strings.TrimSpace(machineID) == "" || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	return "/s/" + url.PathEscape(machineID) + "/" + url.PathEscape(sessionID)
}
