// Package convtags holds the rules for the user's conversation tags (#9719), the All chats filter entries (#12018) and
// the sidebar's conversation groups (#25940): what a tag may be, how many a chat carries, which group a chat is in, and
// the routes, tag book and conditional writes that change a chat's tags and groups.
//
//persona:layer application
package convtags

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// TagMaxRunes is the most runes a tag keeps after trimming.
	TagMaxRunes = 32
	// TagsMax is the most tags one conversation can carry.
	TagsMax = 10
	// FiltersMax is the most entries the All chats filter row keeps.
	FiltersMax = 50
	// GroupsMax is the most groups the sidebar keeps.
	GroupsMax = 20
)

var (
	// ErrTagTooLong and ErrTagTooMany refuse a write before anything changes (HTTP 400, a tool error).
	ErrTagTooLong = i18n.Err("assistant-conversation_tags.tag_too_long", i18n.Args{"max": TagMaxRunes})
	ErrTagTooMany = i18n.Err("assistant-conversation_tags.too_many", i18n.Args{"max": TagsMax})

	errFiltersTooMany    = errors.New("too many conversation tag filters")
	errGroupsTooMany     = i18n.Err("assistant-conversation_tags.groups_too_many", i18n.Args{"max": GroupsMax})
	errGroupColor        = errors.New("unknown conversation group color")
	errGroupName         = i18n.Err("assistant-conversation_tags.group_name_empty")
	errGroupsUnsupported = i18n.Err("http-status.method_not_allowed")
	errWriteUnconfirmed  = i18n.Err("rpc-errors.in_doubt")

	// ErrGroupsChanged reports that the client's ordered group snapshot or an underlying revision no longer matches.
	ErrGroupsChanged = errors.New("conversation groups changed")
	// ErrGroupExists and ErrNoGroup report a rename's taken destination or missing source, respectively.
	ErrGroupExists = i18n.Err("assistant-conversation_tags.group_exists")
	ErrNoGroup     = i18n.Err("assistant-conversation_tags.no_group")
)

// NormalizeTags applies every write's rules to a conversation's tags: surrounding whitespace is trimmed, empty entries
// are dropped, duplicates after trimming collapse to the first occurrence, and the length and count limits are
// enforced. The returned slice is never nil when no error occurs.
func NormalizeTags(in []string) ([]string, error) {
	return normalizeList(in, TagsMax, ErrTagTooMany)
}

// NormalizeFilters is NormalizeTags for the filter entries. Entries are labels, not conversations: they may name a tag
// no currently loaded conversation carries.
func NormalizeFilters(in []string) ([]string, error) {
	return normalizeList(in, FiltersMax, errFiltersTooMany)
}

func normalizeList(in []string, max int, tooMany error) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > TagMaxRunes {
			return nil, ErrTagTooLong
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	if len(out) > max {
		return nil, tooMany
	}
	return out, nil
}

// RowTags gives a row its optional Tags pointer: nil for an empty list so the wire omits it; otherwise a copy the row
// may keep after the next snapshot replaces the book.
func RowTags(tags []string) *[]string {
	if len(tags) == 0 {
		return nil
	}
	t := slices.Clone(tags)
	return &t
}

// HasTag reports whether row carries tag (exact match).
func HasTag(row proto.Session, tag string) bool {
	return row.Tags != nil && slices.Contains(*row.Tags, tag)
}

// NormalizeGroups applies the write rules to the group list: names follow the tag rules, a repeated name keeps its
// first entry, at most GroupsMax remain, and a group with no color takes the next free one. Nil stays nil (nothing
// written); any other input, an empty list included, comes back non-nil.
func NormalizeGroups(in []assistantwire.ConversationGroup) ([]assistantwire.ConversationGroup, error) {
	if in == nil {
		return nil, nil
	}
	out := make([]assistantwire.ConversationGroup, 0, len(in))
	for _, g := range in {
		tag := strings.TrimSpace(g.Tag)
		if tag == "" {
			return nil, errGroupName
		}
		if utf8.RuneCountInString(tag) > TagMaxRunes {
			return nil, ErrTagTooLong
		}
		if g.Color != "" && !slices.Contains(assistantwire.ConversationGroupColors, g.Color) {
			return nil, errGroupColor
		}
		if indexOf(out, tag) < 0 {
			out = append(out, assistantwire.ConversationGroup{Tag: tag, Color: g.Color})
		}
	}
	if len(out) > GroupsMax {
		return nil, errGroupsTooMany
	}
	for i := range out {
		if out[i].Color == "" {
			out[i].Color = nextColor(out)
		}
	}
	return out, nil
}

