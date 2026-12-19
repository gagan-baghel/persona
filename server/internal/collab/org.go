// The organization / OKR graph in this file is experimental and frozen (see the package doc): it is kept for its
// Phase 1 callers and tests, gets no new features, and nothing in run scheduling, review panels or work dispatch reads
// it. org_freeze_test.go fails when a dispatch file or a package outside collab starts to depend on it.

package collab

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/collabwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// CreateOrgNode registers a formal organizational or direction node in Dimension 2.
func (e *Engine) CreateOrgNode(ctx context.Context, req collabwire.CreateOrgNodeRequest) (collabwire.OrgNode, error) {
	defer e.lock()()

	if strings.TrimSpace(req.Name) == "" {
		return collabwire.OrgNode{}, fmt.Errorf("%w: org node name is required", ErrInvalidInput)
	}
	kind := req.Kind
	if kind == "" {
		kind = collabwire.OrgNodeKindTeam
	}
	if !kind.Valid() {
		return collabwire.OrgNode{}, fmt.Errorf("%w: invalid org node kind %q", ErrInvalidInput, kind)
	}
	id := req.ID
	if id == "" {
		id = collabwire.OrgNodeID(e.nextID("org"))
	}
	if _, exists, err := e.store.GetOrgNode(ctx, id); err != nil {
		return collabwire.OrgNode{}, err
	} else if exists {
		return collabwire.OrgNode{}, fmt.Errorf("%w: org node %s", ErrDuplicateEntity, id)
	}
	now := e.now()
	node := collabwire.OrgNode{
		ID:                 id,
		Name:               strings.TrimSpace(req.Name),
		Kind:               kind,
		OwnerParticipantID: req.OwnerParticipantID,
		LeaderID:           req.LeaderID,
		Description:        strings.TrimSpace(req.Description),
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := e.store.PutOrgNode(ctx, node); err != nil {
		return collabwire.OrgNode{}, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:      collabwire.CollabEventKindOrgUpdated,
		OrgNodeID: node.ID,
		Detail:    "created org node " + node.Name,
		At:        now,
	})
	return node, nil
}

// GetOrgNode fetches an OrgNode by ID.
func (e *Engine) GetOrgNode(ctx context.Context, id collabwire.OrgNodeID) (collabwire.OrgNode, error) {
	node, ok, err := e.store.GetOrgNode(ctx, id)
	if err != nil {
		return collabwire.OrgNode{}, err
	}
	if !ok {
		return collabwire.OrgNode{}, fmt.Errorf("%w: org node %s", ErrNotFound, id)
	}
	return node, nil
}

// ListOrgNodes returns all formal OrgNodes ordered by ID.
func (e *Engine) ListOrgNodes(ctx context.Context) ([]collabwire.OrgNode, error) {
	return e.store.ListOrgNodes(ctx)
}

