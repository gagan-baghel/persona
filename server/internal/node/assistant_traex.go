package node

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

var errTraexAssistantOrigin = refusal(
	proto.CodeLauncherIncompatible,
	"TRAE CLI headless execution requires a supported, attested conversation origin",
	map[string]any{"retryable": false, "reason": "traex_assistant_origin"},
)

// A missing origin decision on a cold resume may belong to an Inbox thread.
func traexAssistantOrigin(origin string, known bool) bool {
	return known && slices.Contains([]string{"", "user", "task", "spawned", originInbox}, origin)
}

// Inbox receives only its manager-selected modes. Other conversations may also run read-only Plan turns.
func traexPermissionMode(origin, mode string) string {
	if origin != originInbox && mode == proto.ModePlan {
		return mode
	}
	return inboxPermissionMode(mode, "", false)
}

func (n *Node) traexAssistantArgs(key string) ([]string, bool) {
	personaMCPOnly := n.hubSupportsPersonaContracts()
	env := `{PERSONA_ASSISTANT="1",PERSONA_SESSION_ID=` + tomlString(key)
	if n.dir != "" {
		env += ",PERSONA_HOME=" + tomlString(n.dir)
	}
	args := []string{
		"-c", "mcp_servers.persona.command=" + tomlString(n.bin),
		"-c", `mcp_servers.persona.args=["mcp"]`,
		"-c", "mcp_servers.persona.env=" + env + "}",
		"-c", "mcp_servers.persona.tool_timeout_sec=" + strconv.Itoa(codexToolTimeout),
		"-c", "mcp_servers.persona.startup_timeout_sec=30",
		"-c", `shell_environment_policy.inherit="all"`,
		"-c", "shell_environment_policy.ignore_default_excludes=true",
		"--disable", "memories",
	}
	if !personaMCPOnly {
		args = compat.CodexMCPAliases(args)
	}
	args = append(args,
		"--disable", "apps",
		"--enable", "tool_call_mcp_elicitation",
		"--disable", "request_permissions_tool",
		"--disable", "skill_mcp_dependency_install",
		"--disable", "hooks",
		"--disable", "plugins",
	)
	return args, personaMCPOnly
}

func (n *Node) traexAssistantCommand(shell, launcher string, args []string) *exec.Cmd {
	env := identity.Environment(withoutEnv(os.Environ(), []string{categoriesEnv}), "PERSONA_ASSISTANT=1")
	cmd := shellCLICommand(context.Background(), shell, n.launcherForScript(launcher)+" app-server --stdio", args)
	cmd.Env = withOpGuardEnv(env, n.dir)
	return cmd
}

func (c *codexConn) isTraexPersonaMCP(server string) bool {
	return server == "persona" || !c.p.personaMCPOnly && server == compat.MCPServer
}
