package assistant

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxread"
)

type larkMentionKey struct {
	chat, sender, body string
	minute             time.Time
}

type inboxLarkDuplicates struct {
	hidden  map[string]bool
	related map[string]InboxRelated
}

// larkDuplicates projects a single Inbox row for an unambiguous latest mention.
// The stored rows and their source-specific actions keep their original identity.
// Called under b.mu with the same visibility rules as the list.
func (b *inboxBook) larkDuplicates(cutoff time.Time, cut inboxDoneCut, all bool) inboxLarkDuplicates {
	var duplicates inboxLarkDuplicates
	if !all {
		return duplicates
	}
	type candidates struct {
		cli, other *InboxItem
		ambiguous  bool
	}
	var matches map[larkMentionKey]candidates
	for _, it := range b.items {
		if (it.Source != "larkcli" && it.Source != "larkx") || !inboxShows(it, cutoff, cut, all) {
			continue
		}
		key, ok := larkMentionMatchKey(it)
		if !ok {
			continue
		}
		if matches == nil {
			matches = make(map[larkMentionKey]candidates)
		}
		match := matches[key]
		if it.Source == "larkcli" {
			match.ambiguous = match.ambiguous || match.cli != nil
			match.cli = it
		} else {
			match.ambiguous = match.ambiguous || match.other != nil
			match.other = it
		}
		matches[key] = match
	}
	for _, match := range matches {
		cli, other := match.cli, match.other
		if match.ambiguous || cli == nil || other == nil {
			continue
		}
		// Keep a known working reply route and any separately managed work visible.
		if (cli.Connector.CanReply && !other.Connector.CanReply) ||
			(cli.status() == StatusAction && other.DoneAt == nil && other.status() != StatusAction) ||
			cli.Follow != nil ||
			cli.Handling != nil || cli.Agent != nil || cli.Suggestion != nil || cli.Parent != nil ||
			len(cli.Handoffs) != 0 || len(cli.MergedFrom) != 0 || cli.FolderBy == FolderByUser || cli.TitleBy == TitleByUser {
			continue
		}
		if duplicates.hidden == nil {
			duplicates.hidden = make(map[string]bool)
			duplicates.related = make(map[string]InboxRelated)
		}
		duplicates.hidden[cli.ID] = true
		duplicates.related[other.ID] = InboxRelated{ID: cli.ID, Title: cli.Title, Source: cli.Source}
	}
	return duplicates
}

func (d inboxLarkDuplicates) link(it *InboxItem) {
	ref, ok := d.related[it.ID]
	if ok && !slices.ContainsFunc(it.Related, func(r InboxRelated) bool { return r.ID == ref.ID }) {
		it.Related = append(it.Related, ref)
	}
}

const (
	larkCurrentMessages = inboxread.LarkCurrentMessages
	larkBackground      = inboxread.LarkBackground
)

var larkContextMessageLine = inboxread.LarkContextMessageLine

func larkMentionMatchKey(it *InboxItem) (larkMentionKey, bool) {
	if it.Connector == nil {
		return larkMentionKey{}, false
	}
	tags := make([][3]string, 0, len(it.Connector.Tags))
	for _, tag := range it.Connector.Tags {
		tags = append(tags, [3]string{tag.Key, tag.Name, tag.Value})
	}
	matched, ok := inboxread.MatchLarkMention(it.Source, it.Kind, it.Title, it.Sender, it.Last, it.Preview,
		it.Context, it.UpdatedAt, tags)
	if !ok {
		return larkMentionKey{}, false
	}
	parts := strings.SplitN(matched, "\x00", 4)
	minute, _ := time.Parse(time.RFC3339, parts[2])
	return larkMentionKey{chat: parts[0], sender: parts[1], minute: minute, body: parts[3]}, true
}
