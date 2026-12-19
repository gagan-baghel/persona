package seam

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// Tool is one assistant MCP tool a module answers: its name and how it answers a call's arguments with the text every
// tool returns. Its description and schema stay in internal/prompts (mcp/<scene>/<name>.md) and its name in the
// assistant's tool list; the module only answers it, behind the checks package assistant runs on every call. The
// zero Tool is no tool; only NewTool makes one.
type Tool struct {
	name string
	run  func(ctx context.Context, args json.RawMessage) (string, error)
}

// NewTool is the tool name, answered by fn. An empty name, one that is not lower-case words of [a-z0-9] joined by
// single underscores ("owner_messages"), or a nil fn is a defect.
func NewTool(name string, fn func(ctx context.Context, args json.RawMessage) (string, error)) Tool {
	const op = "seam.NewTool"
	if name == "" {
		defect.Raise(op, "a tool name is not empty")
	}
	if !snake(name) {
		defect.Raise(op, strconv.Quote(name)+" is no tool name: lower-case words of [a-z0-9] joined by single "+
			"underscores, as \"owner_messages\"")
	}
	if fn == nil {
		defect.Raise(op, strconv.Quote(name)+" has no function")
	}
	return Tool{name: name, run: fn}
}

// snake says whether name is words of [a-z0-9], the first starting with a letter, joined by single underscores.
func snake(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' || name[len(name)-1] == '_' {
		return false
	}
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '_' && name[i-1] != '_':
		default:
			return false
		}
	}
	return true
}

func (t Tool) made(op string) {
	if t.run == nil {
		defect.Raise(op, "a Tool comes from NewTool")
	}
}

// Tool answers t's calls once package assistant's own cases found none for its name (Registry.RunTool). A zero Tool,
// a name another module registered, or a call after Seal is a defect.
func (k Kernel) Tool(t Tool) {
	const op = "seam.Kernel.Tool"
	reg := k.registry(op)
	reg.open(op)
	t.made(op)
	if owner, taken := reg.tools[t.name]; taken {
		defect.Raise(op, strconv.Quote(t.name)+" is registered twice, by "+strconv.Quote(owner.module.moduleName)+" and "+
			strconv.Quote(k.module.moduleName))
	}
	reg.tools[t.name] = registeredTool{module: k.module, tool: t}
}

// registeredTool is a tool and the module that registered it.
type registeredTool struct {
	module ModuleName
	tool   Tool
}

// RunTool answers the tool name with args when a module registered it: ok is false when none did, and the caller goes
// on to its own. out and err are the tool's answer.
func (r *Registry) RunTool(ctx context.Context, name string, args json.RawMessage) (out string, ok bool, err error) {
	r.made("seam.Registry.RunTool")
	t, ok := r.tools[name]
	if !ok {
		return "", false, nil
	}
	out, err = t.tool.run(ctx, args)
	return out, true, err
}
