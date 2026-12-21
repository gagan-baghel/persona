package autonomy

import (
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/shellread"
)

// ClassifyParkWatchCommand recognizes a deliberately small shell grammar, not a
// sandbox. Execution still needs the watch runner's timeout and permissions.
func ClassifyParkWatchCommand(command string) (risk string, reason string) {
	base := parkWatchWithoutSinkRedirects(command)
	stages, problem := ParkWatchWords(base)
	// Scan even rejected input for explicit destructive operations and secrets.
	for _, word := range strings.FieldsFunc(strings.ToLower(command), func(r rune) bool { return strings.ContainsRune(" \t\r\n'\";|&()<>", r) }) {
		if parkWatchSecret(word) {
			return "forbidden", "secret path or credential filename"
		}
		switch path.Base(word) {
		case "sudo", "rm", "kill", "chmod":
			return "forbidden", "destructive or privileged command"
		}
	}
	if strings.ContainsAny(base, "><") || strings.TrimRight(command, " \t") != base && problem != "" {
		return "forbidden", "shell redirection is forbidden except trailing 2>/dev/null, 2>&1 or >/dev/null"
	}
	for i, words := range stages {
		for _, word := range words {
			if parkWatchSecret(word) {
				return "forbidden", "secret path or credential filename"
			}
		}
		if len(words) > 0 {
			switch path.Base(words[0]) {
			case "sudo", "rm", "kill", "chmod":
				return "forbidden", "destructive or privileged command"
			case "sh", "bash":
				if i > 0 {
					return "forbidden", "pipe to shell"
				}
			}
		}
	}
	if problem != "" {
		return "high", problem
	}
	if len(stages) > 2 {
		return "forbidden", "too many pipeline stages"
	}
	if len(stages) == 2 && shellread.StreamFilter(stages[1]) && shellread.Static(base) {
		w := stages[0]
		if parkWatchRead(w) || watchStatusQuery(w) {
			return "low", "read-only probe with a stream filter"
		}
	}
	if len(stages) != 1 {
		return "high", "pipelines require owner approval"
	}
	if len(stages) == 0 || !parkWatchRead(stages[0]) {
		return "high", "command is not an approved read-only form"
	}
	return "low", "explicit read-only command"
}

// Only standalone trailing sink redirects are allowed. The remaining command must still pass the shell grammar.
// The original command is retained for approval and execution.
func parkWatchWithoutSinkRedirects(command string) string {
	base := strings.TrimRight(command, " \t")
	for {
		end := strings.LastIndexAny(base, " \t")
		if end < 0 {
			return base
		}
		switch base[end+1:] {
		case "2>/dev/null", "2>&1", ">/dev/null":
			base = strings.TrimRight(base[:end], " \t")
		default:
			return base
		}
	}
}

