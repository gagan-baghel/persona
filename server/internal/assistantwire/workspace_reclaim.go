package assistantwire

import (
	"strconv"
	"strings"
	"time"
)

// WorkspaceRetention is the effective policy on /assistant. Hour values also represent
// existing manager.json settings that predate the presets.
type WorkspaceRetention string

const (
	WorkspaceRetentionOff       WorkspaceRetention = "off"
	WorkspaceRetentionImmediate WorkspaceRetention = "immediate"
	WorkspaceRetentionDefault   WorkspaceRetention = "24h"
	MaxWorkspaceRetentionHours                     = 24 * 365
)

func WorkspaceRetentionFromLegacy(hours *int) WorkspaceRetention {
	if hours == nil {
		return WorkspaceRetentionDefault
	}
	if *hours <= 0 || *hours > MaxWorkspaceRetentionHours {
		return WorkspaceRetentionOff
	}
	return WorkspaceRetention(strconv.Itoa(*hours) + "h")
}

func (r WorkspaceRetention) Grace() (time.Duration, bool) {
	if r == WorkspaceRetentionImmediate {
		return 0, true
	}
	text, ok := strings.CutSuffix(string(r), "h")
	hours, err := strconv.Atoi(text)
	return time.Duration(hours) * time.Hour, ok && err == nil && hours > 0 && hours <= MaxWorkspaceRetentionHours && strconv.Itoa(hours) == text
}

const WorkspaceRetentionSettingKey = "assistant.workspace_cleanup_retention"

// WorkspaceRetentionSetting keeps the upgrade boundary even when older Managers write
// the general profile. An empty override inherits the legacy configuration.
type WorkspaceRetentionSetting struct {
	Override WorkspaceRetention `json:"retention,omitempty"`
	Since    time.Time          `json:"effective_since"`
}

type WorkspaceReclaimWindow struct {
	Setting WorkspaceRetentionSetting
	Cutoff  time.Time
}

func (w WorkspaceReclaimWindow) Includes(closedAt time.Time) bool {
	return !w.Setting.Since.IsZero() && !closedAt.Before(w.Setting.Since) && !closedAt.After(w.Cutoff)
}
