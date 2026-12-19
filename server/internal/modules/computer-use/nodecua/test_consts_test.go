package nodecua

// Synthetic values shared by the Cua driver fill tests. They mirror the constants the node root's secret-stage tests
// use; the fill harness stages them through the injected FillTaker rather than the root secret stage.
const (
	fillTestPassword = "synthetic-password-7c41e2a9"
	// RFC 6238's SHA-1 secret ("12345678901234567890"), as 1Password keeps a one-time password field.
	fillTestOTP = "otpauth://totp/Example:me@example.com?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Example"
)
