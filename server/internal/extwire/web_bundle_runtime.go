package extwire

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

const webBundleRuntimePath = "/api/v1/extensions/{id}/web-bundles/{page}"

type WebBundlePlace struct {
	Tier  WebBundleTier `json:"tier"`
	Entry string        `json:"entry"`
}

type WebBundleResources struct {
	Scripts map[string]string `json:"scripts,omitempty"`
	Styles  map[string]string `json:"styles,omitempty"`
}

type WebBundlePayload struct {
	Digest    PageDigest         `json:"digest"`
	Revision  PageRevision       `json:"revision"`
	Entry     string             `json:"entry"`
	HTML      string             `json:"html"`
	Assets    map[string]string  `json:"assets"`
	Resources WebBundleResources `json:"resources,omitzero"`
}

func (payload WebBundlePayload) Encode() ([]byte, error) {
	raw, err := json.Marshal(payload)
	if len(raw) > WebBundlePayloadBytesMost {
		return nil, errors.New("web_bundle payload exceeds the encoded size limit")
	}
	return raw, err
}

// WebBundleInstance pins a page and any action confirmation to the grant it opened with.
type WebBundleInstance struct {
	WebBundleIntent
	ActivationID          WebBundleActivationID `json:"activation_id"`
	GrantID               WebBundleGrantID      `json:"grant_id"`
	BackendArtifactDigest PageDigest            `json:"backend_artifact_digest,omitempty"`
}

const (
	WebBundlePayloadBytesMost       = wire.WebBundlePayloadBytesMost
	WebBundleActionBytesMost        = wire.WebBundleActionBytesMost
	WebBundleQueryRequestBytesMost  = wire.WebBundleQueryRequestBytesMost
	WebBundleQueryResponseBytesMost = wire.WebBundleQueryResponseBytesMost
)

type WebBundleVerificationMethod string

const (
	WebBundleBiometric    WebBundleVerificationMethod = "biometric"
	WebBundleOwnerConfirm WebBundleVerificationMethod = "owner_confirm"
)

func (method WebBundleVerificationMethod) Valid() bool {
	return method == "" || method == WebBundleBiometric || method == WebBundleOwnerConfirm
}

type WebBundleActionRequest struct {
	WebBundleInstance
	UserGesture        bool                        `json:"user_gesture"`
	Confirmed          bool                        `json:"confirmed,omitempty"`
	VerificationMethod WebBundleVerificationMethod `json:"verification_method,omitempty"`
	Payload            map[string]string           `json:"payload,omitempty"`
	Params             wire.WebBundleValue         `json:"params,omitempty"`
}

type WebBundleDataQueryRequest struct {
	WebBundleInstance
	Params wire.WebBundleValue `json:"params,omitempty"`
}

type WebBundleDataQueryResponse = wire.UIQueryResult

// WebBundlePageState is opaque state supplied by the extension for the guest page.
type WebBundlePageState string

// WebBundleActionResponse projects data from the existing ui.action result.
// It carries text for the guest and never opens URLs or pages in Persona.
type WebBundleActionResponse struct {
	Toast         string                     `json:"toast,omitempty"`
	State         WebBundlePageState         `json:"state,omitempty"`
	Data          wire.WebBundleValue        `json:"data,omitempty"`
	ProtectedCopy *WebBundleProtectedCopyRef `json:"protected_copy,omitempty"`
}

type WebBundleProtectedCopyRef struct {
	Ref               string    `json:"ref"`
	ExpiresAt         time.Time `json:"expires_at"`
	ClearAfterSeconds int       `json:"clear_after_seconds"`
	Label             string    `json:"label,omitempty"`
	Toast             string    `json:"toast,omitempty"`
}

type WebBundleCopyRefConsumeResponse struct {
	Text              string `json:"text"`
	Sensitive         bool   `json:"sensitive"`
	ClearAfterSeconds int    `json:"clear_after_seconds"`
	Label             string `json:"label,omitempty"`
	Toast             string `json:"toast,omitempty"`
}

// WebBundleEventType identifies a Web bundle event sent by the hub.
type WebBundleEventType string

const EventWebBundleGrantRevoked WebBundleEventType = "extensions.web_bundle_grant_revoked"

func (t WebBundleEventType) Valid() bool { return t == EventWebBundleGrantRevoked }

type WebBundleRevokedEvent struct {
	Type    WebBundleEventType `json:"type"`
	Manager string             `json:"manager"`
	GrantID WebBundleGrantID   `json:"grant_id"`
}