// AddReportingEdge adds a directed edge (child -> parent) within cycle_id after validating:
//  1. Both OrgNodes exist and child != parent;
//  2. For kind == reporting, child has no other active administrative reporting parent in cycle_id (tree/forest invariant);
//  3. Adding child -> parent creates no cycle in the active graph of the same kind within cycle_id (DAG invariant).
func (e *Engine) AddReportingEdge(ctx context.Context, req collabwire.AddReportingEdgeRequest) (collabwire.ReportingEdge, error) {
	defer e.lock()()

	if req.ChildNodeID == "" || req.ParentNodeID == "" || req.CycleID == "" {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: child_node_id, parent_node_id, and cycle_id are required", ErrInvalidInput)
	}
	if req.ChildNodeID == req.ParentNodeID {
		return collabwire.ReportingEdge{}, ErrSelfReportingEdge
	}
	kind := req.Kind
	if kind == "" {
		kind = collabwire.OrgEdgeKindReporting
	}
	if !kind.Valid() {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: invalid edge kind %q", ErrInvalidInput, kind)
	}
	if _, ok, err := e.store.GetOrgNode(ctx, req.ChildNodeID); err != nil {
		return collabwire.ReportingEdge{}, err
	} else if !ok {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: child org node %s", ErrNotFound, req.ChildNodeID)
	}
	if _, ok, err := e.store.GetOrgNode(ctx, req.ParentNodeID); err != nil {
		return collabwire.ReportingEdge{}, err
	} else if !ok {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: parent org node %s", ErrNotFound, req.ParentNodeID)
	}

	activeEdges, err := e.store.ListReportingEdges(ctx, req.CycleID, true)
	if err != nil {
		return collabwire.ReportingEdge{}, err
	}
	for _, existing := range activeEdges {
		if existing.ChildNodeID == req.ChildNodeID && existing.ParentNodeID == req.ParentNodeID && existing.Kind == kind {
			return collabwire.ReportingEdge{}, fmt.Errorf("%w: active edge %s -> %s (%s)", ErrDuplicateEntity, req.ChildNodeID, req.ParentNodeID, kind)
		}
		if kind == collabwire.OrgEdgeKindReporting && existing.Kind == collabwire.OrgEdgeKindReporting && existing.ChildNodeID == req.ChildNodeID {
			return collabwire.ReportingEdge{}, fmt.Errorf("%w: %s already reports to %s in cycle %s",
				ErrDuplicateReportingParent, req.ChildNodeID, existing.ParentNodeID, req.CycleID)
		}
	}
	if createsOrgCycle(activeEdges, kind, req.ChildNodeID, req.ParentNodeID, "") {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: %s -> %s in cycle %s", ErrCycleDetected, req.ChildNodeID, req.ParentNodeID, req.CycleID)
	}

	edgeID := req.ID
	if edgeID == "" {
		edgeID = collabwire.ReportingEdgeID(e.nextID("edge"))
	}
	now := e.now()
	edge := collabwire.ReportingEdge{
		ID:           edgeID,
		ChildNodeID:  req.ChildNodeID,
		ParentNodeID: req.ParentNodeID,
		Kind:         kind,
		CycleID:      req.CycleID,
		Version:      1,
		Active:       true,
		CreatedAt:    now,
	}
	if err := e.store.PutReportingEdge(ctx, edge); err != nil {
		return collabwire.ReportingEdge{}, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:      collabwire.CollabEventKindOrgUpdated,
		OrgNodeID: req.ChildNodeID,
		Detail:    fmt.Sprintf("added %s edge %s -> %s", kind, req.ChildNodeID, req.ParentNodeID),
		At:        now,
	})
	return edge, nil
}

// ReassignReportingParent performs an atomic versioned reorg for child_node_id within cycle_id:
// it validates acyclicity with the previous active reporting edge deactivated, marks the previous edge inactive,
// increments OrgNode.Version, and records a new ReportingEdge at version prev+1.
func (e *Engine) ReassignReportingParent(ctx context.Context, req collabwire.ReassignParentRequest) (collabwire.ReportingEdge, error) {
	defer e.lock()()

	if req.ChildNodeID == "" || req.ParentNodeID == "" || req.CycleID == "" {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: child_node_id, parent_node_id, and cycle_id are required", ErrInvalidInput)
	}
	if req.ChildNodeID == req.ParentNodeID {
		return collabwire.ReportingEdge{}, ErrSelfReportingEdge
	}
	childNode, ok, err := e.store.GetOrgNode(ctx, req.ChildNodeID)
	if err != nil {
		return collabwire.ReportingEdge{}, err
	}
	if !ok {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: child org node %s", ErrNotFound, req.ChildNodeID)
	}
	if _, ok, err := e.store.GetOrgNode(ctx, req.ParentNodeID); err != nil {
		return collabwire.ReportingEdge{}, err
	} else if !ok {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: parent org node %s", ErrNotFound, req.ParentNodeID)
	}

	allCycleEdges, err := e.store.ListReportingEdges(ctx, req.CycleID, false)
	if err != nil {
		return collabwire.ReportingEdge{}, err
	}
	var (
		prevActive *collabwire.ReportingEdge
		maxVer     int
		activeList []collabwire.ReportingEdge
	)
	for i := range allCycleEdges {
		ed := allCycleEdges[i]
		if ed.ChildNodeID == req.ChildNodeID && ed.Kind == collabwire.OrgEdgeKindReporting && ed.Version > maxVer {
			maxVer = ed.Version
		}
		if ed.Active {
			activeList = append(activeList, ed)
			if ed.ChildNodeID == req.ChildNodeID && ed.Kind == collabwire.OrgEdgeKindReporting {
				cp := ed
				prevActive = &cp
			}
		}
	}
	var ignoredID collabwire.ReportingEdgeID
	if prevActive != nil {
		ignoredID = prevActive.ID
	}
	if createsOrgCycle(activeList, collabwire.OrgEdgeKindReporting, req.ChildNodeID, req.ParentNodeID, ignoredID) {
		return collabwire.ReportingEdge{}, fmt.Errorf("%w: reorg %s -> %s in cycle %s", ErrCycleDetected, req.ChildNodeID, req.ParentNodeID, req.CycleID)
	}

	now := e.now()
	if prevActive != nil {
		prevActive.Active = false
		if err := e.store.PutReportingEdge(ctx, *prevActive); err != nil {
			return collabwire.ReportingEdge{}, err
		}
	}
	edgeID := req.NewEdgeID
	if edgeID == "" {
		edgeID = collabwire.ReportingEdgeID(e.nextID("edge"))
	}
	newEdge := collabwire.ReportingEdge{
		ID:           edgeID,
		ChildNodeID:  req.ChildNodeID,
		ParentNodeID: req.ParentNodeID,
		Kind:         collabwire.OrgEdgeKindReporting,
		CycleID:      req.CycleID,
		Version:      maxVer + 1,
		Active:       true,
		CreatedAt:    now,
	}
	if err := e.store.PutReportingEdge(ctx, newEdge); err != nil {
		return collabwire.ReportingEdge{}, err
	}
	childNode.Version++
	childNode.UpdatedAt = now
	if err := e.store.PutOrgNode(ctx, childNode); err != nil {
		return collabwire.ReportingEdge{}, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:      collabwire.CollabEventKindOrgUpdated,
		OrgNodeID: childNode.ID,
		Detail:    fmt.Sprintf("reassigned parent of %s to %s (v%d)", req.ChildNodeID, req.ParentNodeID, newEdge.Version),
		At:        now,
	})
	return newEdge, nil
}

