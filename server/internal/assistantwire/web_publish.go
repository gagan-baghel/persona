package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// WebPublishAction selects the operation of web_publish.
type WebPublishAction string

const (
	WebPublishActionPublish     WebPublishAction = "publish"
	WebPublishActionList        WebPublishAction = "list"
	WebPublishActionWithdraw    WebPublishAction = "withdraw"
	WebPublishActionUnpublish   WebPublishAction = "unpublish"
	WebPublishActionStateList   WebPublishAction = "state_list"
	WebPublishActionStateGet    WebPublishAction = "state_get"
	WebPublishActionStateSet    WebPublishAction = "state_set"
	WebPublishActionStateDelete WebPublishAction = "state_delete"
	// WebPublishActionGuestAppend turns a page's guest-append storage scope on (after the owner confirms) or off.
	WebPublishActionGuestAppend WebPublishAction = "guest_append"
)

// Valid reports whether a is a valid web_publish action.
func (a WebPublishAction) Valid() bool {
	switch a {
	case "", WebPublishActionPublish, WebPublishActionList, WebPublishActionWithdraw, WebPublishActionUnpublish,
		WebPublishActionStateList, WebPublishActionStateGet, WebPublishActionStateSet, WebPublishActionStateDelete,
		WebPublishActionGuestAppend:
		return true
	default:
		return false
	}
}

// WebPublishSwitch is the state a web_publish call asks a page switch to take (action guest_append).
type WebPublishSwitch string

const (
	WebPublishSwitchUnset WebPublishSwitch = ""
	WebPublishSwitchOn    WebPublishSwitch = "on"
	WebPublishSwitchOff   WebPublishSwitch = "off"
)

// Valid reports whether s is unset, on or off.
func (s WebPublishSwitch) Valid() bool {
	return s == WebPublishSwitchUnset || s == WebPublishSwitchOn || s == WebPublishSwitchOff
}

func (s WebPublishSwitch) Matches(enabled *bool) bool {
	if enabled == nil {
		return s == WebPublishSwitchUnset
	}
	return *enabled && s == WebPublishSwitchOn || !*enabled && s == WebPublishSwitchOff
}

// WebPublishNetwork selects the network policy requested on a draft.
type WebPublishNetwork string

const (
	WebPublishNetworkDefault  WebPublishNetwork = ""
	WebPublishNetworkOffline  WebPublishNetwork = ArtifactNetworkOffline
	WebPublishNetworkStandard WebPublishNetwork = ArtifactNetworkStandard
	WebPublishNetworkOpen     WebPublishNetwork = ArtifactNetworkOpen
)

// Valid reports whether n is a valid network policy value.
func (n WebPublishNetwork) Valid() bool {
	return n == WebPublishNetworkDefault || n == WebPublishNetworkOffline || n == WebPublishNetworkStandard || n == WebPublishNetworkOpen
}

// WebPublishOutcomeStatus reports the final outcome of a web_publish tool call.
type WebPublishOutcomeStatus string

const (
	WebPublishOutcomePublished     WebPublishOutcomeStatus = "published"
	WebPublishOutcomeAutoUpdated   WebPublishOutcomeStatus = "auto_updated"
	WebPublishOutcomeDeclined      WebPublishOutcomeStatus = "declined"
	WebPublishOutcomeCancelled     WebPublishOutcomeStatus = "cancelled"
	WebPublishOutcomeWithdrawn     WebPublishOutcomeStatus = "withdrawn"
	WebPublishOutcomeUnpublished   WebPublishOutcomeStatus = "unpublished"
	WebPublishOutcomeListed        WebPublishOutcomeStatus = "listed"
	WebPublishOutcomeStateListed   WebPublishOutcomeStatus = "state_listed"
	WebPublishOutcomeStateRead     WebPublishOutcomeStatus = "state_read"
	WebPublishOutcomeStateNotFound WebPublishOutcomeStatus = "state_not_found"
	WebPublishOutcomeStateWritten  WebPublishOutcomeStatus = "state_written"
	WebPublishOutcomeStateDeleted  WebPublishOutcomeStatus = "state_deleted"
	// WebPublishOutcomeGuestAppendOn and Off report the page's guest-append scope after a guest_append call.
	WebPublishOutcomeGuestAppendOn  WebPublishOutcomeStatus = "guest_append_on"
	WebPublishOutcomeGuestAppendOff WebPublishOutcomeStatus = "guest_append_off"
)

