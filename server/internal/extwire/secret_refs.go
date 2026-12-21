package extwire

// SecretReferenceView is what a settings field can show about a reference. It never carries the resolved value.
type SecretReferenceView struct {
	Provider     string `json:"provider"`
	ProviderName string `json:"provider_name"`
	Reference    string `json:"reference"`
	Title        string `json:"title"` // The reference itself if the provider cannot describe it.
}

// LauncherReference names a use of a reference for the provider's details.
type LauncherReference struct {
	Launcher, LauncherName string
	Machine                string // Empty for the launcher's own key.
	Reference              string
}

// SecretResolutionReason classifies a provider failure separately from its original protocol code.
type SecretResolutionReason string

const (
	SecretRevoked     SecretResolutionReason = "revoked"
	SecretUnavailable SecretResolutionReason = "unavailable"
	SecretUnknown     SecretResolutionReason = "unknown"
)