// createsOrgCycle reports whether adding directed edge (child -> parent) introduces a directed cycle among active edges
// of the given kind. Since edges point child -> parent, a cycle exists iff child is reachable starting from parent.
func createsOrgCycle(activeEdges []collabwire.ReportingEdge, kind collabwire.OrgEdgeKind, child, parent collabwire.OrgNodeID, ignoreEdgeID collabwire.ReportingEdgeID) bool {
	if child == parent {
		return true
	}
	adj := map[collabwire.OrgNodeID][]collabwire.OrgNodeID{}
	for _, e := range activeEdges {
		if !e.Active || e.ID == ignoreEdgeID || e.Kind != kind {
			continue
		}
		adj[e.ChildNodeID] = append(adj[e.ChildNodeID], e.ParentNodeID)
	}
	visited := map[collabwire.OrgNodeID]bool{}
	queue := []collabwire.OrgNodeID{parent}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == child {
			return true
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true
		for _, nxt := range adj[cur] {
			if !visited[nxt] {
				queue = append(queue, nxt)
			}
		}
	}
	return false
}

// OrgAncestors returns the administrative reporting chain above nodeID in cycleID (nearest parent first).
func (e *Engine) OrgAncestors(ctx context.Context, nodeID collabwire.OrgNodeID, cycleID collabwire.OrgCycleID) ([]collabwire.OrgNode, error) {
	edges, err := e.store.ListReportingEdges(ctx, cycleID, true)
	if err != nil {
		return nil, err
	}
	parentOf := map[collabwire.OrgNodeID]collabwire.OrgNodeID{}
	for _, ed := range edges {
		if ed.Kind == collabwire.OrgEdgeKindReporting {
			parentOf[ed.ChildNodeID] = ed.ParentNodeID
		}
	}
	var chain []collabwire.OrgNode
	seen := map[collabwire.OrgNodeID]bool{nodeID: true}
	cur := nodeID
	for {
		pID, ok := parentOf[cur]
		if !ok {
			break
		}
		if seen[pID] {
			return nil, ErrCycleDetected
		}
		seen[pID] = true
		node, exists, err := e.store.GetOrgNode(ctx, pID)
		if err != nil {
			return nil, err
		}
		if !exists {
			break
		}
		chain = append(chain, node)
		cur = pID
	}
	return chain, nil
}

