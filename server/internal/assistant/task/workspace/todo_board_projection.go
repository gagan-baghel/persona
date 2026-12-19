package workspace

import (
	"cmp"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Server-owned board projection tree for todos_v2 (#15774): computes status groups (with top-level
// goal folding and blocked/needs-you child surfacing), direction groups (preferring explicit
// direction_id), the By-to-do sidebar folded tree, and unified summary counts in one deterministic
// pass so clients stay thin renderers.

// Row is one listed to-do as the board reads it (the root's listedBoardRow).
type Row interface {
	// ID is the to-do's id; PartOf is the id of the to-do it is a step of, "" for none.
	ID() string
	PartOf() string
	// Section is the board section the to-do files under and its order within that section (the root's
	// classifyBoardSection).
	Section() (assistantwire.TodoBoardSectionKey, int)
	// Stated reports whether the read stated the to-do's section instead of leaving it to the to-do's view.
	Stated() bool
	// View is the to-do's projected view, nil when the read projected none.
	View() *assistantwire.TodoSummary
	Quiet() bool
	// ItemType is the to-do's item type as the board shows it.
	ItemType() string
	// Direction is the to-do's effective direction, DirectionName its label.
	Direction() string
	DirectionName() string
	// Project is the to-do's explicit project, "" for none.
	Project() string
	ChildSummary() *assistantwire.TodoChildSummary
	ParentTitle() string
	CreatedAt() time.Time
	// Carriable reports whether an unclosed parent may carry the to-do in its counts: it is a step of another to-do
	// and no outside decision.
	Carriable() bool
}

// DirectionRow is one listed to-do as its effective direction is resolved (the root's listedDirectionRow).
type DirectionRow interface {
	ID() string
	PartOf() string
	// OwnDirection is the direction id the to-do stores; DirectionStored reports whether it stores its direction, even
	// none.
	OwnDirection() string
	DirectionStored() bool
	// Owner is the conversation that supervises the to-do, including the owner of a task-leader Agent; "" for none.
	Owner() string
	// Origin is the conversation the to-do came from.
	Origin() string
}

type todoBoardItemMeta struct {
	item         Row
	childSummary *assistantwire.TodoChildSummary
	section      assistantwire.TodoBoardSectionKey
	subOrder     int
	viewRank     int
	rootGoalID   string
	surfaced     bool
	needsYou     bool
	carried      bool
	directionID  string
	itemType     string
}

// Project computes the board of items, folding children when foldChildren is set (in the direction tree, with
// open children as their own entries, when includeOpenChildren is set). With listCounts, the list's rollup, the counts
// follow the list's direct-parent rollup; without, every to-do counts in its own section.
func Project(items []Row, directions map[string]string, foldChildren, includeOpenChildren bool, listCounts *assistantwire.TodoCounts) *assistantwire.TodoBoardProjection {
	metaByID := make(map[string]*todoBoardItemMeta, len(items))
	orderedIDs := make([]string, 0, len(items))
	legacy := listCounts != nil

	for _, item := range items {
		if item.ID() == "" {
			continue
		}
		if _, dup := metaByID[item.ID()]; dup {
			continue
		}
		sec, sub := item.Section()
		rank := math.MaxInt
		needsYou := sec == assistantwire.TodoBoardSectionKeyNeedsYou
		if item.View() != nil {
			rank = item.View().Rank
		}
		if legacy {
			needsYou = needsYou && !item.Quiet()
			if item.View() != nil {
				needsYou = ViewNeedsYou(*item.View(), item.Quiet())
			}
		}
		metaByID[item.ID()] = &todoBoardItemMeta{
			item:         item,
			childSummary: item.ChildSummary(),
			section:      sec,
			subOrder:     sub,
			viewRank:     rank,
			directionID:  item.Direction(),
			itemType:     item.ItemType(),
			needsYou:     needsYou,
		}
		orderedIDs = append(orderedIDs, item.ID())
	}

	// The legacy board summary follows the list's direct-parent rollup even when folding is disabled.
	countedBySection := make(map[assistantwire.TodoBoardSectionKey]int, len(assistantwire.TodoBoardSectionKeys))
	for _, id := range orderedIDs {
		m := metaByID[id]
		parent := metaByID[m.item.PartOf()]
		if !legacy {
			if parent != nil && parent != m {
				addBoardChildSummary(parent, m)
			}
			continue
		}
		if parent != nil {
			m.carried = Carried(m.item, parent.item, parent.section)
		}
		if !m.carried {
			countedBySection[m.section]++
		}
	}

	// Sort all items deterministically before resolving folding so output never depends on input order.
	slices.SortFunc(orderedIDs, func(a, b string) int {
		return compareBoardMeta(metaByID[a], metaByID[b])
	})

	// Resolve the ancestor that carries hidden descendants and the children that surface as blockers.
	foldedChildren := make(map[string][]wireids.TodoID)
	surfacedChildren := make(map[string][]wireids.TodoID)
	if foldChildren {
		for _, id := range orderedIDs {
			m := metaByID[id]
			if includeOpenChildren && !ClosedSection(m.section) {
				continue
			}
			rootID := resolveBoardFoldTarget(id, metaByID, includeOpenChildren)
			if rootID == "" {
				continue
			}
			// Never fold an open child under a closed parent; open work must stay visible.
			if ClosedSection(metaByID[rootID].section) && !ClosedSection(m.section) {
				continue
			}
			m.rootGoalID = rootID
			if m.section == assistantwire.TodoBoardSectionKeyNeedsYou {
				m.surfaced = true
				surfacedChildren[rootID] = append(surfacedChildren[rootID], wireids.TodoID(id))
			} else {
				foldedChildren[rootID] = append(foldedChildren[rootID], wireids.TodoID(id))
			}
		}
	}

	// 1. Build status_groups.
	rawBySection := make(map[assistantwire.TodoBoardSectionKey]int, len(assistantwire.TodoBoardSectionKeys))
	entriesBySection := make(map[assistantwire.TodoBoardSectionKey][]assistantwire.TodoBoardEntry, len(assistantwire.TodoBoardSectionKeys))
	for _, key := range assistantwire.TodoBoardSectionKeys {
		entriesBySection[key] = []assistantwire.TodoBoardEntry{}
	}

	for _, id := range orderedIDs {
		m := metaByID[id]
		rawBySection[m.section]++
		// Folded non-surfaced children live inside their ancestor's entry.
		if m.rootGoalID != "" && !m.surfaced {
			continue
		}
		entry := assistantwire.TodoBoardEntry{
			TodoID:       wireids.TodoID(id),
			ChildSummary: m.childSummary,
			ParentTitle:  m.item.ParentTitle(),
		}
		if includeOpenChildren && OpenSection(m.section) {
			parent := metaByID[m.item.PartOf()]
			if parent != nil && parent != m && parent.directionID == m.directionID && OpenSection(parent.section) {
				entry.PartOf = wireids.TodoID(parent.item.ID())
			}
		}
		if fc := foldedChildren[id]; len(fc) > 0 {
			entry.FoldedChildIds = fc
			entry.FoldedCount = len(fc)
		}
		if sc := surfacedChildren[id]; len(sc) > 0 {
			entry.SurfacedChildIds = sc
		}
		entriesBySection[m.section] = append(entriesBySection[m.section], entry)
	}

	statusGroups := make([]assistantwire.TodoBoardStatusGroup, 0, len(assistantwire.TodoBoardSectionKeys))
	for _, key := range assistantwire.TodoBoardSectionKeys {
		entries := entriesBySection[key]
		statusGroups = append(statusGroups, assistantwire.TodoBoardStatusGroup{
			Key:          key,
			TotalCount:   rawBySection[key],
			VisibleCount: len(entries),
			Entries:      entries,
		})
	}

	var counts assistantwire.TodoBoardCounts
	if legacy {
		counts = SectionCounts(countedBySection, *listCounts)
	} else {
		listCounts := assistantwire.TodoCounts{NeedsYou: rawBySection[assistantwire.TodoBoardSectionKeyNeedsYou]}
		for _, group := range statusGroups {
			if OpenSection(group.Key) {
				listCounts.Open += group.TotalCount
			}
		}
		counts = SectionCounts(rawBySection, listCounts)
	}

	// 2. Build direction_groups.
	dirBuckets := make(map[string][]*todoBoardItemMeta)
	for _, id := range orderedIDs {
		m := metaByID[id]
		dirBuckets[m.directionID] = append(dirBuckets[m.directionID], m)
	}

	directionGroups := make([]assistantwire.TodoBoardDirectionGroup, 0, len(dirBuckets))
	for dirID, bucket := range dirBuckets {
		slices.SortFunc(bucket, compareBoardDirectionMember)
		var dc assistantwire.TodoBoardDirectionCounts
		todoIDs := make([]wireids.TodoID, 0, len(bucket))
		for _, m := range bucket {
			todoIDs = append(todoIDs, wireids.TodoID(m.item.ID()))
			dc.Total++
			if m.needsYou && !m.carried {
				dc.NeedsYou++
			}
			switch m.section {
			case assistantwire.TodoBoardSectionKeyInProgress:
				dc.InProgress++
			case assistantwire.TodoBoardSectionKeyPendingReview:
				dc.PendingReview++
			case assistantwire.TodoBoardSectionKeyWaiting:
				dc.Waiting++
			case assistantwire.TodoBoardSectionKeyDone:
				dc.Done++
			}
		}
		label := ""
		if dirID != "" && directions != nil {
			label = strings.TrimSpace(directions[dirID])
		}
		directionGroups = append(directionGroups, assistantwire.TodoBoardDirectionGroup{
			DirectionID: wireids.ConversationID(dirID),
			Label:       label,
			Counts:      dc,
			TodoIds:     todoIDs,
		})
	}

	slices.SortFunc(directionGroups, compareBoardDirectionGroup)

	// 3. Build sidebar_tree (open top-level items + surfaced blockers, ordered by urgency).
	sidebarTree := make([]assistantwire.TodoBoardSidebarNode, 0)
	for _, id := range orderedIDs {
		m := metaByID[id]
		if !OpenSection(m.section) {
			continue
		}
		if m.rootGoalID != "" && !m.surfaced {
			continue
		}
		fc := foldedChildren[id]
		sc := surfacedChildren[id]
		needsYouCount := 0
		activeCount := 0
		if m.needsYou {
			needsYouCount++
		}
		if m.section == assistantwire.TodoBoardSectionKeyInProgress || m.section == assistantwire.TodoBoardSectionKeyPendingReview {
			activeCount++
		}
		for _, cid := range fc {
			cm := metaByID[string(cid)]
			if cm.needsYou && !(cm.carried && m.needsYou) {
				needsYouCount++
			}
			if cm.section == assistantwire.TodoBoardSectionKeyInProgress || cm.section == assistantwire.TodoBoardSectionKeyPendingReview {
				activeCount++
			}
		}
		for _, cid := range sc {
			cm := metaByID[string(cid)]
			if cm.needsYou && !(cm.carried && m.needsYou) {
				needsYouCount++
			}
			if cm.section == assistantwire.TodoBoardSectionKeyInProgress || cm.section == assistantwire.TodoBoardSectionKeyPendingReview {
				activeCount++
			}
		}
		node := assistantwire.TodoBoardSidebarNode{
			TodoID:        wireids.TodoID(id),
			Section:       m.section,
			ItemType:      assistantwire.TodoBoardItemType(m.itemType),
			DirectionID:   wireids.ConversationID(m.directionID),
			FoldedCount:   len(fc),
			NeedsYouCount: needsYouCount,
			ActiveCount:   activeCount,
			ChildSummary:  m.childSummary,
			ParentTitle:   m.item.ParentTitle(),
		}
		if len(fc) > 0 {
			node.ChildIds = fc
		}
		if len(sc) > 0 {
			node.SurfacedChildIds = sc
		}
		sidebarTree = append(sidebarTree, node)
	}

	return &assistantwire.TodoBoardProjection{
		StatusGroups:    statusGroups,
		DirectionGroups: directionGroups,
		SidebarTree:     sidebarTree,
		Counts:          counts,
	}
}

// SectionCounts are the board's counts of the to-dos in each section, with the list's needs-you and open counts.
func SectionCounts(sections map[assistantwire.TodoBoardSectionKey]int, list assistantwire.TodoCounts) assistantwire.TodoBoardCounts {
	return assistantwire.TodoBoardCounts{
		NeedsYou:      list.NeedsYou,
		CanWait:       sections[assistantwire.TodoBoardSectionKeyCanWait],
		InProgress:    sections[assistantwire.TodoBoardSectionKeyInProgress],
		PendingReview: sections[assistantwire.TodoBoardSectionKeyPendingReview],
		Waiting:       sections[assistantwire.TodoBoardSectionKeyWaiting],
		Todo:          sections[assistantwire.TodoBoardSectionKeyTodo],
		Someday:       sections[assistantwire.TodoBoardSectionKeySomeday],
		Done:          sections[assistantwire.TodoBoardSectionKeyDone],
		Cancelled:     sections[assistantwire.TodoBoardSectionKeyCancelled],
		OpenTotal:     list.Open,
	}
}

func addBoardChildSummary(parent, child *todoBoardItemMeta) {
	if parent.childSummary == nil {
		parent.childSummary = &assistantwire.TodoChildSummary{}
	}
	sum := parent.childSummary
	sum.Total++
	if ClosedSection(child.section) {
		sum.Done++
	}
	if OpenSection(child.section) {
		sum.Open++
	}
	switch child.section {
	case assistantwire.TodoBoardSectionKeyNeedsYou:
		sum.NeedsYou++
	case assistantwire.TodoBoardSectionKeyInProgress, assistantwire.TodoBoardSectionKeyPendingReview:
		sum.Working++
	}
}

// Carried reports whether parent, in parentSection, carries row in the board's counts.
func Carried(row, parent Row, parentSection assistantwire.TodoBoardSectionKey) bool {
	// A canonical parent does not carry its step's own action.
	return !ClosedSection(parentSection) && row.Carriable() &&
		(!parent.Stated() || row.View().Section != assistantwire.TodoListSectionNeedsYou)
}

func boardSectionPriority(section assistantwire.TodoBoardSectionKey) int {
	if i := slices.Index(assistantwire.TodoBoardSectionKeys[:], section); i >= 0 {
		return i
	}
	return len(assistantwire.TodoBoardSectionKeys)
}

// ClosedSection reports whether section is a closed one: done or cancelled.
func ClosedSection(section assistantwire.TodoBoardSectionKey) bool {
	return section == assistantwire.TodoBoardSectionKeyDone || section == assistantwire.TodoBoardSectionKeyCancelled
}

// OpenSection reports whether section is an open one: neither closed nor someday.
func OpenSection(section assistantwire.TodoBoardSectionKey) bool {
	switch section {
	case assistantwire.TodoBoardSectionKeyNeedsYou, assistantwire.TodoBoardSectionKeyCanWait, assistantwire.TodoBoardSectionKeyInProgress, assistantwire.TodoBoardSectionKeyPendingReview, assistantwire.TodoBoardSectionKeyWaiting, assistantwire.TodoBoardSectionKeyTodo:
		return true
	default:
		return false
	}
}

// resolveBoardFoldTarget walks part_of to the root of the folded group. In the direction tree the group ends
// at the first nonterminal ancestor or direction boundary.
func resolveBoardFoldTarget(id string, metaByID map[string]*todoBoardItemMeta, directionTree bool) string {
	start := metaByID[id]
	if start == nil {
		return ""
	}
	parent := strings.TrimSpace(start.item.PartOf())
	if parent == "" || parent == id || metaByID[parent] == nil {
		return ""
	}
	visited := map[string]bool{id: true}
	cur := parent
	for cur != "" {
		if visited[cur] {
			return ""
		}
		visited[cur] = true
		node := metaByID[cur]
		if node == nil {
			return ""
		}
		if directionTree && node.directionID != start.directionID {
			return ""
		}
		next := strings.TrimSpace(node.item.PartOf())
		ancestor := metaByID[next]
		if next == "" || next == cur || ancestor == nil {
			return cur
		}
		if directionTree && (!ClosedSection(node.section) || ancestor.directionID != node.directionID) {
			return cur
		}
		cur = next
	}
	return ""
}

// directDirection resolves a to-do's own direction without traversing part_of links:
//  1. Explicit direction_id (trimmed; never overridden).
//  2. The supervisor's direction, including the owner of a task-leader Agent, when present in directions.
//  3. origin when present in directions.
func directDirection(t DirectionRow, directions map[string]string) string {
	if dirID := strings.TrimSpace(t.OwnDirection()); dirID != "" {
		return dirID
	}
	if t.DirectionStored() || len(directions) == 0 {
		return ""
	}
	if sup := strings.TrimSpace(t.Owner()); sup != "" {
		if _, ok := directions[sup]; ok {
			return sup
		}
	}
	if origin := strings.TrimSpace(t.Origin()); origin != "" {
		if _, ok := directions[origin]; ok {
			return origin
		}
	}
	return ""
}

// EffectiveDirections is each of items' effective direction, by to-do id. It uses persisted ownership. The older
// attribution rules below apply only to rows created before direction was explicitly stored:
//  1. Explicit direction_id (trimmed; never overridden).
//  2. The supervisor's direction (when present in directions).
//  3. origin (when present in directions).
//  4. part_of ancestor chain inheritance (nearest ancestor with a resolved direction).
//  5. Unanimous subtree child fallback for undirected umbrella parents: if all directed descendants
//     agree on one single direction in directions, inherit it for the parent and propagate to any
//     undirected siblings under that parent.
func EffectiveDirections(items []DirectionRow, directions map[string]string) map[string]string {
	if !slices.ContainsFunc(items, func(t DirectionRow) bool { return !t.DirectionStored() && t.OwnDirection() == "" }) {
		resolved := make(map[string]string, len(items))
		for _, t := range items {
			resolved[t.ID()] = t.OwnDirection()
		}
		return resolved
	}
	byID := make(map[string]DirectionRow, len(items))
	direct := make(map[string]string, len(items))
	orderedIDs := make([]string, 0, len(items))

	for _, item := range items {
		if item.ID() == "" {
			continue
		}
		if _, dup := byID[item.ID()]; dup {
			continue
		}
		byID[item.ID()] = item
		direct[item.ID()] = directDirection(item, directions)
		orderedIDs = append(orderedIDs, item.ID())
	}

	children := make(map[string][]string)
	for _, id := range orderedIDs {
		parentID := strings.TrimSpace(byID[id].PartOf())
		if parentID == "" || parentID == id {
			continue
		}
		if _, ok := byID[parentID]; !ok {
			continue
		}
		children[parentID] = append(children[parentID], id)
	}

	// Pass 2: cycle-safe ancestor chain inheritance from direct directions.
	resolved := make(map[string]string, len(orderedIDs))
	for _, id := range orderedIDs {
		if d := direct[id]; d != "" || byID[id].DirectionStored() {
			resolved[id] = d
			continue
		}
		visited := map[string]bool{id: true}
		cur := strings.TrimSpace(byID[id].PartOf())
		for cur != "" && !visited[cur] {
			visited[cur] = true
			parent, ok := byID[cur]
			if !ok {
				break
			}
			if d := direct[cur]; d != "" {
				resolved[id] = d
				break
			}
			cur = strings.TrimSpace(parent.PartOf())
		}
	}

	// Pass 3: unanimous subtree child fallback for undirected umbrella parents.
	if len(directions) > 0 {
		umbrella := make(map[string]string)
		for _, id := range orderedIDs {
			if resolved[id] != "" || byID[id].DirectionStored() || len(children[id]) == 0 {
				continue
			}
			visited := map[string]bool{id: true}
			queue := append([]string(nil), children[id]...)
			sole := ""
			conflict := false
			for len(queue) > 0 && !conflict {
				descID := queue[0]
				queue = queue[1:]
				if visited[descID] {
					continue
				}
				visited[descID] = true
				if d := resolved[descID]; d != "" {
					if sole == "" {
						sole = d
					} else if sole != d {
						conflict = true
						break
					}
				}
				if kids := children[descID]; len(kids) > 0 {
					queue = append(queue, kids...)
				}
			}
			if !conflict && sole != "" {
				if _, known := directions[sole]; known {
					umbrella[id] = sole
				}
			}
		}
		if len(umbrella) > 0 {
			for id, dirID := range umbrella {
				resolved[id] = dirID
			}
			// Pass 4: propagate newly resolved umbrella parent directions to undirected descendants.
			for _, id := range orderedIDs {
				if resolved[id] != "" || byID[id].DirectionStored() {
					continue
				}
				visited := map[string]bool{id: true}
				cur := strings.TrimSpace(byID[id].PartOf())
				for cur != "" && !visited[cur] {
					visited[cur] = true
					parent, ok := byID[cur]
					if !ok {
						break
					}
					if d := resolved[cur]; d != "" {
						resolved[id] = d
						break
					}
					cur = strings.TrimSpace(parent.PartOf())
				}
			}
		}
	}

	return resolved
}

func compareBoardMeta(a, b *todoBoardItemMeta) int {
	return cmp.Or(
		cmp.Compare(boardSectionPriority(a.section), boardSectionPriority(b.section)),
		cmp.Compare(a.subOrder, b.subOrder),
		cmp.Compare(a.viewRank, b.viewRank),
		b.item.CreatedAt().Compare(a.item.CreatedAt()),
		strings.Compare(a.item.ID(), b.item.ID()),
	)
}

func compareBoardDirectionMember(a, b *todoBoardItemMeta) int {
	aIsChild := a.rootGoalID != ""
	bIsChild := b.rootGoalID != ""
	childOrder := 0
	if !aIsChild && bIsChild {
		childOrder = -1
	} else if aIsChild && !bIsChild {
		childOrder = 1
	}
	return cmp.Or(
		cmp.Compare(boardSectionPriority(a.section), boardSectionPriority(b.section)),
		childOrder,
		cmp.Compare(a.subOrder, b.subOrder),
		cmp.Compare(a.viewRank, b.viewRank),
		b.item.CreatedAt().Compare(a.item.CreatedAt()),
		strings.Compare(a.item.ID(), b.item.ID()),
	)
}

func compareBoardDirectionGroup(a, b assistantwire.TodoBoardDirectionGroup) int {
	// Ungrouped ("") is always sorted last.
	if a.DirectionID == "" && b.DirectionID != "" {
		return 1
	}
	if a.DirectionID != "" && b.DirectionID == "" {
		return -1
	}
	aHasNeeds := a.Counts.NeedsYou > 0
	bHasNeeds := b.Counts.NeedsYou > 0
	if aHasNeeds != bHasNeeds {
		if aHasNeeds {
			return -1
		}
		return 1
	}
	if aHasNeeds && a.Counts.NeedsYou != b.Counts.NeedsYou {
		return cmp.Compare(b.Counts.NeedsYou, a.Counts.NeedsYou)
	}
	aHasActive := a.Counts.InProgress > 0
	bHasActive := b.Counts.InProgress > 0
	if aHasActive != bHasActive {
		if aHasActive {
			return -1
		}
		return 1
	}
	if aHasActive && a.Counts.InProgress != b.Counts.InProgress {
		return cmp.Compare(b.Counts.InProgress, a.Counts.InProgress)
	}
	return cmp.Or(
		cmp.Compare(b.Counts.Total, a.Counts.Total),
		cmp.Compare(a.DirectionID, b.DirectionID),
	)
}

// ProjectGroups are the board's project groups of list, the projects titled by titles. Each to-do belongs to one
// group: its explicit project, its bound repository set (repos, by to-do id), or its direction's remaining work. The
// repository set keeps all bindings even when several repositories share a name.
func ProjectGroups(list []Row, repos map[string][]repository.TaskRepository, titles map[string]string) []assistantwire.TodoBoardProjectGroup {
	groups := make(map[string]*assistantwire.TodoBoardProjectGroup)
	for _, row := range list {
		direction := row.Direction()
		key := "direction:" + url.QueryEscape(direction)
		group := assistantwire.TodoBoardProjectGroup{DirectionID: wireids.ConversationID(direction), Project: row.Project()}
		if row.Project() != "" {
			key += "/project:" + url.QueryEscape(row.Project())
			group.Label = cmp.Or(titles[row.Project()], row.Project())
		} else if bindings := repos[row.ID()]; len(bindings) > 0 {
			repositories := make([]assistantwire.TodoBoardRepository, 0, len(bindings))
			for _, b := range bindings {
				repositories = append(repositories, assistantwire.TodoBoardRepository{RepoID: assistantwire.TodoRepositoryID(b.RepoID), Label: taskapp.WorkspaceRepositoryLabel(b)})
			}
			slices.SortFunc(repositories, func(a, b assistantwire.TodoBoardRepository) int { return cmp.Compare(a.RepoID, b.RepoID) })
			group.Repositories = repositories
			key += "/repositories"
			for _, repo := range repositories {
				key += "/" + url.QueryEscape(string(repo.RepoID))
			}
		} else {
			group.Label = row.DirectionName()
		}
		current := groups[key]
		if current == nil {
			group.Key = key
			current = &group
			groups[key] = current
		}
		current.TodoIds = append(current.TodoIds, wireids.TodoID(row.ID()))
		current.Counts.Total++
		section, _ := row.Section()
		if OpenSection(section) {
			current.Counts.Open++
		}
		if section == assistantwire.TodoBoardSectionKeyNeedsYou && !row.Quiet() {
			current.Counts.NeedsYou++
		}
	}
	out := make([]assistantwire.TodoBoardProjectGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b assistantwire.TodoBoardProjectGroup) int { return cmp.Compare(a.Key, b.Key) })
	return out
}

// ViewCountsAsOpen reports whether a projected view is open (matching projection.Counts.Open
// and assistantwire.TodoBoardProjection.Counts.OpenTotal: neither done nor someday).
func ViewCountsAsOpen(v assistantwire.TodoSummary) bool {
	return !ViewIsClosed(v) && v.Section != assistantwire.TodoListSectionSomeday
}

// ViewIsClosed reports whether a projected view is done.
func ViewIsClosed(v assistantwire.TodoSummary) bool {
	return v.Phase == assistantwire.TodoPhaseDone || v.Section == assistantwire.TodoListSectionDone
}

// ViewNeedsYou is the immediate, non-quiet attention counted by projection.Counts.
func ViewNeedsYou(v assistantwire.TodoSummary, quiet bool) bool {
	return v.Section == assistantwire.TodoListSectionNeedsYou && !quiet
}
