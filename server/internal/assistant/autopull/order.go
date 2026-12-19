package autopull

// OrderDirectionIndices returns the round-robin scan order of count directions starting at start.
// When prioritizeOwnerRequests is true, directions for which hasOwnerBoost(idx) is true are
// stably placed ahead of other directions while preserving round-robin fairness within each group.
func OrderDirectionIndices(count, start int, prioritizeOwnerRequests bool, hasOwnerBoost func(index int) bool) []int {
	if count <= 0 {
		return nil
	}
	start %= count
	if start < 0 {
		start = 0
	}
	order := make([]int, count)
	for offset := 0; offset < count; offset++ {
		order[offset] = (start + offset) % count
	}
	if !prioritizeOwnerRequests || hasOwnerBoost == nil {
		return order
	}
	boosted := make([]int, 0, count)
	rest := make([]int, 0, count)
	for _, idx := range order {
		if hasOwnerBoost(idx) {
			boosted = append(boosted, idx)
		} else {
			rest = append(rest, idx)
		}
	}
	return append(boosted, rest...)
}
