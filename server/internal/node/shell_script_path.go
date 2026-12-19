package node

import (
	"runtime"
)

// shellScriptGOOS is the platform the scripts below are quoted for (tests set it).
var shellScriptGOOS = runtime.GOOS

// scriptPath quotes a path for a script passed to the local shell. Windows uses
// literal PowerShell strings and preserves native path separators.
func scriptPath(path string) string {
	if shellScriptGOOS != "windows" {
		return shellQuote(path)
	}
	return powerShellQuote(path)
}

// launcherForScript is launcherCommand for such a script: its paths (a managed launcher's personad, claude_start_dir)
// quoted with scriptPath.
func (n *Node) launcherForScript(name string) string { return n.launcherCommandQ(name, scriptPath) }

// launcherInDirScript is the login-shell script the launcher and sign-in checks run: launcher name with args, in dir,
// reading nothing from the terminal.
func (n *Node) launcherInDirScript(name, dir, args string) string {
	if runtime.GOOS == "windows" {
		return localDirectoryCommand(dir, n.launcherForScript(name)+args)
	}
	return "cd " + scriptPath(dir) + " && " + n.launcherForScript(name) + args + " </dev/null"
}

// scriptSettingsFlag is claude's --settings flag for such a script, path quoted with scriptPath.
func scriptSettingsFlag(path string) string { return " --settings " + scriptPath(path) }
