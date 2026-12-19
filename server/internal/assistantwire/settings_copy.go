package assistantwire

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/buswire"
)

const (
	RouteSettingsCopy        = "POST /api/v1/assistant/settings/copy"
	RouteSettingsCopyPreview = RouteSettingsCopy + "/preview"
	CapabilitySettingsCopy   = "settings_copy_v1"
	CodeSettingsCopyDisabled = "settings_v2_disabled"
	SettingsCopyBodyMax      = 8 << 10
	SettingsCopyMaxTargets   = 16

	// SettingsCopyProofHeader carries the hub's admission for the live owner request.
	SettingsCopyProofHeader  = "X-Persona-Settings-Copy-Proof"
	AppSettingsCopyTarget    = "copy.target"
	MethodSettingsCopyTarget = "assistant.settings.copy_target"
)

func init() { Routes = append(Routes, RouteSettingsCopyPreview, RouteSettingsCopy) }

// SettingsCopyKey names a portable boolean preference. The settings component admits the supported keys.
type SettingsCopyKey string

const (
	CopyMainTasksQuiet             SettingsCopyKey = "main_tasks_quiet"
	CopySupervisedTasksQuietUnread SettingsCopyKey = "supervised_tasks_quiet_unread"
	CopyMainBackgroundFolded       SettingsCopyKey = "main_background_folded"
	CopyRecentTaskChats            SettingsCopyKey = "recent_task_chats"
	CopyIdleAutoCompact            SettingsCopyKey = "idle_auto_compact"
)

// SettingsCopyRevision identifies the selected saved preferences on one manager at preview time.
type SettingsCopyRevision string

// SettingsCopySelection names a target. A write requires the revision returned by preview for that target.
type SettingsCopySelection struct {
	Manager  ManagerID            `json:"manager"`
	Revision SettingsCopyRevision `json:"revision,omitempty"`
}

// SettingsCopyRequest selects targets and keys from the source named by X-Persona-Manager or ?manager=.
// Preview accepts an omitted keys list to show all portable preferences. Execute requires explicit keys and a source revision.
type SettingsCopyRequest struct {
	Keys           []SettingsCopyKey       `json:"keys,omitempty"`
	Targets        []SettingsCopySelection `json:"targets"`
	SourceRevision SettingsCopyRevision    `json:"source_revision,omitempty"`
}

// SettingsCopyValue always carries the resolved boolean, including false.
type SettingsCopyValue struct {
	Key   SettingsCopyKey `json:"key"`
	Value bool            `json:"value"`
}

// SettingsCopyStatus is the outcome for one target manager. Unknown includes an unconfirmed write.
type SettingsCopyStatus string

const (
	SettingsCopyOK       SettingsCopyStatus = "ok"
	SettingsCopyOffline  SettingsCopyStatus = "offline"
	SettingsCopyConflict SettingsCopyStatus = "conflict"
	SettingsCopyDenied   SettingsCopyStatus = "denied"
	SettingsCopyUnknown  SettingsCopyStatus = "unknown"
)

func (s *SettingsCopyStatus) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch status := SettingsCopyStatus(value); status {
	case SettingsCopyOK, SettingsCopyOffline, SettingsCopyConflict, SettingsCopyDenied:
		*s = status
	default:
		*s = SettingsCopyUnknown
	}
	return nil
}

// SettingsCopyOutcome describes the portable keys that would change or changed. Only ok carries a revision.
type SettingsCopyOutcome struct {
	Status      SettingsCopyStatus   `json:"status"`
	Revision    SettingsCopyRevision `json:"revision,omitempty"`
	ChangedKeys []SettingsCopyKey    `json:"changed_keys,omitempty"`
}

type SettingsCopyTargetResult struct {
	Manager ManagerID `json:"manager"`
	SettingsCopyOutcome
}

// SettingsCopyResult reports each target independently and in request order.
type SettingsCopyResult struct {
	Source         ManagerID                  `json:"source"`
	SourceRevision SettingsCopyRevision       `json:"source_revision"`
	SourceValues   []SettingsCopyValue        `json:"source_values"`
	Targets        []SettingsCopyTargetResult `json:"targets"`
}

// SettingsCopyEdit is the typed manager RPC. Apply requires a reviewed revision to write.
type SettingsCopyEdit struct {
	Apply    bool                 `json:"apply"`
	Values   []SettingsCopyValue  `json:"values"`
	Revision SettingsCopyRevision `json:"revision,omitempty"`
}

// SettingsCopyRelay is a source manager's callback to the hub for one authorized target.
type SettingsCopyRelay struct {
	Proof  string           `json:"proof"`
	Target ManagerID        `json:"target"`
	Edit   SettingsCopyEdit `json:"edit"`
}

var SettingsCopyTargetMethod = buswire.Method[SettingsCopyEdit, SettingsCopyOutcome]{Name: MethodSettingsCopyTarget}
