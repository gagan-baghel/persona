package shellcmd

// WrapperPrograms run the program named after them (with options of their own first, which are skipped). Both the
// 1Password gate (node op_gate.go) and the Cua Driver gate (computer-use nodecua) follow shell wrapper chains the same
// way, so the classification lives in this neutral shell leaf rather than in either feature.
var WrapperPrograms = map[string]bool{
	"env": true, "sudo": true, "exec": true, "nohup": true, "time": true, "command": true, "nice": true,
	"timeout": true, "stdbuf": true,
}

// ShellControlWords are shell keywords that can precede a command in a segment Split keeps whole.
var ShellControlWords = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "while": true, "until": true, "do": true,
	"!": true, "{": true, "}": true,
}

// WrapperValueOptions are the wrapper options that take the next word, by wrapper. An option not listed for that
// wrapper is skipped alone (the safest reading of the command follows it), and an --option=value carries its value
// already.
var WrapperValueOptions = map[string]map[string]bool{
	"env": {
		"-u": true, "--unset": true, "-C": true, "--chdir": true, "-S": true, "--split-string": true,
	},
	"sudo": {
		"-g": true, "--group": true, "-p": true, "--prompt": true, "-h": true, "--host": true,
		"-u": true, "--user": true, "-r": true, "--role": true, "-t": true, "--type": true,
		"-U": true, "--other-user": true, "-D": true, "-R": true, "--chroot": true,
		"-C": true, "--close-from": true, "-T": true, "--command-timeout": true,
	},
	"exec":    {"-a": true, "--argv0": true},
	"nice":    {"-n": true, "--adjustment": true},
	"timeout": {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"stdbuf":  {"-i": true, "-o": true, "-e": true, "--input": true, "--output": true, "--error": true},
	"time":    {"-f": true, "--format": true, "-o": true, "--output": true},
}
