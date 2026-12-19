package formats

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	MaxTriageRules        = 4000
	maxOwnerPromiseGroups = 5
)

// OptionIDs sorts a snapshot after the connector releases its lock.
// Empty chat lists have always been JSON arrays.
func OptionIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	slices.Sort(ids)
	return ids
}

// InboxChats accepts historical chat identifiers, including non-oc_ values.
func InboxChats(raw json.RawMessage) (map[string]struct{}, error) {
	var values []string
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, fmt.Errorf("options.inbox_all_chats: must be an array of chat ids")
		}
	}
	chats := make(map[string]struct{}, len(values))
	for _, id := range values {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, fmt.Errorf("options.inbox_all_chats contains an empty chat id")
		}
		if len(id) > 256 {
			return nil, fmt.Errorf("options.inbox_all_chats chat id is too long")
		}
		if _, ok := chats[id]; ok {
			return nil, fmt.Errorf("options.inbox_all_chats contains duplicate chat id %q", id)
		}
		chats[id] = struct{}{}
	}
	return chats, nil
}

// PromiseGroups preserves the distinction between omitted and explicitly
// cleared selections. These group IDs use the reply watch's opaque ID syntax.
func PromiseGroups(values *[]string, validID func(string) bool) (map[string]struct{}, error) {
	if values == nil {
		return nil, nil
	}
	if len(*values) > maxOwnerPromiseGroups {
		return nil, fmt.Errorf("options.owner_promise_groups allows up to %d group ids", maxOwnerPromiseGroups)
	}
	groups := make(map[string]struct{}, len(*values))
	for _, id := range *values {
		id = strings.TrimSpace(id)
		if !strings.HasPrefix(id, "oc_") || !validID(id) {
			return nil, fmt.Errorf("options.owner_promise_groups must contain Lark group ids")
		}
		if _, exists := groups[id]; exists {
			return nil, fmt.Errorf("options.owner_promise_groups contains duplicate group ids")
		}
		groups[id] = struct{}{}
	}
	return groups, nil
}

// TriageRules counts characters after trimming the user's instructions.
func TriageRules(raw *string) (string, error) {
	if raw == nil {
		return "", nil
	}
	rules := strings.TrimSpace(*raw)
	if utf8.RuneCountInString(rules) > MaxTriageRules {
		return "", fmt.Errorf("options.triage_rules is longer than %d characters", MaxTriageRules)
	}
	return rules, nil
}

// PreserveOptions carries choices omitted by older clients into their validated
// update. Keep unknown keys and preserve the original bytes for complete updates.
func PreserveOptions(raw, current json.RawMessage, keepRelease, keepGroups, keepModel bool) json.RawMessage {
	var previous, next map[string]json.RawMessage
	_ = json.Unmarshal(current, &previous)
	if !keepGroups && !keepModel && (!keepRelease || previous["release_card_rules"] == nil) {
		return raw
	}
	_ = json.Unmarshal(raw, &next)
	if next == nil {
		next = make(map[string]json.RawMessage)
	}
	if keepRelease && previous["release_card_rules"] != nil {
		next["release_card_rules"] = previous["release_card_rules"]
	}
	if keepGroups && previous["owner_promise_groups"] != nil {
		next["owner_promise_groups"] = previous["owner_promise_groups"]
	}
	if keepModel && previous["owner_promise_model"] != nil {
		next["owner_promise_model"] = previous["owner_promise_model"]
	}
	merged, _ := json.Marshal(next)
	return merged
}
