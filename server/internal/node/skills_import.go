package node

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/node/localext"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (n *Node) importSkill(ctx context.Context, raw json.RawMessage) (any, error) {
	in, dir, scope, err := localext.ParseSkillImport(raw)
	if err != nil {
		if code := localext.SkillImportErrorCode(err); code != "" {
			return nil, &rpc.Error{Code: code, Message: code}
		}
		return nil, err
	}
	// This is a manager-to-node RPC, not an assistant-facing tool. Its scope and directory must agree.
	cwd, err := n.preparedDir(dir)
	if err != nil {
		return nil, &rpc.Error{Code: "skill_environment_changed", Message: "skill_environment_changed"}
	}
	out, err := n.skillImports.Import(ctx, assistantskills.ImportTarget{Scope: scope, Cwd: cwd}, in)
	var e *assistantskills.ImportError
	if errors.As(err, &e) {
		return nil, &rpc.Error{Code: e.Code, Message: e.Code}
	}
	return out, err
}
