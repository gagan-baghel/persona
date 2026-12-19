package larkgateport

import (
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

type Route struct {
	method, path string
	rules        []proto.LarkRule
}

func ForRoute(method, path string, rules []proto.LarkRule) Route {
	return Route{method: method, path: path, rules: rules}
}

func (route Route) matches(rule proto.LarkRule) bool {
	if rule.Method != "*" && !strings.EqualFold(rule.Method, route.method) {
		return false
	}
	pattern := strings.Split(strings.Trim(rule.Path, "/"), "/")
	segments := strings.Split(strings.Trim(route.path, "/"), "/")
	for index, part := range pattern {
		if part == "**" {
			return true
		}
		if index >= len(segments) || part != "*" && part != segments[index] {
			return false
		}
	}
	return len(pattern) == len(segments)
}

func (route Route) HasBodyRule(predicate func(map[string]any) bool) bool {
	for _, rule := range route.rules {
		if len(rule.Body) > 0 && route.matches(rule) && (predicate == nil || predicate(rule.Body)) {
			return true
		}
	}
	return false
}

func (route Route) First(matchesBody func(map[string]any) bool) (proto.LarkRule, bool) {
	for _, rule := range route.rules {
		if route.matches(rule) && (len(rule.Body) == 0 || matchesBody != nil && matchesBody(rule.Body)) {
			return rule, true
		}
	}
	return proto.LarkRule{}, false
}

func catchAll(rule proto.LarkRule) bool {
	return rule.Method == "*" && strings.Trim(rule.Path, "/") == "**" && len(rule.Body) == 0
}

func (route Route) Decide(read, deletion bool, matchesBody func(map[string]any) bool) string {
	if matchesBody == nil {
		return route.opaque(read, deletion)
	}
	rule, found := route.First(matchesBody)
	return route.action(rule, found, read, deletion)
}

func (route Route) action(rule proto.LarkRule, found, read, deletion bool) string {
	if !found || rule.Action == "confirm" && catchAll(rule) {
		if read && !deletion && !route.HasBodyRule(nil) {
			return "allow"
		}
		return "confirm"
	}
	if !read && rule.Action == "allow" && len(rule.Body) == 0 && strings.Trim(rule.Path, "/") == "**" &&
		(route.method == http.MethodGet || route.method == http.MethodHead) && strings.EqualFold(rule.Method, route.method) {
		return "confirm"
	}
	return rule.Action
}

func (route Route) opaque(read, deletion bool) string {
	restricted := false
	for _, rule := range route.rules {
		if !route.matches(rule) {
			continue
		}
		if rule.Action == "deny" {
			return "deny"
		}
		if len(rule.Body) > 0 {
			restricted = restricted || rule.Action != "allow"
			continue
		}
		if restricted && rule.Action == "allow" {
			return "confirm"
		}
		return route.action(rule, true, read, deletion)
	}
	return route.action(proto.LarkRule{}, false, read, deletion)
}

func (route Route) DecideSnapshot(matchesBody, ambiguous func(map[string]any) bool) string {
	restricted := false
	for _, rule := range route.rules {
		if !route.matches(rule) {
			continue
		}
		if len(rule.Body) > 0 {
			if rule.Action == "allow" {
				continue
			}
			if matchesBody(rule.Body) || rule.Action == "deny" && ambiguous(rule.Body) {
				return rule.Action
			}
			restricted = true
			continue
		}
		if restricted && rule.Action == "allow" {
			return "confirm"
		}
		return rule.Action
	}
	return "confirm"
}

func (route Route) CanBypass(matchesBody func(map[string]any) bool) bool {
	if matchesBody != nil {
		rule, found := route.First(matchesBody)
		return !found || rule.Action != "confirm" && rule.Action != "deny" || catchAll(rule)
	}
	for _, rule := range route.rules {
		if !route.matches(rule) {
			continue
		}
		if len(rule.Body) > 0 {
			if rule.Action != "allow" {
				return false
			}
			continue
		}
		return rule.Action != "deny" && (rule.Action != "confirm" || catchAll(rule))
	}
	return true
}
