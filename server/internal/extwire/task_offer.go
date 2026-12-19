package extwire

import "github.com/nwverse/persona/server/internal/wireids"

type MarketID string

type TaskOfferState string

const (
	OfferAvailable         TaskOfferState = "available"
	OfferInstalledEnabled  TaskOfferState = "installed_enabled"
	OfferInstalledDisabled TaskOfferState = "installed_disabled"
	OfferUpgradable        TaskOfferState = "upgradable"
	OfferIncompatible      TaskOfferState = "incompatible"
)

func (state TaskOfferState) ValidFilter() bool {
	switch state {
	case "", "installed", OfferAvailable, OfferInstalledEnabled, OfferInstalledDisabled, OfferUpgradable, OfferIncompatible:
		return true
	}
	return false
}

type TaskOfferKind string

type TaskOfferAction string

const (
	OfferUse       TaskOfferAction = "use"
	OfferOpen      TaskOfferAction = "open"
	OfferLoad      TaskOfferAction = "load"
	OfferConfigure TaskOfferAction = "configure"
	OfferInstall   TaskOfferAction = "install"
)

type TaskOfferClientTier string

const (
	OfferHeadless    TaskOfferClientTier = "headless"
	OfferDeclarative TaskOfferClientTier = "declarative"
	OfferWebBundle   TaskOfferClientTier = "web_bundle"
)

type TaskOffer struct {
	ID               wireids.ExtensionID `json:"id"`
	Name             string              `json:"name"`
	Description      string              `json:"description,omitempty"`
	MarketID         MarketID            `json:"market_id,omitempty"`
	MarketName       string              `json:"market_name,omitempty"`
	Version          string              `json:"version"`
	Publisher        string              `json:"publisher,omitempty"`
	Homepage         string              `json:"homepage,omitempty"`
	IconURL          string              `json:"icon_url,omitempty"`
	Downloads        *int64              `json:"downloads,omitempty"`
	Provenance       WebBundleProvenance `json:"provenance,omitempty"`
	InstallState     TaskOfferState      `json:"install_state"`
	InstalledVersion string              `json:"installed_version,omitempty"`
	Problem          string              `json:"problem,omitempty"`
	Blocker          string              `json:"blocker,omitempty"`
	NextAction       TaskOfferAction     `json:"next_action,omitempty"`
	Contributes      map[string][]string `json:"contributes"`
	Tags             []string            `json:"tags"`
	Categories       []string            `json:"categories"`
	Clients          []string            `json:"clients,omitempty"`
	ClientTier       TaskOfferClientTier `json:"client_tier"`
	ZeroConfig       bool                `json:"zero_config"`
	MatchScore       int                 `json:"match_score,omitempty"`
}

type TaskOffers struct {
	Offers []TaskOffer `json:"offers"`
}
