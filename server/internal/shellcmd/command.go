package shellcmd

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// NameRe is a name an alias or a launcher may have: the shell's rule for a function name, a dash allowed.
var NameRe = lazyre.New(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// AssignRe is a word that sets a variable (NAME=value).
var AssignRe = lazyre.New(`^[A-Za-z_][A-Za-z0-9_]*=`)

// CommandIndex is where the command of one simple command starts, past the variables set for it (put in env) and
// the wrappers that run what follows (env, with its -u / -i, command, exec, noglob, nocorrect); -1: there is none.
func CommandIndex(cmd []string, env map[string]string) int {
	index, _ := CommandEnvironment(cmd, env)
	return index
}

const (
	wrapperNone = iota
	wrapperEnv
	wrapperCommand
	wrapperExec
)

// CommandEnvironment also reports whether env discarded all inherited variables.
func CommandEnvironment(cmd []string, env map[string]string) (index int, reset bool) {
	mode := wrapperNone
	for i := 0; i < len(cmd); i++ {
		w := cmd[i]
		switch {
		case mode == wrapperEnv && strings.HasPrefix(w, "-"):
			switch {
			case w == "-" || w == "--ignore-environment":
				clear(env)
				reset = true
			case w == "--":
				mode = wrapperNone
			case w == "--unset":
				if i+1 >= len(cmd) {
					return -1, reset
				}
				delete(env, cmd[i+1])
				i++
			case strings.HasPrefix(w, "--unset="):
				name := w[len("--unset="):]
				if name == "" {
					return -1, reset
				}
				delete(env, name)
			case strings.HasPrefix(w, "--"):
				return -1, reset
			default:
				for j := 1; j < len(w); j++ {
					switch w[j] {
					case 'i':
						clear(env)
						reset = true
					case 'u':
						if j+1 < len(w) {
							delete(env, w[j+1:])
						} else if i+1 < len(cmd) {
							delete(env, cmd[i+1])
							i++
						} else {
							return -1, reset
						}
						j = len(w)
					default:
						return -1, reset
					}
				}
			}
		case mode == wrapperCommand && strings.HasPrefix(w, "-") && w != "-":
			switch {
			case w == "--":
				mode = wrapperNone
			case strings.HasPrefix(w, "--"):
				return -1, reset
			default:
				lookup := false
				for j := 1; j < len(w); j++ {
					switch w[j] {
					case 'p':
					case 'v', 'V':
						lookup = true
					default:
						return -1, reset
					}
				}
				if lookup {
					return -1, reset
				}
			}
		case mode == wrapperExec && strings.HasPrefix(w, "-") && w != "-":
			switch {
			case w == "--":
				mode = wrapperNone
			case strings.HasPrefix(w, "--"):
				return -1, reset
			default:
				for j := 1; j < len(w); j++ {
					switch w[j] {
					case 'c':
						clear(env)
						reset = true
					case 'l':
					case 'a':
						if j+1 < len(w) {
							j = len(w)
						} else if i+1 < len(cmd) {
							i++
							j = len(w)
						} else {
							return -1, reset
						}
					default:
						return -1, reset
					}
				}
			}
		case AssignRe.MatchString(w):
			if env != nil {
				k, v, _ := strings.Cut(w, "=")
				env[k] = v
			}
			mode = wrapperNone
		case w == "env":
			mode = wrapperEnv
		case w == "command":
			mode = wrapperCommand
		case w == "exec":
			mode = wrapperExec
		case w == "noglob" || w == "nocorrect":
			mode = wrapperNone
		default:
			return i, reset
		}
	}
	return -1, reset
}
