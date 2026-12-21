package assistantwire

// SetupCheckupStatus describes the effect on setup. Unverified checks are degraded, not broken.
type SetupCheckupStatus string

const (
	SetupCheckupOK       SetupCheckupStatus = "ok"
	SetupCheckupDegraded SetupCheckupStatus = "degraded"
	SetupCheckupBroken   SetupCheckupStatus = "broken"
)

// SetupCheckupCategory identifies the part of setup a check covers.
type SetupCheckupCategory string

const (
	SetupCheckupHub        SetupCheckupCategory = "hub"
	SetupCheckupModel      SetupCheckupCategory = "model_launcher"
	SetupCheckupChannel    SetupCheckupCategory = "channel"
	SetupCheckupConnector  SetupCheckupCategory = "connector"
	SetupCheckupPermission SetupCheckupCategory = "notification_permission"
	SetupCheckupPush       SetupCheckupCategory = "push"
	SetupCheckupPairing    SetupCheckupCategory = "device_pairing"
)

// SetupCheckupCode identifies a check outcome independently of its display language.
type SetupCheckupCode string

// SetupCheckupAction is a suggested settings destination, never a command to execute.
type SetupCheckupAction string

const (
	SetupCheckupNoAction          SetupCheckupAction = "none"
	SetupCheckupOpenConnection    SetupCheckupAction = "open_connection_settings"
	SetupCheckupOpenModels        SetupCheckupAction = "open_model_settings"
	SetupCheckupOpenChannels      SetupCheckupAction = "open_channel_settings"
	SetupCheckupOpenConnectors    SetupCheckupAction = "open_connector_settings"
	SetupCheckupOpenNotifications SetupCheckupAction = "open_notification_settings"
	SetupCheckupOpenDevices       SetupCheckupAction = "open_device_settings"
)

// SetupCheckupItem is one redacted result and the next step a client can offer.
type SetupCheckupItem struct {
	Code     SetupCheckupCode     `json:"code"`
	Category SetupCheckupCategory `json:"category"`
	Status   SetupCheckupStatus   `json:"status"`
	Title    string               `json:"title"`
	Detail   string               `json:"detail"`
	Hint     string               `json:"hint"`
	Action   SetupCheckupAction   `json:"action"`
}

// SetupCheckup contains the same ordered checks for every client. Status is the worst item status.
type SetupCheckup struct {
	Status SetupCheckupStatus `json:"status"`
	Items  []SetupCheckupItem `json:"items"`
}