// OrgSubtree returns all descendant OrgNodes reporting (directly or transitively) into rootID within cycleID.
func (e *Engine) OrgSubtree(ctx context.Context, rootID collabwire.OrgNodeID, cycleID collabwire.OrgCycleID) ([]collabwire.OrgNode, error) {
	edges, err := e.store.ListReportingEdges(ctx, cycleID, true)
	if err != nil {
		return nil, err
	}
	childrenOf := map[collabwire.OrgNodeID][]collabwire.OrgNodeID{}
	for _, ed := range edges {
		if ed.Kind == collabwire.OrgEdgeKindReporting {
			childrenOf[ed.ParentNodeID] = append(childrenOf[ed.ParentNodeID], ed.ChildNodeID)
		}
	}
	for k := range childrenOf {
		slices.Sort(childrenOf[k])
	}
	var out []collabwire.OrgNode
	seen := map[collabwire.OrgNodeID]bool{rootID: true}
	queue := slices.Clone(childrenOf[rootID])
	for len(queue) > 0 {
		cid := queue[0]
		queue = queue[1:]
		if seen[cid] {
			continue
		}
		seen[cid] = true
		n, ok, err := e.store.GetOrgNode(ctx, cid)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, n)
		}
		queue = append(queue, childrenOf[cid]...)
	}
	return out, nil
}

// ListReportingHistory returns active or historical reporting/dotted edges in cycleID.
func (e *Engine) ListReportingHistory(ctx context.Context, cycleID collabwire.OrgCycleID, activeOnly bool) ([]collabwire.ReportingEdge, error) {
	return e.store.ListReportingEdges(ctx, cycleID, activeOnly)
}

// CreateObjective creates an OKR Objective attached to an OrgNode.
func (e *Engine) CreateObjective(ctx context.Context, req collabwire.CreateObjectiveRequest) (collabwire.Objective, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if req.OrgNodeID == "" || req.CycleID == "" || strings.TrimSpace(req.Title) == "" {
		return collabwire.Objective{}, fmt.Errorf("%w: org_node_id, cycle_id, and title are required", ErrInvalidInput)
	}
	if _, ok, err := e.store.GetOrgNode(ctx, req.OrgNodeID); err != nil {
		return collabwire.Objective{}, err
	} else if !ok {
		return collabwire.Objective{}, fmt.Errorf("%w: org node %s", ErrNotFound, req.OrgNodeID)
	}
	if req.ParentObjectiveID != "" {
		if _, ok, err := e.store.GetObjective(ctx, req.ParentObjectiveID); err != nil {
			return collabwire.Objective{}, err
		} else if !ok {
			return collabwire.Objective{}, fmt.Errorf("%w: parent objective %s", ErrNotFound, req.ParentObjectiveID)
		}
	}
	status := req.Status
	if status == "" {
		status = collabwire.OKRStatusActive
	}
	if !status.Valid() {
		return collabwire.Objective{}, fmt.Errorf("%w: invalid OKR status %q", ErrInvalidInput, status)
	}
	id := req.ID
	if id == "" {
		id = collabwire.ObjectiveID(e.nextID("obj"))
	}
	if _, exists, err := e.store.GetObjective(ctx, id); err != nil {
		return collabwire.Objective{}, err
	} else if exists {
		return collabwire.Objective{}, fmt.Errorf("%w: objective %s", ErrDuplicateEntity, id)
	}
	obj := collabwire.Objective{
		ID:                id,
		OrgNodeID:         req.OrgNodeID,
		CycleID:           req.CycleID,
		Title:             strings.TrimSpace(req.Title),
		ParentObjectiveID: req.ParentObjectiveID,
		Status:            status,
		CreatedAt:         e.now(),
	}
	if err := e.store.PutObjective(ctx, obj); err != nil {
		return collabwire.Objective{}, err
	}
	return obj, nil
}

// UpsertKeyResult creates or updates a measurable KeyResult under an Objective. When req.Current is nil, ValueState
// stays KRValueStateUnknown rather than coercing missing measurements to zero (#18605 section 3).
func (e *Engine) UpsertKeyResult(ctx context.Context, req collabwire.UpsertKeyResultRequest) (collabwire.KeyResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if req.ObjectiveID == "" || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Unit) == "" {
		return collabwire.KeyResult{}, fmt.Errorf("%w: objective_id, title, and unit are required", ErrInvalidInput)
	}
	if _, ok, err := e.store.GetObjective(ctx, req.ObjectiveID); err != nil {
		return collabwire.KeyResult{}, err
	} else if !ok {
		return collabwire.KeyResult{}, fmt.Errorf("%w: objective %s", ErrNotFound, req.ObjectiveID)
	}
	id := req.ID
	if id == "" {
		id = collabwire.KeyResultID(e.nextID("kr"))
	}
	valState := collabwire.KRValueStateUnknown
	if req.Current != nil {
		valState = collabwire.KRValueStateMeasured
	}
	kr := collabwire.KeyResult{
		ID:            id,
		ObjectiveID:   req.ObjectiveID,
		Title:         strings.TrimSpace(req.Title),
		Unit:          strings.TrimSpace(req.Unit),
		Baseline:      cloneFloatPtr(req.Baseline),
		Current:       cloneFloatPtr(req.Current),
		Target:        cloneFloatPtr(req.Target),
		ValueState:    valState,
		ConfidenceBps: req.ConfidenceBps,
		EvidenceRefs:  slices.Clone(req.EvidenceRefs),
		UpdatedAt:     e.now(),
	}
	if err := e.store.PutKeyResult(ctx, kr); err != nil {
		return collabwire.KeyResult{}, err
	}
	return kr, nil
}

