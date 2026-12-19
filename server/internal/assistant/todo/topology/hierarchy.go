package topology

import (
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
)

// Hierarchy describes the saved parent of each todo.
type Hierarchy struct{ parents map[string]string }

func NewHierarchy(parents map[string]string) Hierarchy { return Hierarchy{parents: parents} }

// Parent returns the saved parent and whether the task exists in the hierarchy.
func (h Hierarchy) Parent(id string) (string, bool) {
	parent, exists := h.parents[id]
	return parent, exists
}

func (h Hierarchy) Ancestors(id string) []string {
	var chain []string
	for id != "" && !slices.Contains(chain, id) {
		parent, ok := h.parents[id]
		if !ok {
			break
		}
		chain = append(chain, id)
		id = parent
	}
	return chain
}

func (h Hierarchy) Children(parent string) []string {
	var ids []string
	for id, ancestor := range h.parents {
		if ancestor == parent {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (h Hierarchy) Reorganize(ids []string, parent *string, expand bool) ([]string, error) {
	for _, id := range ids {
		if _, ok := h.parents[id]; !ok {
			return nil, fmt.Errorf("%w: %s", db.ErrTodoNotFound, id)
		}
	}
	if parent != nil && *parent != "" {
		if _, ok := h.parents[*parent]; !ok {
			return nil, fmt.Errorf("part_of: target todo %q not found", *parent)
		}
		for _, id := range h.Ancestors(*parent) {
			if slices.Contains(ids, id) {
				if id == *parent {
					return nil, fmt.Errorf("part_of: cannot attach todo %q to itself", id)
				}
				return nil, fmt.Errorf("part_of: attaching %q under %q would create a cycle", id, *parent)
			}
		}
	}
	if !expand {
		return ids, nil
	}
	children := make(map[string][]string)
	for id, p := range h.parents {
		children[p] = append(children[p], id)
	}
	for _, group := range children {
		slices.Sort(group)
	}
	affected := slices.Clone(ids)
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	for i := 0; i < len(affected); i++ {
		for _, child := range children[affected[i]] {
			if !seen[child] {
				seen[child] = true
				affected = append(affected, child)
			}
		}
	}
	return affected, nil
}
