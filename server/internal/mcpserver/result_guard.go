package mcpserver

import (
	"os"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	// defaultMCPMaxResultBytes caps runaway MCP tool outputs at the Go stdio boundary while staying
	// above explicit 40 KB read requests (agent_read/conversation_read/a2a_read/kb_get/agents_list).
	// Callers on hosts with tighter truncation caps (e.g. ~10 KB) can override via PERSONA_MCP_MAX_RESULT_BYTES.
	defaultMCPMaxResultBytes = 48 * 1024
	minMCPMaxResultBytes     = 512
	maxMCPMaxResultBytes     = 256 * 1024
)

func configuredMCPMaxResultBytes() int {
	raw := strings.TrimSpace(os.Getenv("PERSONA_MCP_MAX_RESULT_BYTES"))
	if raw == "" {
		return defaultMCPMaxResultBytes
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minMCPMaxResultBytes {
		return defaultMCPMaxResultBytes
	}
	return min(n, maxMCPMaxResultBytes)
}

func skipResultGuard(toolName string) bool {
	switch toolName {
	case "persona_tools_search", workSearchName:
		return true
	default:
		return false
	}
}

// guardToolResult applies a defensive head+tail + error-line guard to oversized Persona MCP
// text results so host runtimes do not head-truncate away conclusions, links, or error lines.
func guardToolResult(toolName string, res *proto.ToolResult) {
	guardToolResultWithLimit(toolName, res, configuredMCPMaxResultBytes())
}

func guardToolResultWithLimit(toolName string, res *proto.ToolResult, maxBytes int) {
	if res == nil || maxBytes <= 0 || skipResultGuard(toolName) {
		return
	}
	label := toolName
	if label == "" {
		label = "mcp tool"
	}
	for i := range res.Content {
		if res.Content[i].Type != "text" || len(res.Content[i].Text) <= maxBytes {
			continue
		}
		res.Content[i].Text = textfmt.ShapeHeadTail(res.Content[i].Text, maxBytes, label)
	}
}