// GetKeyResult returns a KeyResult by ID.
func (e *Engine) GetKeyResult(ctx context.Context, id collabwire.KeyResultID) (collabwire.KeyResult, error) {
	kr, ok, err := e.store.GetKeyResult(ctx, id)
	if err != nil {
		return collabwire.KeyResult{}, err
	}
	if !ok {
		return collabwire.KeyResult{}, fmt.Errorf("%w: key result %s", ErrNotFound, id)
	}
	return kr, nil
}

// LinkGroupOrg creates a many-to-many association between a Group and an OrgNode without creating parent-child
// ownership or granting read access to private group logs (#18605 section 3).
func (e *Engine) LinkGroupOrg(ctx context.Context, req collabwire.LinkGroupOrgRequest) (collabwire.GroupOrgLink, error) {
	defer e.lock()()

	if _, ok, err := e.store.GetGroup(ctx, req.GroupID); err != nil {
		return collabwire.GroupOrgLink{}, err
	} else if !ok {
		return collabwire.GroupOrgLink{}, fmt.Errorf("%w: group %s", ErrNotFound, req.GroupID)
	}
	if _, ok, err := e.store.GetOrgNode(ctx, req.OrgNodeID); err != nil {
		return collabwire.GroupOrgLink{}, err
	} else if !ok {
		return collabwire.GroupOrgLink{}, fmt.Errorf("%w: org node %s", ErrNotFound, req.OrgNodeID)
	}
	rel := req.Relation
	if rel == "" {
		rel = collabwire.GroupOrgRelationDiscusses
	}
	if !rel.Valid() {
		return collabwire.GroupOrgLink{}, fmt.Errorf("%w: invalid group-org relation %q", ErrInvalidInput, rel)
	}
	now := e.now()
	link := collabwire.GroupOrgLink{
		GroupID:   req.GroupID,
		OrgNodeID: req.OrgNodeID,
		Relation:  rel,
		CreatedAt: now,
	}
	if err := e.store.PutGroupOrgLink(ctx, link); err != nil {
		return collabwire.GroupOrgLink{}, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:      collabwire.CollabEventKindLinkUpdated,
		GroupID:   req.GroupID,
		OrgNodeID: req.OrgNodeID,
		Detail:    fmt.Sprintf("linked group %s <-> org %s (%s)", req.GroupID, req.OrgNodeID, rel),
		At:        now,
	})
	return link, nil
}

// GroupsForOrgNode returns all Groups associated with orgNodeID via many-to-many GroupOrgLinks.
func (e *Engine) GroupsForOrgNode(ctx context.Context, orgNodeID collabwire.OrgNodeID) ([]collabwire.Group, error) {
	links, err := e.store.ListGroupOrgLinksByOrgNode(ctx, orgNodeID)
	if err != nil {
		return nil, err
	}
	seen := map[collabwire.GroupID]bool{}
	var out []collabwire.Group
	for _, l := range links {
		if seen[l.GroupID] {
			continue
		}
		seen[l.GroupID] = true
		if g, ok, err := e.store.GetGroup(ctx, l.GroupID); err != nil {
			return nil, err
		} else if ok {
			out = append(out, g)
		}
	}
	return out, nil
}

