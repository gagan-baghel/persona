package larkgateport

import "strings"

// CommandWrapper takes shell-quoted usage and script arguments.
func CommandWrapper(mark, flags, usage, script, base string) string {
	baseCheck := ""
	if base != "" && strings.Trim(base, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == "" && (base[0] < '0' || base[0] > '9') {
		baseCheck = `[ -z "${` + base + `:-}" ] && `
	}
	probe := `if ` + baseCheck + `[ -z "${PERSONA_ASSISTANT_BIN:-}" ]; then
  echo 'This command is only available in assistant conversations. Workers should report to their supervisor or use an authorized MCP tool. Do not search local settings or credentials.' >&2
  exit 1
fi
`
	return "#!/bin/sh\n" + mark + "\n" +
		"if [ \"$#\" -eq 1 ]; then\n" +
		"  case \"$1\" in\n" +
		"    " + flags + ") printf '%s\\n' " + usage + " >&2; exit 2 ;;\n" +
		"  esac\n" +
		"fi\n" +
		probe + "exec bash " + script + " \"$@\"\n"
}
