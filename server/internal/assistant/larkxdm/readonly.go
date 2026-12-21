package larkxdm

import (
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// ReadOnlyToolNames is the curated "standard read-only" tier for a private-DM visitor. It contains only hub read
// tools: knowledge base reads, task/todo reads and agent reads. Write, execute, outbound, mail, settings and secret
// tools are deliberately absent; the GuestTools allowlist makes anything not listed invisible and refused.
//
// The list is fixed by the product decision for phase one. It is not derived from the owner's catalog, so a tool
// renamed or added upstream cannot widen the tier by accident.
var ReadOnlyToolNames = []string{
	"kb_list",
	"kb_get",
	"kb_search",
	"task_list",
	"task_get",
	"todo_list",
	"todo_get",
	"agents_list",
	"agent_read",
}

// ReadOnlyToolNamesWithReply returns the reply delivery tool plus the read-only tier in stable order.
func ReadOnlyToolNamesWithReply() []string {
	out := make([]string, 0, len(ReadOnlyToolNames)+1)
	out = append(out, ReplyTool)
	out = append(out, ReadOnlyToolNames...)
	return out
}

// IsReadOnlyTool reports whether name is part of the curated standard read-only tier.
func IsReadOnlyTool(name string) bool {
	for _, listed := range ReadOnlyToolNames {
		if name == listed {
			return true
		}
	}
	return false
}

// StartToolNames builds the persisted GuestTools allowlist for one turn: the reply tool always, the curated
// read-only tier when enabled, and the granted bounded workspace reads. Names are de-duplicated in stable order.
func StartToolNames(readOnly bool, workspaceTools []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	add(ReplyTool)
	if readOnly {
		for _, name := range ReadOnlyToolNames {
			add(name)
		}
	}
	for _, name := range workspaceTools {
		add(name)
	}
	return out
}

// protoTools returns the read-only tier's wire definitions from the shared prompt catalog. The outer discovery
// layer localizes descriptions for the request language.
func ReadOnlyProtoTools() []proto.Tool {
	return prompts.WireTools(ReadOnlyToolNames, false)
}
