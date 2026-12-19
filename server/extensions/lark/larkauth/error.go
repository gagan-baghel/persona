package larkauth

// The host can persist diagnostics. Never quote a response body or arbitrary
// description, which can echo a credential submitted with the request.
func oauthDiagnostic(code string) string {
	switch code {
	case "invalid_grant", "invalid_scope", "invalid_client", "invalid_request",
		"unsupported_grant_type", "unauthorized_client", "access_denied", "expired_token":
		return code
	}
	return ""
}
