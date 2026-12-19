package todolist

// RelatedConversationIDs returns the to-do IDs belonging to sid by origin, conversation_id, or supervision,
// together with direct part_of child slices and any unowned parent container inferred from a matching child.
func RelatedConversationIDs[T any](
	items []T,
	sid string,
	fieldsOf func(T) (id, origin, convID, supervisor, directionID, partOf string),
) map[string]bool {
	direct := make(map[string]bool)
	unowned := make(map[string]bool)
	parents := make([]struct{ id, partOf string }, 0)
	for _, item := range items {
		id, origin, convID, supervisor, directionID, partOf := fieldsOf(item)
		if origin == sid || convID == sid || supervisor == sid {
			direct[id] = true
		} else if origin == "" && convID == "" && supervisor == "" && directionID == "" {
			unowned[id] = true
		}
		if partOf != "" {
			parents = append(parents, struct{ id, partOf string }{id: id, partOf: partOf})
		}
	}
	matched := make(map[string]bool, len(direct))
	for id := range direct {
		matched[id] = true
	}
	for _, ref := range parents {
		if direct[ref.partOf] {
			matched[ref.id] = true
		}
		if direct[ref.id] && unowned[ref.partOf] {
			matched[ref.partOf] = true
		}
	}
	return matched
}
