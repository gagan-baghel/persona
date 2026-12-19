package channelroute

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/url"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const anchorsPerConversation = 64

type Anchors map[string]conversationAnchors

type conversationAnchors struct {
	assistantwire.ChannelAnchor
	Previous []assistantwire.ChannelAnchor `json:"previous,omitempty"`
	Shared   bool                          `json:"shared,omitempty"`
}

func anchorKey(machine, session string) string {
	return url.PathEscape(machine) + "/" + url.PathEscape(session)
}

func AnchorID(contribution, message string) string {
	digest := sha256.Sum256(fmt.Appendf(nil, "%q:%q", contribution, message))
	return fmt.Sprintf("%x", digest[:16])
}

func (anchors Anchors) Lookup(machine, session string) (assistantwire.ChannelAnchor, bool) {
	anchor := anchors[anchorKey(machine, session)].ChannelAnchor
	return anchor, machine != "" && session != "" && anchor.Contribution != "" && anchor.ReplyTo != ""
}

func sameDestination(left, right assistantwire.ChannelAnchor) bool {
	return left.Contribution == right.Contribution && left.ChatID != "" && left.ChatID == right.ChatID &&
		cmp.Or(string(left.TopicID), left.ReplyTo) == cmp.Or(string(right.TopicID), right.ReplyTo)
}

func (saved conversationAnchors) multipleDestinations() bool {
	return slices.ContainsFunc(saved.Previous, func(previous assistantwire.ChannelAnchor) bool {
		return !sameDestination(saved.ChannelAnchor, previous)
	})
}

func (anchors Anchors) Resolve(machine, session, id string) (assistantwire.ChannelAnchor, bool) {
	latest, found := anchors.Lookup(machine, session)
	saved := anchors[anchorKey(machine, session)]
	if !found || id == "" {
		return latest, found && !saved.Shared && !saved.multipleDestinations()
	}
	if AnchorID(latest.Contribution, latest.ReplyTo) == id {
		return latest, true
	}
	for _, anchor := range saved.Previous {
		if AnchorID(anchor.Contribution, anchor.ReplyTo) == id {
			return anchor, true
		}
	}
	return assistantwire.ChannelAnchor{}, false
}

func (anchors Anchors) With(machine, session string, anchor assistantwire.ChannelAnchor) Anchors {
	if machine == "" || session == "" || anchor.Contribution == "" || anchor.ReplyTo == "" || anchor.Sequence <= 0 {
		return anchors
	}
	key := anchorKey(machine, session)
	saved, exists := anchors[key]
	if exists {
		latest := saved.ChannelAnchor
		if anchor.Sequence == latest.Sequence || (anchor.Contribution == latest.Contribution && anchor.ReplyTo == latest.ReplyTo) {
			return anchors
		}
		saved.Shared = saved.Shared || !sameDestination(anchor, latest)
		if anchor.Sequence > latest.Sequence {
			saved.ChannelAnchor, anchor = anchor, latest
		}
		index, duplicate := slices.BinarySearchFunc(saved.Previous, anchor, func(left, right assistantwire.ChannelAnchor) int {
			return cmp.Compare(right.Sequence, left.Sequence)
		})
		if duplicate {
			return anchors
		}
		if index < anchorsPerConversation-1 {
			previous := slices.Insert(slices.Clone(saved.Previous), index, anchor)
			saved.Previous = previous[:min(len(previous), anchorsPerConversation-1)]
		}
	} else {
		saved.ChannelAnchor = anchor
	}
	next := make(Anchors, len(anchors)+1)
	maps.Copy(next, anchors)
	next[key] = saved
	return next
}

func (anchors Anchors) Without(contribution string) Anchors {
	next := maps.Clone(anchors)
	for key, saved := range next {
		removed := func(anchor assistantwire.ChannelAnchor) bool {
			return anchor.Contribution == contribution
		}
		if saved.Contribution != contribution && !slices.ContainsFunc(saved.Previous, removed) {
			continue
		}
		saved.Previous = slices.DeleteFunc(slices.Clone(saved.Previous), removed)
		if saved.Contribution == contribution {
			if len(saved.Previous) == 0 {
				delete(next, key)
				continue
			}
			saved.ChannelAnchor, saved.Previous = saved.Previous[0], saved.Previous[1:]
		}
		saved.Shared = saved.multipleDestinations()
		next[key] = saved
	}
	return next
}
