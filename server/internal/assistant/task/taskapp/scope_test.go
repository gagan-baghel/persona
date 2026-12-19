package taskapp

import (
	"strings"
	"testing"
)

// The scope of a connector item: the repository its tag or its thread names, or the chat and thread ids of its
// thread; and whether a text names a repository, not one that only starts or ends like it.
func TestResolveInboxScopeAndNamesRepo(t *testing.T) {
	for _, c := range []struct {
		name, source, thread, repoTag string
		repo                          string
		keys                          []string
	}{
		{"repo tag", "github", "", "Example/Project", "example/project", nil},
		{"thread only", "github", "example/project#4", "", "example/project", nil},
		{"thread of another source", "mail", "example/project#4", "", "", nil},
		{"chat thread", "", "larkcli:chat:oc_chat456:thread:omt_thread123", "", "", []string{"oc_chat456", "omt_thread123"}},
		{"short ids ignored", "", "x:chat:ab", "", "", nil},
		{"none", "", "", "", "", nil},
	} {
		repo, keys := ResolveInboxScope(c.source, c.thread, func(visit func(key, value string)) {
			if c.repoTag != "" {
				visit("repo", c.repoTag)
			}
		})
		if repo != c.repo || strings.Join(keys, ",") != strings.Join(c.keys, ",") {
			t.Errorf("%s: %q %v", c.name, repo, keys)
		}
	}
	for _, c := range []struct {
		text string
		want bool
	}{
		{"see https://github.com/example/project/pull/3", true},
		{"example/project.", true},
		{"example/project-tools", false},
		{"other-example/project", false},
		{"example/projects", false},
	} {
		if NamesRepo(c.text, "example/project") != c.want {
			t.Errorf("NamesRepo(%q) = %v", c.text, !c.want)
		}
	}
}
