package node

import (
	"os/exec"
	"reflect"

	"testing"
)

func TestMSYSCmdLineKeepsCodexArgs(t *testing.T) {
	cmd := exec.Command("pwsh.exe", "-Command", `& 'codex' '-c' 'x="C:\a b"'`)
	before := append([]string{}, cmd.Args...)
	msysCmdLine(cmd)
	if !reflect.DeepEqual(cmd.Args, before) || cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		t.Fatal("native PowerShell command was rewritten")
	}
}

func TestMSYSCmdLineOnlyForGitBash(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", `{"a":"C:\\b"}`)
	msysCmdLine(cmd)
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		t.Fatalf("CmdLine = %q, want Go's quoting", cmd.SysProcAttr.CmdLine)
	}
}
