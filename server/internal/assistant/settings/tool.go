package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ToolName is the settings tool's identity in discovery and execution.
const ToolName = "persona_settings"

// CheckSettingLocation enforces which conversation may mutate location-restricted settings.
func CheckSettingLocation(action, key, machineID, sessionID, mainSession, mainMachine string, sameMachine func(a, b string) bool, isOwnActiveLead func(targetID string) bool) error {
	if action != "set" {
		return nil
	}
	same := func(a, b string) bool {
		if a == "" || b == "" {
			return false
		}
		if sameMachine != nil {
			return sameMachine(a, b)
		}
		return a == b
	}
	isMain := sessionID != "" && sessionID == mainSession && same(machineID, mainMachine)
	if key == "assistant.standing_authorizations" || key == "assistant.agent_communication" {
		if !isMain {
			return errors.New("only the main conversation may change standing authorizations")
		}
		return nil
	}
	if targetID, ok := DirectionPromptID(key); ok {
		if !isMain && (sessionID == "" || sessionID != targetID || isOwnActiveLead == nil || !isOwnActiveLead(targetID)) {
			return errors.New("only the main conversation or the direction's own active lead may change its direction prompt")
		}
		return nil
	}
	if _, ok := DirectionAutoReviewPolicyID(key); ok {
		if !isMain {
			return errors.New("only the main conversation may change direction auto-review policies")
		}
	}
	return nil
}

// Tool lists the owner catalogs or gives an action to its owner. The manager applies its own actions, including
// exact-grant handling, before the remaining actions are handed to the hub's original tool route.
func Tool(ctx context.Context, h toolHost, call assistantwire.ToolCall, action string, runManaged func() (proto.ToolResult, bool)) proto.ToolResult {
	if result, handled := devicePrefsTool(ctx, h, call, action); handled {
		return result
	}
	if action != "" && action != "list" {
		if result, handled := runManaged(); handled {
			return result
		}
		return h.RunHubSetting(ctx, call)
	}
	var filter assistantwire.SettingsFilter
	if err := json.Unmarshal(call.Arguments, &filter); err != nil {
		return proto.TextResult(fmt.Sprintf("invalid arguments: %v", err), true)
	}
	return listFilteredSettings(ctx, h, filter)
}
