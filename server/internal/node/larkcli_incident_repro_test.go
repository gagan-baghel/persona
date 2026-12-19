package node

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestIncidentRuntimeApproval(t *testing.T) {
	for _, assistant := range []bool{true, false} {
		route := "assistant"
		if !assistant {
			route = "programming-agent"
		}
		for _, mode := range []string{proto.ModeDefault, proto.ModeBypass} {
			for _, operation := range []string{"read", "write"} {
				for _, entry := range []string{"direct", "shell", "python"} {
					t.Run(route+"/"+mode+"/"+entry+"/"+operation, func(t *testing.T) {
						n, hub, cwd, base, calls := runtimeCLIRig(t, mode, false, false)
						if !assistant {
							n.processes.Forget(testThread, "", n.processes.Session(testThread))
						}
						if n.isAssistantSession(testThread) != assistant {
							t.Fatal("incorrect route fixture")
						}
						args := []string{"docs", "get"}
						if operation == "write" {
							args = []string{"docs", "+update"}
						}
						var err error
						if entry == "python" {
							argv, _ := json.Marshal(append([]string{"lark-cli"}, args...))
							err = runRuntimeScript(t, cwd, base, "import subprocess\nsubprocess.run("+string(argv)+",check=True)\n")
						} else {
							cmd := exec.Command(cwd+"/lark-cli", args...)
							if entry == "shell" {
								cmd = exec.Command("sh", "-c", "lark-cli "+shellJoinCLI(args))
							}
							cmd.Dir = cwd
							cmd.Env = append(os.Environ(), "PERSONA_TEST_LARK_SHIM=1", "PERSONA_LARK_CLI_GATE="+base, "PATH="+cwd+":"+os.Getenv("PATH"))
							err = cmd.Run()
						}
						cards := len(hub.interactions())
						_, stat := os.Stat(calls)
						t.Logf("cards=%d executed=%t", cards, stat == nil)
						wantCard := operation == "write" && mode != proto.ModeBypass
						wantCards := 0
						if wantCard {
							wantCards = 1
						}
						if cards != wantCards || wantCard != (err != nil) || wantCard != os.IsNotExist(stat) {
							t.Fatalf("unexpected result: cards=%d run=%v stat=%v", cards, err, stat)
						}
					})
				}
			}
		}
	}
}

func TestLarkCLICodexProgrammingMode(t *testing.T) {
	n := codexTestNode(t)
	for _, tc := range []struct {
		approval, sandbox, want string
	}{
		{"never", "danger-full-access", proto.ModeBypass},
		{"untrusted", "danger-full-access", proto.ModeBypass},
		{"untrusted", "workspace-write", proto.ModeDefault},
	} {
		got, _ := n.currentModes(testThread, quickMeta{mode: tc.approval, sandbox: tc.sandbox})
		if got != tc.want {
			t.Errorf("%s with %s: got %q, want %q", tc.approval, tc.sandbox, got, tc.want)
		}
	}
}
