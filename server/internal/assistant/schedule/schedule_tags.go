package schedule

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
)

const maxTaskTags = 16
const maxTaskTagLength = 64

func normalizeTaskTags(tags []string) ([]string, error) {
	out := make([]string, 0)
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || slices.Contains(out, tag) {
			continue
		}
		if utf8.RuneCountInString(tag) > maxTaskTagLength {
			return nil, i18n.Err("assistant-schedule.tag_too_long")
		}
		if len(out) == maxTaskTags {
			return nil, i18n.Err("assistant-schedule.too_many_tags")
		}
		out = append(out, tag)
	}
	return out, nil
}

func taskTagFilter(tag string) func(Task) bool {
	tag = strings.TrimSpace(tag)
	return func(t Task) bool { return tag == "" || slices.Contains(t.Tags, tag) }
}
