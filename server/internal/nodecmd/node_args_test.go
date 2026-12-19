package nodecmd

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestCheckNodeStdioArgs(t *testing.T) {
	t.Setenv("PERSONA_LANG", "zh-Hans")
	for _, args := range [][]string{nil, {"--stdio"}} {
		if err := checkNodeStdioArgs(args); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	for _, args := range [][]string{{"doctr"}, {"--atach"}, {"--stdio", "x"}, {"-stdio"}} {
		err := checkNodeStdioArgs(args)
		if err == nil || !strings.Contains(err.Error(), "不认识的 node 子命令") || !strings.Contains(err.Error(), "doctor") {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestResidentArgs(t *testing.T) {
	for _, c := range []struct {
		args       []string
		supervised bool
		macService bool
	}{
		{nil, false, false},
		{[]string{"--supervised"}, true, false},
		{[]string{"--mac-service"}, false, true},
		{[]string{"--supervised", "--mac-service"}, true, true},
		{[]string{"--mac-service", "--supervised"}, true, true},
	} {
		sup, mac, err := residentArgs(c.args)
		if err != nil || sup != c.supervised || mac != c.macService {
			t.Errorf("%q: (%v, %v, %v), want (%v, %v, nil)", c.args, sup, mac, err, c.supervised, c.macService)
		}
	}
	// A mistyped or repeated flag is refused: ignored, it would leave the node quietly unable to take updates or load its service profile.
	for _, args := range [][]string{
		{"--supervise"},
		{"supervised"},
		{"--supervised", "--supervised"},
		{"--mac-service", "--mac-service"},
		{"--supervised", "x"},
		{"--mac-service", "--bogus"},
		{"--stdio"},
	} {
		if sup, mac, err := residentArgs(args); err == nil || sup || mac || !strings.Contains(err.Error(), "--supervised") || !strings.Contains(err.Error(), "--mac-service") {
			t.Errorf("%q: (%v, %v, %v)", args, sup, mac, err)
		}
	}
}

func TestRunDispatchesRunner(t *testing.T) {
	for _, program := range []string{nodeproto.ProgramPersonaNode, nodeproto.ProgramPersonad} {
		handled, err := Run(context.Background(), func() {}, []string{"runner"}, Build{Version: "dev", Program: program})
		if !handled {
			t.Fatalf("%s: runner was not handled by nodecmd.Run", program)
		}
		if err == nil || !strings.Contains(err.Error(), "runner requires data-dir and log-dir") {
			t.Fatalf("%s: runner err = %v, want missing data-dir/log-dir error", program, err)
		}
	}
}
