package inboxrun

import (
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

// ThreadFor gives one record its own stable thread, so each parsed line becomes
// its own Inbox item rather than merging into one conversation.
func ThreadFor(sourceID, recordKey string) string { return sourceID + "/" + recordKey }

// ToThings converts parsed records into the cross-protocol InboxThing shape the
// root Inbox collection applies. The command source is a deterministic,
// model-free source: it supplies an explicit Tier and Why so setRuleTier marks
// every move triaged at its Last and triageInbox never asks the model.
func ToThings(src CommandSource, records []Record, now time.Time) []connectorwire.InboxThing {
	tier := src.Tier
	if tier == "" {
		tier = TierAction
	}
	why := "Command source: " + src.Name
	if src.Name == "" {
		why = "Command source"
	}
	things := make([]connectorwire.InboxThing, 0, len(records))
	for _, rec := range records {
		key := rec.Key
		if key == "" {
			key = hashKey(rec.Body)
		}
		tags := mergeTags(src.Tags, rec.Tags)
		title := rec.Title
		if title == "" {
			title = clipTitle(rec.Body)
		}
		things = append(things, connectorwire.InboxThing{
			Thread:  ThreadFor(src.ID, key),
			Kind:    "command",
			Label:   src.Name,
			Title:   title,
			Preview: clip(rec.Body, 300),
			Context: rec.Body,
			At:      now,
			Last:    key,
			Tier:    connectorwire.Tier(tier),
			Why:     why,
			Tags:    toWireTags(tags),
		})
	}
	return things
}

// VerdictThings re-presents one decided item through the normal collection
// path: done archives it (DoneRead, over without the user), fyi lowers it to
// FYI with the note as reason. Escalate returns nil: the item stays on its
// deterministic action tier and hence the normal user/AI path.
func VerdictThings(it CollectedItem, action, note string) []connectorwire.InboxThing {
	// Carry the existing tags so applyConnector's exact-move comparison does
	// not treat the verdict round as a tag removal and wipe the item's tags.
	tags := toWireTags(it.Tags)
	switch action {
	case VerdictDone:
		return []connectorwire.InboxThing{{Thread: it.Thread, Last: it.Last, Done: connectorwire.DoneRead, Why: clip(note, 300), Tags: tags}}
	case VerdictFYI:
		return []connectorwire.InboxThing{{Thread: it.Thread, Last: it.Last, Tier: connectorwire.TierFYI, Why: clip(note, 300), Tags: tags}}
	default:
		return nil
	}
}

func mergeTags(a, b []Tag) []Tag {
	seen := map[string]bool{}
	var out []Tag
	for _, t := range append(append([]Tag{}, a...), b...) {
		k := t.Key + "\x00" + t.Value
		if !ValidTagKeys[t.Key] || t.Value == "" || seen[k] {
			continue
		}
		seen[k] = true
		if t.Name == "" {
			t.Name = t.Value
		}
		out = append(out, t)
	}
	return out
}

func toWireTags(in []Tag) []connectorwire.Tag {
	if len(in) == 0 {
		return nil
	}
	out := make([]connectorwire.Tag, 0, len(in))
	for _, t := range in {
		out = append(out, connectorwire.Tag{Key: t.Key, Value: t.Value, Name: t.Name})
	}
	return out
}

// CollectedFromThings builds the Host result from the things just collected and
// the pre-collection existence map (id -> already present). It avoids reading
// the root book back from the adapter.
func CollectedFromThings(things []connectorwire.InboxThing, existed map[string]bool, idOf func(string, string, string) string) []CollectedItem {
	out := make([]CollectedItem, 0, len(things))
	for _, t := range things {
		id := idOf(SourceID, t.Thread, t.Last)
		ci := CollectedItem{ID: id, Thread: t.Thread, Last: t.Last, Title: t.Title, Preview: t.Preview, Body: t.Context, New: !existed[id]}
		for _, tg := range t.Tags {
			ci.Tags = append(ci.Tags, Tag{Key: tg.Key, Value: tg.Value, Name: tg.Name})
		}
		out = append(out, ci)
	}
	return out
}