// Valid reports whether s is a valid web_publish outcome status.
func (s WebPublishOutcomeStatus) Valid() bool {
	switch s {
	case WebPublishOutcomePublished, WebPublishOutcomeAutoUpdated, WebPublishOutcomeDeclined,
		WebPublishOutcomeCancelled, WebPublishOutcomeWithdrawn, WebPublishOutcomeUnpublished, WebPublishOutcomeListed,
		WebPublishOutcomeStateListed, WebPublishOutcomeStateRead, WebPublishOutcomeStateNotFound,
		WebPublishOutcomeStateWritten, WebPublishOutcomeStateDeleted, WebPublishOutcomeGuestAppendOn, WebPublishOutcomeGuestAppendOff:
		return true
	default:
		return false
	}
}

// WebPublishViewID identifies a live view card (view_...) in the calling conversation.
type WebPublishViewID string

// WebPublishFromView identifies a live view card in the calling conversation whose HTML component should be published.
type WebPublishFromView struct {
	ID      WebPublishViewID `json:"id"`
	Version int64            `json:"version"`
}

// WebPublishCaller identifies the assistant conversation or Agent session invoking web_publish.
type WebPublishCaller struct {
	MachineID wireids.MachineID
	SessionID wireids.SessionID
}

// WebPublishRequest holds a scoped publishing request.
type WebPublishRequest struct {
	Action              WebPublishAction        `json:"action,omitempty"`
	Title               string                  `json:"title,omitempty"`
	Summary             string                  `json:"summary,omitempty"`
	HTML                string                  `json:"html,omitempty"`
	SourcePath          string                  `json:"source_path,omitempty"`
	Machine             string                  `json:"machine,omitempty"`
	FromView            *WebPublishFromView     `json:"from_view,omitempty"`
	TargetArtifactID    ArtifactID              `json:"target_artifact_id,omitempty"`
	DraftID             ArtifactDraftID         `json:"draft_id,omitempty"`
	NetworkLevel        WebPublishNetwork       `json:"network_level,omitempty"`
	DownloadsPolicy     ArtifactDownloadsPolicy `json:"downloads_policy,omitempty"`
	SuggestedExpiryDays *int                    `json:"suggested_expiry_days,omitempty"`
	Note                string                  `json:"note,omitempty"`
	Scope               ArtifactStateScope      `json:"scope,omitempty"`
	Key                 string                  `json:"key,omitempty"`
	Value               ArtifactStateValue      `json:"value,omitempty"`
	IfMatch             *int64                  `json:"if_match,omitempty"`
	Prefix              string                  `json:"prefix,omitempty"`
	Limit               int                     `json:"limit,omitempty"`
	Cursor              string                  `json:"cursor,omitempty"`
	IncludeValues       bool                    `json:"include_values,omitempty"`
	GuestAppend         WebPublishSwitch        `json:"-"`
}

// WebPublishResult is the structured JSON returned to the assistant model.
type WebPublishResult struct {
	Status         WebPublishOutcomeStatus    `json:"status"`
	DataTrust      string                     `json:"data_trust,omitempty"`
	DraftID        ArtifactDraftID            `json:"draft_id,omitempty"`
	ArtifactID     ArtifactID                 `json:"artifact_id,omitempty"`
	Version        int                        `json:"version,omitempty"`
	URL            string                     `json:"url,omitempty"`
	AutoUpdate     bool                       `json:"auto_update,omitempty"`
	ExpiresAt      time.Time                  `json:"expires_at,omitzero"`
	NetworkLevel   string                     `json:"network_level,omitempty"`
	AllowDownloads bool                       `json:"allow_downloads,omitempty"`
	FallbackReason string                     `json:"fallback_reason,omitempty"`
	Warnings       []ArtifactWarning          `json:"warnings,omitempty"`
	Artifacts      []ArtifactSummaryItem      `json:"artifacts,omitempty"`
	Drafts         []ArtifactDraftSummaryItem `json:"drafts,omitempty"`
	Scope          ArtifactStateScope         `json:"scope,omitempty"`
	StateItem      *ArtifactStateItem         `json:"state_item,omitempty"`
	StateItems     []ArtifactStateItem        `json:"state_items,omitempty"`
	NextCursor     string                     `json:"next_cursor,omitempty"`
	GuestLimits    *ArtifactGuestAppendLimits `json:"guest_append_limits,omitempty"`
	Message        string                     `json:"message,omitempty"`
}
