package assistant

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
)

// launcher_import is the managed MCP facade over the shell-alias import engine. The request, discovery, preview, card
// text, commit and readback are the models component's (models/launcher_import_tool.go); here are the tool, its owner
// approval and the recovery boundary that keeps discovered credentials out of any panic text.

func (s *Service) prepareLauncherImportCommit(ctx context.Context, in models.LauncherImport) (change *ownChange, err error) {
	// Re-preparation also runs on the approval-resolution goroutine, outside toolLauncherImport's recovery stack.
	defer func() {
		if recover() != nil {
			change, err = nil, models.ErrLauncherImportOperation
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, models.LauncherImportTimeout)
	defer cancel()
	plan, err := s.models().PrepareLauncherImport(ctx, in)
	if err != nil {
		return nil, err
	}
	return &ownChange{
		cardText: plan.Card,
		apply: func(ctx context.Context) (text string, err error) {
			committed := false
			defer func() {
				if recover() == nil {
					return
				}
				text = ""
				if committed {
					err = models.ErrLauncherImportReadback
				} else {
					err = models.ErrLauncherImportOperation
				}
			}()
			ctx, cancel := context.WithTimeout(ctx, models.LauncherImportTimeout)
			defer cancel()
			result, err := plan.Commit(ctx)
			if err != nil {
				return "", err
			}
			committed = true
			return plan.Readback(ctx, result)
		},
	}, nil
}

func (s *Service) toolLauncherImport(ctx context.Context, call ToolCall, raw json.RawMessage) (text string, err error) {
	// This is a confidentiality boundary, including for broken RPC/store error implementations. Do not let an outer
	// recovery format a panic value that may contain discovered credentials; the model gets one fixed diagnostic.
	defer func() {
		if recover() != nil {
			text, err = "", models.ErrLauncherImportOperation
		}
	}()
	in, err := models.DecodeLauncherImport(raw)
	if err != nil {
		return "", err
	}
	if in.Preview() {
		return s.models().LauncherImportPreview(ctx, in)
	}
	setting := ownSetting{
		Setting: Setting{Key: "launcher_import", Title: "Launcher import"}, toolName: "launcher_import",
		cardTitle: func(l i18n.Lang) string { return i18n.T(l, "assistant-settings_tool.title_launcher_import") },
		set: func(ctx context.Context, _ json.RawMessage) (*ownChange, error) {
			return s.prepareLauncherImportCommit(ctx, in)
		},
	}
	text, err = s.ownSettingAction(ctx, call, setting, "set", raw)
	if err != nil {
		return "", models.RedactLauncherImportError(err)
	}
	return text, nil
}
