package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type machinesListArgs struct {
	Detail    string `json:"detail"`
	MachineID string `json:"machine_id"`
}

type machinesLaunchCatalogResult struct {
	Detail    string                               `json:"detail"`
	Computers []assistantwire.LaunchCatalogMachine `json:"computers"`
}

// toolMachinesListWithArgs handles machines_list: with empty detail it keeps the existing resource snapshot
// contract; with detail="launch" it returns the same launch.CatalogView capability catalog as a2a_sessions(presets=true).
func (s *Service) toolMachinesListWithArgs(ctx context.Context, args json.RawMessage) (string, error) {
	var a machinesListArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", fmt.Errorf("invalid machines_list arguments: %w", err)
		}
	}
	detail := strings.TrimSpace(a.Detail)
	switch detail {
	case "":
		return s.toolMachinesList(ctx)
	case "launch":
		catalog := s.models().LaunchCatalog(ctx, strings.TrimSpace(a.MachineID))
		out, err := json.Marshal(machinesLaunchCatalogResult{
			Detail:    "launch",
			Computers: catalog,
		})
		return string(out), err
	default:
		return "", fmt.Errorf("unsupported machines_list detail %q (supported: \"launch\")", detail)
	}
}
