package nodekit

import "strings"

// MemoryRowID recognizes the stable provider ID prefix. Old unkeyed rows
// deliberately select the existing whole-section fallback.
func MemoryRowID(row string) string {
	body, ok := strings.CutPrefix(row, "  - [")
	id, text, end := strings.Cut(body, "] ")
	if !ok || !end || id == "" || text == "" || strings.ContainsAny(id, " []\t\r\n") {
		return ""
	}
	return id
}

// SectionRows is a section's heading line and its rows: each indented line, with the lines indented deeper under it.
func SectionRows(text string) (head string, rows []string) {
	head, rest, _ := strings.Cut(text, "\n")
	indent := -1
	for line := range strings.SplitSeq(rest, "\n") {
		if line == "" {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, " \t"))
		if indent < 0 {
			indent = n
		}
		if n > indent && len(rows) > 0 {
			rows[len(rows)-1] += "\n" + line
			continue
		}
		rows = append(rows, line)
	}
	return head, rows
}

// RowIDs are the ids of rows, ok when each has one of its own that a list of ids can hold ("；" separates them).
func RowIDs(rows []string, id func(string) string) (ids []string, ok bool) {
	taken := make(map[string]bool, len(rows))
	for _, r := range rows {
		k := id(r)
		if k == "" || taken[k] || strings.Contains(k, "；") {
			return nil, false
		}
		taken[k] = true
		ids = append(ids, k)
	}
	return ids, true
}
