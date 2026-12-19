package assistantwire

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultAgentPrefix is the Lark extension's default trigger prefix when none is configured.
const DefaultAgentPrefix = "/agent"

// AsksAgent reports whether text posted as the user would trigger an agent under the default "/agent" prefix.
func AsksAgent(text string) bool {
	return AsksAgentWith(text, nil)
}

// AsksAgentWith reports whether text posted as the user would trigger an agent under prefixes.
// Empty prefixes falls back to DefaultAgentPrefix ("/agent").
//
// Matching follows the Lark extension's prefix rules:
//   - trim leading/trailing whitespace and strip any leading "@mention " tokens;
//   - match each prefix case-insensitively;
//   - prefixes ending with a letter or digit require whitespace, a colon (':' or '：') or end-of-message after them;
//   - symbol-ending prefixes (such as ">>") may precede message text directly.
func AsksAgentWith(text string, prefixes []string) bool {
	s := stripLeadingMentions(strings.TrimSpace(text))
	if s == "" {
		return false
	}
	if len(prefixes) == 0 {
		return matchAgentPrefix(s, DefaultAgentPrefix)
	}
	matchedAnyPrefix := false
	for _, raw := range prefixes {
		prefix := strings.TrimSpace(raw)
		if prefix == "" {
			continue
		}
		matchedAnyPrefix = true
		if matchAgentPrefix(s, prefix) {
			return true
		}
	}
	if !matchedAnyPrefix {
		return matchAgentPrefix(s, DefaultAgentPrefix)
	}
	return false
}

// stripLeadingMentions strips leading "@token<whitespace>" runs, matching the Lark extension's ^(?:@\S+\s+)+ rule.
func stripLeadingMentions(s string) string {
	for strings.HasPrefix(s, "@") {
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end <= 1 {
			break
		}
		s = strings.TrimLeftFunc(s[end:], unicode.IsSpace)
	}
	return strings.TrimSpace(s)
}

func matchAgentPrefix(text, prefix string) bool {
	if prefix == "" {
		return false
	}
	n := utf8.RuneCountInString(prefix)
	head, rest := text, ""
	for i := range text {
		if n == 0 {
			head, rest = text[:i], text[i:]
			break
		}
		n--
	}
	if n > 0 || !strings.EqualFold(head, prefix) {
		return false
	}
	if rest != "" && agentPrefixNeedsBoundary(prefix) {
		next, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsSpace(next) && next != ':' && next != '：' {
			return false
		}
	}
	return true
}

func agentPrefixNeedsBoundary(prefix string) bool {
	last, _ := utf8.DecodeLastRuneInString(prefix)
	return unicode.IsLetter(last) || unicode.IsDigit(last)
}

type agentPrefixRouteItem struct {
	prefix string
}

func (r *agentPrefixRouteItem) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("agent_prefix_routes item must be a string or object")
	}
	if trimmed[0] == '"' {
		var line string
		if err := json.Unmarshal(trimmed, &line); err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			r.prefix = ""
			return nil
		}
		if prefixRaw, _, ok := strings.Cut(line, "="); ok {
			r.prefix = strings.TrimSpace(prefixRaw)
		}
		return nil
	}
	if trimmed[0] == '{' {
		var obj struct {
			Prefix string `json:"prefix"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return err
		}
		r.prefix = strings.TrimSpace(obj.Prefix)
		return nil
	}
	return errors.New("agent_prefix_routes item must be a string or object")
}

type agentPrefixConfig struct {
	Agent              bool                   `json:"agent"`
	AgentPrefix        string                 `json:"agent_prefix"`
	AgentPrefixAliases []string               `json:"agent_prefix_aliases"`
	AgentPrefixRoutes  []agentPrefixRouteItem `json:"agent_prefix_routes"`
	AgentTriggerPrefix bool                   `json:"agent_trigger_prefix"`
}

// ParseAgentPrefixConfig extracts active trigger prefixes from an extension's saved and effective configuration JSON.
// saved is checked first so malformed persisted JSON cannot be masked by schema defaults.
// When the extension's Agent trigger (or prefix trigger) is disabled, active is false and prefixes is nil.
// Older schemas/configs that omit agent_prefix_aliases, agent_prefix_routes or agent_trigger_prefix work normally.
func ParseAgentPrefixConfig(saved, effective json.RawMessage) (prefixes []string, active bool, err error) {
	if trimmed := bytes.TrimSpace(saved); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := validateAgentPrefixObject(trimmed); err != nil {
			return nil, false, err
		}
	}
	src := bytes.TrimSpace(effective)
	if len(src) == 0 || bytes.Equal(src, []byte("null")) {
		src = bytes.TrimSpace(saved)
	}
	if len(src) == 0 || bytes.Equal(src, []byte("null")) {
		return nil, false, nil
	}
	if err := validateAgentPrefixObject(src); err != nil {
		return nil, false, err
	}
	cfg := agentPrefixConfig{AgentTriggerPrefix: true}
	if err := json.Unmarshal(src, &cfg); err != nil {
		return nil, false, err
	}
	if !cfg.Agent || !cfg.AgentTriggerPrefix {
		return nil, false, nil
	}
	primary := strings.TrimSpace(cfg.AgentPrefix)
	if primary == "" {
		primary = DefaultAgentPrefix
	}
	out := make([]string, 0, 1+len(cfg.AgentPrefixAliases)+len(cfg.AgentPrefixRoutes))
	seen := map[string]bool{}
	add := func(raw string) {
		p := strings.TrimSpace(raw)
		if p == "" {
			return
		}
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, p)
	}
	add(primary)
	for _, alias := range cfg.AgentPrefixAliases {
		add(alias)
	}
	for _, route := range cfg.AgentPrefixRoutes {
		if route.prefix != "" {
			add(route.prefix)
		}
	}
	sortAgentPrefixes(out)
	return out, true, nil
}

func validateAgentPrefixObject(raw []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	if obj == nil {
		return errors.New("extension config must be a JSON object")
	}
	cfg := agentPrefixConfig{AgentTriggerPrefix: true}
	return json.Unmarshal(raw, &cfg)
}

func sortAgentPrefixes(prefixes []string) {
	sort.Slice(prefixes, func(i, j int) bool {
		ri, rj := utf8.RuneCountInString(prefixes[i]), utf8.RuneCountInString(prefixes[j])
		if ri != rj {
			return ri > rj
		}
		if len(prefixes[i]) != len(prefixes[j]) {
			return len(prefixes[i]) > len(prefixes[j])
		}
		return cmp.Compare(prefixes[i], prefixes[j]) < 0
	})
}
