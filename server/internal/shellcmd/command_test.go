package shellcmd

import (
	"maps"
	"testing"
)

func TestCommandIndex(t *testing.T) {
	for _, c := range []struct {
		cmd  []string
		want int
		env  map[string]string
	}{
		{[]string{"A=1", "B=x=y", "claude", "-c"}, 2, map[string]string{"A": "1", "B": "x=y"}},
		{[]string{"env", "-i", "A=1", "exec", "noglob", "codex"}, 5, map[string]string{"A": "1"}},
		{[]string{"A=1", "env", "-u", "A", "claude"}, 4, map[string]string{}},
		{[]string{"command", "nocorrect", "claude"}, 2, map[string]string{}},
		{[]string{"A=1"}, -1, map[string]string{"A": "1"}},
		{nil, -1, map[string]string{}},
	} {
		env := map[string]string{}
		if got := CommandIndex(c.cmd, env); got != c.want || !maps.Equal(env, c.env) {
			t.Errorf("%q: got %d %v, want %d %v", c.cmd, got, env, c.want, c.env)
		}
	}
}

func TestCommandEnvironmentReset(t *testing.T) {
	for _, flag := range []string{"-i", "--ignore-environment", "-"} {
		env := map[string]string{"INHERITED": "1", "UNSET": "1"}
		words := []string{"BEFORE=1", "env", "-u", "UNSET", flag, "AFTER=2", "claude"}
		index, reset := CommandEnvironment(words, env)
		if index != 6 || !reset || !maps.Equal(env, map[string]string{"AFTER": "2"}) {
			t.Errorf("%q: index=%d reset=%t env=%v", flag, index, reset, env)
		}
	}
}

func TestCommandEnvironmentWrappersAndNilEnv(t *testing.T) {
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("CommandIndex with nil env panicked: %v", r)
			}
		}()
		if got := CommandIndex([]string{"A=1", "env", "-uA", "claude"}, nil); got != 3 {
			t.Errorf("nil env CommandIndex = %d, want 3", got)
		}
	}()

	for _, c := range []struct {
		name  string
		init  map[string]string
		cmd   []string
		want  int
		reset bool
		env   map[string]string
	}{
		{
			name: "env attached -u and --unset=",
			init: map[string]string{"A": "1", "B": "2", "C": "3"},
			cmd:  []string{"env", "-uA", "--unset=B", "--unset", "C", "D=4", "claude"},
			want: 6,
			env:  map[string]string{"D": "4"},
		},
		{
			name:  "env combined -iu",
			init:  map[string]string{"OLD": "1"},
			cmd:   []string{"KEEP=1", "env", "-iu", "KEEP", "NEW=2", "claude"},
			want:  5,
			reset: true,
			env:   map[string]string{"NEW": "2"},
		},
		{
			name: "command -p and --",
			cmd:  []string{"command", "-p", "--", "claude", "-c"},
			want: 3,
			env:  map[string]string{},
		},
		{
			name: "command -v does not run target",
			cmd:  []string{"command", "-v", "claude"},
			want: -1,
			env:  map[string]string{},
		},
		{
			name: "command -pV does not run target",
			cmd:  []string{"command", "-pV", "claude"},
			want: -1,
			env:  map[string]string{},
		},
		{
			name:  "exec -c clears environment and -a skips name",
			init:  map[string]string{"INHERITED": "1"},
			cmd:   []string{"BEFORE=1", "exec", "-cl", "-a", "claude-custom", "--", "claude"},
			want:  6,
			reset: true,
			env:   map[string]string{},
		},
		{
			name: "exec attached -aname",
			cmd:  []string{"exec", "-aclaude-custom", "claude"},
			want: 2,
			env:  map[string]string{},
		},
	} {
		env := maps.Clone(c.init)
		if env == nil {
			env = map[string]string{}
		}
		got, reset := CommandEnvironment(c.cmd, env)
		if got != c.want || reset != c.reset || !maps.Equal(env, c.env) {
			t.Errorf("%s (%q): got index=%d reset=%t env=%v, want index=%d reset=%t env=%v",
				c.name, c.cmd, got, reset, env, c.want, c.reset, c.env)
		}
	}
}
