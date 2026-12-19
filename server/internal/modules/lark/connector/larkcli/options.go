package larkcli

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/nwverse/persona/server/extensions/lark/formats"
)

// InboxOptions is the complete lark-cli connector settings object. Chat and
// document Inbox settings share one object so options.get/options.set can
// round-trip them without one poller overwriting the other.
type InboxOptions struct {
	ReleaseCardRules   []ReleaseCardRule `json:"release_card_rules,omitempty"`
	InboxAllChats      []string          `json:"inbox_all_chats"`
	OwnerPromiseGroups []string          `json:"owner_promise_groups,omitempty"`
	OwnerPromiseModel  bool              `json:"owner_promise_model,omitempty"`
	// InboxExcludeChats and InboxExcludeDirectChats remove matching chats from AI collection and read tools. Both
	// controls are independent, and their zero values preserve the legacy behavior.
	InboxExcludeChats       []string `json:"inbox_exclude_chats"`
	InboxExcludeDirectChats bool     `json:"inbox_exclude_direct_chats"`
	Documents               []string `json:"documents"`
	WikiSpaces              []string `json:"wiki_spaces"`
	// OwnedAllComments: every comment on a watched document the user owns (DocumentOptions).
	OwnedAllComments bool `json:"owned_all_comments"`
	// TriageRules: what counts as Needs you / FYI / Collapsed for lark-cli's items, in the user's words.
	TriageRules string `json:"triage_rules"`
}

func (c *Connector) Options() json.RawMessage {
	c.ensureDocuments()
	c.inboxMu.Lock()
	opts := InboxOptions{
		InboxAllChats:           slices.Collect(maps.Keys(c.inboxAllChats)),
		InboxExcludeChats:       slices.Collect(maps.Keys(c.inboxExcludeChats)),
		OwnerPromiseGroups:      slices.Collect(maps.Keys(c.ownerPromiseGroups)),
		OwnerPromiseModel:       c.ownerPromiseModel,
		InboxExcludeDirectChats: c.inboxExcludeDirectChats,
		TriageRules:             c.triageRules,
		ReleaseCardRules:        c.releaseCardRules,
	}
	c.inboxMu.Unlock()
	opts.InboxAllChats = formats.OptionIDs(opts.InboxAllChats)
	opts.InboxExcludeChats = formats.OptionIDs(opts.InboxExcludeChats)
	opts.OwnerPromiseGroups = formats.OptionIDs(opts.OwnerPromiseGroups)

	c.docs.mu.Lock()
	documents := c.docs.options.normalized()
	c.docs.mu.Unlock()
	opts.Documents = documents.Documents
	opts.WikiSpaces = documents.WikiSpaces
	opts.OwnedAllComments = documents.OwnedAllComments
	b, _ := json.Marshal(opts)
	return b
}

func (c *Connector) SetOptions(raw json.RawMessage) error {
	_, publish, err := c.PrepareOptions(raw)
	if err != nil {
		return err
	}
	publish()
	return nil
}

// PrepareOptions validates the connector's options without changing its
// collection rules or advancing any runtime state.
func (c *Connector) PrepareOptions(raw json.RawMessage) (json.RawMessage, func(), error) {
	var wire struct {
		ReleaseCardRules        *[]ReleaseCardRule `json:"release_card_rules"`
		InboxAllChats           json.RawMessage    `json:"inbox_all_chats"`
		OwnerPromiseGroups      *[]string          `json:"owner_promise_groups"`
		OwnerPromiseModel       *bool              `json:"owner_promise_model"`
		InboxExcludeChats       json.RawMessage    `json:"inbox_exclude_chats"`
		InboxExcludeDirectChats bool               `json:"inbox_exclude_direct_chats"`
		TriageRules             *string            `json:"triage_rules"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, nil, fmt.Errorf("options: %v", err)
	}

	if wire.ReleaseCardRules != nil {
		if len(*wire.ReleaseCardRules) > 32 {
			return nil, nil, fmt.Errorf("too many release card rules")
		}
		for _, rule := range *wire.ReleaseCardRules {
			if _, err := releaseRulePathRE(rule); err != nil {
				return nil, nil, err
			}
		}
	}
	chats, err := formats.InboxChats(wire.InboxAllChats)
	if err != nil {
		return nil, nil, err
	}
	promiseGroups, err := formats.PromiseGroups(wire.OwnerPromiseGroups, validOpaqueID)
	if err != nil {
		return nil, nil, err
	}
	excluded, err := parseExcludedChatIDs(wire.InboxExcludeChats)
	if err != nil {
		return nil, nil, err
	}
	documents, err := parseDocumentOptions(raw)
	if err != nil {
		return nil, nil, err
	}
	rules, err := formats.TriageRules(wire.TriageRules)
	if err != nil {
		return nil, nil, err
	}
	raw = formats.PreserveOptions(raw, c.Options(),
		wire.ReleaseCardRules == nil, wire.OwnerPromiseGroups == nil, wire.OwnerPromiseModel == nil)
	return raw, func() {
		c.ensureDocuments()
		c.inboxMu.Lock()
		c.inboxAllChats = chats
		if wire.OwnerPromiseGroups != nil {
			c.ownerPromiseGroups = promiseGroups
			for id := range c.inboxState.PromiseSince {
				if _, selected := promiseGroups[id]; !selected {
					delete(c.inboxState.PromiseSince, id)
				}
			}
		}
		if wire.OwnerPromiseModel != nil {
			c.ownerPromiseModel = *wire.OwnerPromiseModel
		}

		c.inboxExcludeChats = excluded
		c.inboxExcludeDirectChats = wire.InboxExcludeDirectChats
		c.triageRules = rules
		if wire.ReleaseCardRules != nil {
			c.releaseCardRules = *wire.ReleaseCardRules
		}
		c.inboxMu.Unlock()
		c.docs.setOptions(documents)
	}, nil
}

// maxTriageRules is the Inbox's limit for a source's rules.
const maxTriageRules = formats.MaxTriageRules

// rules are the user's triage rules for lark-cli's items.
func (c *Connector) rules() string {
	c.inboxMu.Lock()
	defer c.inboxMu.Unlock()
	return c.triageRules
}

func (c *Connector) ensureDocuments() {
	if c.docs == nil {
		c.docs = newDocumentInbox()
	}
}
