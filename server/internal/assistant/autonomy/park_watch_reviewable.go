package autonomy

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/shellread"
)

// parkWatchQuery is one program's read-only queries a reviewer may approve: its subcommand paths and the options they
// may carry. Anything else, a program not listed included, stays the owner's: what a program does with arguments it
// does not know cannot be read from their words. Operators approve their own tools with park_watch.read_only_commands.
type parkWatchQuery struct {
	subcommands [][]string
	options     []string
}

var parkWatchQueries = map[string]parkWatchQuery{
	"gh": {subcommands: [][]string{{"pr", "view"}, {"pr", "checks"}, {"pr", "list"}, {"pr", "status"}, {"run", "view"},
		{"run", "list"}, {"issue", "view"}, {"issue", "list"}, {"release", "view"}, {"release", "list"}, {"repo", "view"}},
		options: []string{"--repo", "-R", "--json", "--limit", "-L", "--state", "-s", "--branch", "-b", "--status",
			"--workflow", "-w", "--author", "-A", "--label", "-l", "--head", "-H", "--base", "-B", "--required", "--attempt"}},
	"kubectl": {subcommands: [][]string{{"get"}, {"describe"}, {"logs"}, {"top", "pod"}, {"top", "node"}},
		options: []string{"-n", "--namespace", "-l", "--selector", "-o", "--output", "--context", "--tail", "--since",
			"-A", "--all-namespaces", "--field-selector", "-c", "--container", "--no-headers"}},
	"git": {subcommands: [][]string{{"status"}, {"log"}, {"show"}, {"diff"}, {"rev-parse"}, {"ls-remote"}, {"describe"}},
		options: []string{"--oneline", "-n", "--max-count", "--porcelain", "--short", "--stat", "--name-only",
			"--name-status", "--no-patch", "--no-decorate", "--exit-code", "--quiet", "--heads", "--tags", "--refs",
			"--abbrev-ref", "--verify", "--always"}},
	// No `systemctl show` or `docker inspect`: they print environments, which watches never read (/proc/*/environ).
	"systemctl": {subcommands: [][]string{{"status"}, {"is-active"}, {"is-failed"}},
		options: []string{"--user", "--no-pager"}},
	"docker": {subcommands: [][]string{{"ps"}, {"logs"}, {"images"}},
		options: []string{"-a", "--all", "--filter", "--tail", "-n", "--since", "-q", "--quiet", "--no-trunc"}},
}

// ParkWatchReviewable reports whether command is a read-only query its internal reviewer may approve: one plain
// command (no pipeline, shell syntax or quoted argument) that is a listed program's read-only subcommand with only its
// listed options. Commands that need no approval at all, or are refused outright, are not reviewable.
func ParkWatchReviewable(command string) bool {
	if risk, _ := ClassifyParkWatchCommand(command); risk != "high" {
		return false
	}
	stages, problem := ParkWatchWords(command)
	if problem != "" || len(stages) != 1 {
		return false
	}
	words := stages[0]
	q, ok := parkWatchQueries[words[0]]
	if !ok {
		return false
	}
	for _, word := range words[1:] {
		if !ParkWatchMatch(`[a-zA-Z0-9_./:@%+~=,-]+`, word) {
			return false
		}
	}
	rest := []string(nil)
	for _, sub := range q.subcommands {
		if len(words) > len(sub) && slices.Equal(words[1:1+len(sub)], sub) || len(words) == 1+len(sub) && slices.Equal(words[1:], sub) {
			rest = words[1+len(sub):]
			ok = true
			break
		}
		ok = false
	}
	if !ok {
		return false
	}
	for _, word := range rest {
		if strings.HasPrefix(word, "-") && !slices.Contains(q.options, strings.SplitN(word, "=", 2)[0]) {
			return false
		}
	}
	return true
}

// watchStatusQuery never promotes the reviewer's general option grammar to
// unattended execution. Each admitted option must consume a checked value.
func watchStatusQuery(w []string) bool {
	if len(w) < 2 {
		return false
	}
	switch w[0] {
	case "docker":
		return shellread.ProcessQuery(w)
	case "git":
		return w[1] == "status" && (len(w) == 2 || len(w) == 3 && slices.Contains([]string{"--porcelain", "--short", "-sb"}, w[2]))
	case "gh":
		return len(w) >= 3 && (w[1] == "pr" && w[2] == "checks" || w[1] == "run" && w[2] == "view") && shellread.GitHubQuery(w[1:]) && parkWatchArgs(w[3:], map[string]string{"--repo": "atom", "-R": "atom", "--json": "fields"}, nil)
	}
	return false
}
