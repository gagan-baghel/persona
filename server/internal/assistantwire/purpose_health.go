package assistantwire

import "time"

// PurposeCircuitState is the sliding-window circuit breaker state of a background API model purpose tuple.
type PurposeCircuitState string

const (
	PurposeCircuitClosed   PurposeCircuitState = "closed"
	PurposeCircuitOpen     PurposeCircuitState = "open"
	PurposeCircuitHalfOpen PurposeCircuitState = "half_open"
)

// Valid reports whether s is a supported circuit breaker state.
func (s PurposeCircuitState) Valid() bool {
	switch s {
	case PurposeCircuitClosed, PurposeCircuitOpen, PurposeCircuitHalfOpen:
		return true
	default:
		return false
	}
}

// PurposeFailureKind is what the last failed call of a purpose ran into, as the hub tells it from the error itself
// (#20353): the apps name it and suggest a remedy without reading the error's text.
type PurposeFailureKind string

const (
	// PurposeFailureTimeout: the call ran out of time (a deadline, HTTP 408 or 504).
	PurposeFailureTimeout PurposeFailureKind = "timeout"
	// PurposeFailureTruncated: the reply stopped at its output limit or held no usable answer.
	PurposeFailureTruncated PurposeFailureKind = "truncated"
	// PurposeFailureRateLimit: too many requests or an overloaded model (HTTP 429 or 529).
	PurposeFailureRateLimit PurposeFailureKind = "rate_limit"
	// PurposeFailureAuth: the key or its permission was refused (HTTP 401 or 403).
	PurposeFailureAuth PurposeFailureKind = "auth"
	// PurposeFailureUpstream: another 5xx, or the connection failed before the answer ended.
	PurposeFailureUpstream PurposeFailureKind = "upstream"
	// PurposeFailureOther: any other error, such as a rejected request or a missing model.
	PurposeFailureOther PurposeFailureKind = "other"
)

// Valid reports whether k is a supported failure kind.
func (k PurposeFailureKind) Valid() bool {
	switch k {
	case PurposeFailureTimeout, PurposeFailureTruncated, PurposeFailureRateLimit, PurposeFailureAuth,
		PurposeFailureUpstream, PurposeFailureOther:
		return true
	default:
		return false
	}
}

// PurposeFallbackBinding names one explicitly configured direct-API fallback provider/model for a background purpose.
type PurposeFallbackBinding struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// PurposeModelHealth is the read-only health snapshot of one (purpose, provider, model) circuit breaker.
type PurposeModelHealth struct {
	Purpose        string              `json:"purpose"`
	Provider       string              `json:"provider"`
	Model          string              `json:"model,omitempty"`
	State          PurposeCircuitState `json:"state"`
	WindowCalls    int                 `json:"window_calls"`
	WindowFailures int                 `json:"window_failures"`
	FailureRate    float64             `json:"failure_rate"`
	TotalCalls     int64               `json:"total_calls"`
	TotalFailures  int64               `json:"total_failures"`
	TripCount      int                 `json:"trip_count,omitempty"`
	FallbackRoutes int64               `json:"fallback_routes,omitempty"`
	ActiveFallback string              `json:"active_fallback,omitempty"`
	LastFailure    string              `json:"last_failure,omitempty"`
	// LastFailureKind is what LastFailure ran into; empty with no failure and from a hub before #20353.
	LastFailureKind PurposeFailureKind `json:"last_failure_kind,omitempty"`
	OpenedAt        time.Time          `json:"opened_at,omitzero"`
	OpenUntil       time.Time          `json:"open_until,omitzero"`
	RecoveredAt     time.Time          `json:"recovered_at,omitzero"`
}

// PurposeHealthAlert is a deduplicated operational alert emitted when a background purpose trips or stays degraded.
type PurposeHealthAlert struct {
	Purpose        string              `json:"purpose"`
	Provider       string              `json:"provider"`
	Model          string              `json:"model,omitempty"`
	State          PurposeCircuitState `json:"state"`
	WindowCalls    int                 `json:"window_calls"`
	WindowFailures int                 `json:"window_failures"`
	FailureRate    float64             `json:"failure_rate"`
	Fallback       string              `json:"fallback,omitempty"`
	LastFailure    string              `json:"last_failure,omitempty"`
	At             time.Time           `json:"at"`
	Suppressed     int                 `json:"suppressed,omitempty"`
}

// PurposeHealthResponse is the named response payload for GET /api/v1/model-config/health.
type PurposeHealthResponse struct {
	Records   []PurposeModelHealth                `json:"records"`
	Alerts    []PurposeHealthAlert                `json:"alerts"`
	Fallbacks map[string][]PurposeFallbackBinding `json:"fallbacks"`
}

// PurposeFallbacksRequest is the named request payload for PUT /api/v1/model-config/purpose-fallbacks.
type PurposeFallbacksRequest struct {
	Fallbacks map[string][]PurposeFallbackBinding `json:"fallbacks"`
}

// PurposeFallbacksResponse is the named response payload for PUT /api/v1/model-config/purpose-fallbacks.
type PurposeFallbacksResponse struct {
	Fallbacks map[string][]PurposeFallbackBinding `json:"fallbacks"`
}