// OrgNodesForGroup returns all OrgNodes associated with groupID via many-to-many GroupOrgLinks.
func (e *Engine) OrgNodesForGroup(ctx context.Context, groupID collabwire.GroupID) ([]collabwire.OrgNode, error) {
	links, err := e.store.ListGroupOrgLinksByGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	seen := map[collabwire.OrgNodeID]bool{}
	var out []collabwire.OrgNode
	for _, l := range links {
		if seen[l.OrgNodeID] {
			continue
		}
		seen[l.OrgNodeID] = true
		if n, ok, err := e.store.GetOrgNode(ctx, l.OrgNodeID); err != nil {
			return nil, err
		} else if ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// LinkTodo associates an executable Persona todo with any combination of Group, OrgNode, KeyResult, and direction
// LeaderID. Escalated blockers deduplicate automatically per (OrgNodeID, BlockerID).
func (e *Engine) LinkTodo(ctx context.Context, req collabwire.LinkTodoRequest) (collabwire.CollabTodoLink, bool, error) {
	defer e.lock()()

	if req.TodoID == wireids.TodoID("") {
		return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: todo_id is required", ErrInvalidInput)
	}
	if req.GroupID == "" && req.OrgNodeID == "" && req.KeyResultID == "" && req.LeaderID == "" {
		return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: at least one target (group_id, org_node_id, key_result_id, leader_id) is required", ErrInvalidInput)
	}
	if req.GroupID != "" {
		if _, ok, err := e.store.GetGroup(ctx, req.GroupID); err != nil {
			return collabwire.CollabTodoLink{}, false, err
		} else if !ok {
			return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: group %s", ErrNotFound, req.GroupID)
		}
	}
	if req.OrgNodeID != "" {
		if _, ok, err := e.store.GetOrgNode(ctx, req.OrgNodeID); err != nil {
			return collabwire.CollabTodoLink{}, false, err
		} else if !ok {
			return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: org node %s", ErrNotFound, req.OrgNodeID)
		}
	}
	if req.KeyResultID != "" {
		if _, ok, err := e.store.GetKeyResult(ctx, req.KeyResultID); err != nil {
			return collabwire.CollabTodoLink{}, false, err
		} else if !ok {
			return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: key result %s", ErrNotFound, req.KeyResultID)
		}
	}
	rel := req.Relation
	if rel == "" {
		rel = collabwire.WorkLinkRelationTracks
	}
	if !rel.Valid() {
		return collabwire.CollabTodoLink{}, false, fmt.Errorf("%w: invalid work link relation %q", ErrInvalidInput, rel)
	}
	id := req.ID
	if id == "" {
		id = collabwire.WorkLinkID(e.nextID("wlink"))
	}
	now := e.now()
	link := collabwire.CollabTodoLink{
		ID:          id,
		TodoID:      req.TodoID,
		GroupID:     req.GroupID,
		OrgNodeID:   req.OrgNodeID,
		KeyResultID: req.KeyResultID,
		LeaderID:    req.LeaderID,
		Relation:    rel,
		BlockerID:   req.BlockerID,
		CreatedAt:   now,
	}
	stored, deduped, err := e.store.PutTodoLink(ctx, link)
	if err != nil {
		return collabwire.CollabTodoLink{}, false, err
	}
	if !deduped {
		e.emit(collabwire.CollabEvent{
			Kind:      collabwire.CollabEventKindLinkUpdated,
			GroupID:   req.GroupID,
			OrgNodeID: req.OrgNodeID,
			Detail:    fmt.Sprintf("linked todo %s (%s)", req.TodoID, rel),
			At:        now,
		})
	}
	return stored, deduped, nil
}

// QueryTodoLinks queries many-to-many work links across Todo, Group, OrgNode, KeyResult, and Leader dimensions.
func (e *Engine) QueryTodoLinks(ctx context.Context, filter collabwire.TodoLinkFilter) ([]collabwire.CollabTodoLink, error) {
	return e.store.ListTodoLinks(ctx, filter)
}

// CanParticipantReadGroup enforces RFC #18605's reporting isolation invariant: administrative reporting edges or
// GroupOrgLinks never implicitly grant managers read access to subordinates' private collaboration groups.
func (e *Engine) CanParticipantReadGroup(ctx context.Context, participantID collabwire.ParticipantID, groupID collabwire.GroupID) (bool, error) {
	g, ok, err := e.store.GetGroup(ctx, groupID)
	if err != nil || !ok {
		return false, err
	}
	if g.Visibility == collabwire.GroupVisibilityShared {
		return true, nil
	}
	_, isMember, err := e.store.GetMember(ctx, groupID, participantID)
	return isMember, err
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