// ParkWatchWords splits a simple single-line command without shell expansion or control syntax.
func ParkWatchWords(s string) ([][]string, string) {
	stages := [][]string{{}}
	var word strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			stages[len(stages)-1] = append(stages[len(stages)-1], word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range s {
		if r < 32 && r != '\t' || r == 127 || strings.ContainsRune("$`\\", r) {
			return stages, "shell expansion or control syntax"
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			started = true
		case ' ', '\t':
			flush()
		case '|':
			flush()
			if len(stages[len(stages)-1]) == 0 {
				return stages, "empty pipeline stage"
			}
			stages = append(stages, []string{})
		case ';', '&', '(', ')', '<', '>', '#', '{', '}':
			return stages, "unsupported shell syntax"
		default:
			word.WriteRune(r)
			started = true
		}
	}
	flush()
	if quote != 0 || len(stages[len(stages)-1]) == 0 {
		return stages, "incomplete shell syntax"
	}
	return stages, ""
}

// ParkWatchConfiguredRisk admits exact argv entries from operator manager.json configuration.
func ParkWatchConfiguredRisk(command string, raw []byte) (string, string) {
	risk, reason := ClassifyParkWatchCommand(command)
	if risk != "high" {
		return risk, reason
	}
	words, problem := ParkWatchWords(command)
	if problem != "" || len(words) != 1 || !parkWatchReadShape(words[0]) {
		return risk, reason
	}
	var cfg struct {
		ParkWatch struct {
			ReadOnlyCommands [][]string `json:"read_only_commands"`
		} `json:"park_watch"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return risk, reason
	}
	for _, allowed := range cfg.ParkWatch.ReadOnlyCommands {
		if slices.Equal(words[0], allowed) {
			return "low", "exact operator-configured read-only command"
		}
	}
	return risk, reason
}

func parkWatchSecret(word string) bool {
	word = strings.ToLower(word)
	if decoded, err := url.PathUnescape(word); err == nil {
		word = strings.ToLower(decoded)
	}
	word = path.Clean(word)
	for _, part := range strings.Split(word, "/") {
		switch part {
		case ".ssh", ".aws", ".gnupg", ".kube", ".netrc", ".git-credentials":
			return true
		}
	}
	if word == ".persona/hub.json" || word == ".lark-cli" || strings.HasPrefix(word, ".lark-cli/") || strings.Contains(word, "/.persona/hub.json") || strings.Contains(word, "/.lark-cli") || strings.Contains(word, "/proc/") && strings.HasSuffix(word, "/environ") {
		return true
	}
	base := path.Base(word)
	return strings.Contains(base, "token") || strings.Contains(base, "credential") || strings.Contains(base, "secret") || base == ".env" || strings.HasPrefix(base, ".env.") || base == "id_rsa" || base == "id_ed25519"
}

// ParkWatchMatch checks whether value matches pattern as a whole-string regex.
func ParkWatchMatch(pattern, value string) bool {
	ok, _ := regexp.MatchString("^(?:"+pattern+")$", value)
	return ok
}

func parkWatchAtom(s string) bool {
	return ParkWatchMatch(`[a-zA-Z0-9_./:@%+~-]+`, s) && !strings.HasPrefix(s, "-")
}

func parkWatchRead(w []string) bool {
	if len(w) == 0 {
		return false
	}
	switch w[0] {
	case "test":
		return len(w) == 3 && w[1] == "-e" && parkWatchAtom(w[2])
	case "cat":
		return len(w) == 2 && parkWatchAtom(w[1]) && w[1] != "/dev/stdin" && !strings.HasPrefix(w[1], "/proc/") && !strings.HasPrefix(w[1], "/dev/fd/")
	case "stat":
		return len(w) == 2 && parkWatchAtom(w[1])
	case "pgrep":
		if len(w) == 2 {
			return parkWatchAtom(w[1])
		}
		return len(w) == 3 && (w[1] == "-f" || w[1] == "-x" || w[1] == "-fx") && parkWatchAtom(w[2])
	case "systemctl":
		return len(w) == 4 && w[1] == "--user" && w[2] == "is-active" && parkWatchAtom(w[3])
	case "gh":
		if len(w) < 3 || !(w[1] == "pr" && w[2] == "view" || w[1] == "run" && w[2] == "list") {
			return false
		}
		return parkWatchArgs(w[3:], map[string]string{"--repo": "atom", "-R": "atom", "--json": "fields", "--limit": "number", "--branch": "atom", "--status": "atom"}, nil)
	case "git":
		if len(w) < 2 {
			return false
		}
		switch w[1] {
		case "ls-remote":
			args := w[2:]
			for len(args) > 0 && (args[0] == "--heads" || args[0] == "--tags" || args[0] == "--refs" || args[0] == "--exit-code") {
				args = args[1:]
			}
			if len(args) == 0 {
				return false
			}
			u, err := url.Parse(args[0])
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return false
			}
			for _, ref := range args[1:] {
				if !parkWatchAtom(ref) {
					return false
				}
			}
			return true
		case "log":
			return parkWatchArgs(w[2:], map[string]string{"-n": "number", "--max-count": "number"}, []string{"--oneline", "--no-decorate", "--no-patch"})
		}
	case "curl":
		return parkWatchCurl(w[1:])
	case "cli":
		if len(w) < 2 || !parkWatchReadShape(w) {
			return false
		}
		switch w[1] {
		case "get", "list", "status":
			return parkWatchArgs(w[2:], nil, nil)
		case "record":
			return len(w) >= 3 && (w[2] == "get" || w[2] == "list" || w[2] == "status") && parkWatchArgs(w[3:], nil, nil)
		}
	}
	return false
}

func parkWatchArgs(args []string, values map[string]string, flags []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if kind, ok := values[a]; ok {
			i++
			if i >= len(args) {
				return false
			}
			v := args[i]
			switch kind {
			case "number":
				if !ParkWatchMatch(`[0-9]+`, v) {
					return false
				}
			case "fields":
				if !ParkWatchMatch(`[a-zA-Z][a-zA-Z0-9_,]*`, v) {
					return false
				}
			default:
				if !parkWatchAtom(v) {
					return false
				}
			}
			continue
		}
		found := false
		for _, f := range flags {
			if a == f {
				found = true
				break
			}
		}
		if found {
			continue
		}
		if !parkWatchAtom(a) {
			return false
		}
	}
	return true
}

func parkWatchCurl(args []string) bool {
	if len(args) == 0 || args[0] != "-q" && args[0] != "--disable" {
		return false
	}
	seenURL := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-q", "--disable", "-s", "-S", "-sS", "-f", "--silent", "--show-error", "--fail":
			continue
		case "-X", "--request":
			i++
			if i >= len(args) || args[i] != "GET" {
				return false
			}
			continue
		case "--max-time", "--connect-timeout":
			i++
			if i >= len(args) || !ParkWatchMatch(`[0-9]+`, args[i]) {
				return false
			}
			continue
		}
		u, err := url.Parse(a)
		if seenURL || err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Fragment != "" || strings.ContainsAny(a, "{}[]\\") {
			return false
		}
		if u.RawQuery != "" || u.ForceQuery || u.RawPath != "" {
			return false
		}
		switch u.Path {
		case "/health", "/healthz", "/ready", "/readyz", "/livez", "/api/v1/health":
		default:
			return false
		}
		seenURL = true
	}
	return seenURL
}

func parkWatchReadShape(words []string) bool {
	read := false
	for _, word := range words[1:] {
		switch strings.ToLower(strings.SplitN(strings.TrimLeft(word, "-"), "=", 2)[0]) {
		case "get", "list", "status":
			read = true
		case "create", "update", "delete", "remove", "set", "put", "post", "patch", "apply", "approve", "merge", "deploy", "publish", "run", "exec", "execute", "cancel", "stop", "restart", "enable", "disable", "edit", "write", "send", "add":
			return false
		}
	}
	return read
}
