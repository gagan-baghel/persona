// Package larkgate classifies parsed Lark CLI calls and describes them on
// confirmation cards. It has no session, ownership or authorization inputs.
//
//persona:layer library
package larkgate

import (
	"regexp"
	"sync"
)

// Classifier is stateless. Its zero value is ready to use.
type Classifier struct{}

// Compile each pattern only on first use so unrelated node hooks pay no startup cost.
func routePattern(pattern string) func(string) bool {
	compiled := sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
	return func(route string) bool { return compiled().MatchString(route) }
}
