package navprefs

import (
	"fmt"
	"slices"
)

func checkSidebarOmitted(keys []string) error {
	if len(keys) > PagesMost {
		return fmt.Errorf("sidebar_omitted: at most %d pages", PagesMost)
	}
	for _, key := range keys {
		if !canOmitPage(key) {
			return fmt.Errorf("sidebar_omitted: cannot omit %q", key)
		}
	}
	return nil
}

func canOmitPage(key string) bool {
	return key != "settings" && key != "" && ValidStartPage(key)
}

func ProjectSidebarOmitted(keys []string) []string {
	if keys == nil {
		return nil
	}
	out := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		key = sidebarPageKey(key)
		if canOmitPage(key) && !seen[key] {
			out = append(out, key)
			seen[key] = true
		}
	}
	return out
}

func EditSidebarOmitted(stored []string, op, page string) ([]string, error) {
	page = sidebarPageKey(page)
	if !canOmitPage(page) {
		return nil, fmt.Errorf("sidebar_omitted: cannot omit %q", page)
	}
	keys := ProjectSidebarOmitted(stored)
	index := slices.Index(keys, page)
	switch op {
	case "omit_page":
		if index < 0 {
			keys = append(keys, page)
		}
	case "restore_page":
		if index >= 0 {
			keys = slices.Delete(keys, index, index+1)
		}
		if keys == nil {
			keys = []string{}
		}
	default:
		return nil, fmt.Errorf("unknown sidebar operation %q", op)
	}
	return keys, checkSidebarOmitted(keys)
}