// Groups is the group list in effect: the saved one, else (never set) the filter entries the sidebar grouped by before
// #25940, colored in order. Nothing is written for the derived list; nil when there is neither.
func Groups(saved []assistantwire.ConversationGroup, filters []string) []assistantwire.ConversationGroup {
	if saved != nil || len(filters) == 0 {
		return saved
	}
	out := make([]assistantwire.ConversationGroup, 0, min(len(filters), GroupsMax))
	for _, tag := range filters {
		if len(out) == GroupsMax {
			break
		}
		out = append(out, assistantwire.ConversationGroup{Tag: tag, Color: nextColor(out)})
	}
	return out
}

// GroupOf is the group a chat with these tags is in: the first group in the list's order whose tag it carries; "" for
// none. Every client applies the same rule to a row's tags and the list (rows carry no group of their own: a Session
// is at its size class).
func GroupOf(tags []string, groups []assistantwire.ConversationGroup) string {
	for _, g := range groups {
		if slices.Contains(tags, g.Tag) {
			return g.Tag
		}
	}
	return ""
}

// Moved is a chat's tags after moving it into group ("" takes it out of every group): every other group tag it carries
// goes, its other tags stay in their order, and group is added at the end unless it is there already. The result passes
// NormalizeTags.
func Moved(tags []string, groups []assistantwire.ConversationGroup, group string) ([]string, error) {
	out := slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return t != group && indexOf(groups, t) >= 0 })
	if group != "" && !slices.Contains(out, group) {
		out = append(out, group)
	}
	return NormalizeTags(out)
}

// OneGroup keeps a chat in one group whatever writes its tags (the tags route, the assistant's tag tools): when next
// carries more than one group tag, the one prev did not carry wins (the chat is moving there; among several, the first
// in list order), else the first in list order, and the other group tags go. Ordinary tags are left as they are.
func OneGroup(prev, next []string, groups []assistantwire.ConversationGroup) []string {
	keep := ""
	for _, g := range groups {
		if slices.Contains(next, g.Tag) && (keep == "" || slices.Contains(prev, keep) && !slices.Contains(prev, g.Tag)) {
			keep = g.Tag
		}
	}
	return slices.DeleteFunc(slices.Clone(next), func(t string) bool { return t != keep && indexOf(groups, t) >= 0 })
}

// Renamed is tags with from replaced by to in its place, each tag kept once; false when tags does not carry from.
func Renamed(tags []string, from, to string) ([]string, bool) {
	if !slices.Contains(tags, from) {
		return nil, false
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if t == from {
			t = to
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, true
}

func indexOf(groups []assistantwire.ConversationGroup, tag string) int {
	return slices.IndexFunc(groups, func(g assistantwire.ConversationGroup) bool { return g.Tag == tag })
}

// nextColor is the first color no group in groups has, starting from the second (blue; gray is the last chosen), so
// the first groups are told apart at a glance; when every color is taken, the colors repeat in that order.
func nextColor(groups []assistantwire.ConversationGroup) string {
	colors := assistantwire.ConversationGroupColors
	for i := range colors {
		c := colors[(i+1)%len(colors)]
		if !slices.ContainsFunc(groups, func(g assistantwire.ConversationGroup) bool { return g.Color == c }) {
			return c
		}
	}
	return colors[(len(groups)%len(colors)+1)%len(colors)]
}

// SetReply is the conversation_tags_set tool's answer to the model: what the write left on the chat named name (id),
// whether it changed anything, whether the chat is the caller's own (self), and oneGroup, the note a dropped group tag
// adds.
func SetReply(name, id string, kept []string, changed, self bool, oneGroup string) string {
	switch {
	case len(kept) == 0:
		if changed {
			// i18n-ignore: MCP tool output for the model; 「」 quotes conversation names like the neighboring conversation tools
			return fmt.Sprintf("Cleared every tag of 「%s」.", name)
		}
		// i18n-ignore: MCP tool output for the model; 「」 quotes conversation names like the neighboring conversation tools
		return fmt.Sprintf("「%s」 has no tags already.", name)
	case !changed:
		// i18n-ignore: MCP tool output for the model; 「」 quotes conversation names like the neighboring conversation tools
		return fmt.Sprintf("「%s」 already carries exactly these tags: %s.%s", name, strings.Join(kept, ", "), oneGroup)
	case self:
		return fmt.Sprintf("Tagged this conversation with: %s.%s", strings.Join(kept, ", "), oneGroup)
	default:
		// i18n-ignore: MCP tool output for the model; 「」 quotes conversation names like the neighboring conversation tools
		return fmt.Sprintf("Set the tags of 「%s」 (%s) to: %s.%s", name, id, strings.Join(kept, ", "), oneGroup)
	}
}
