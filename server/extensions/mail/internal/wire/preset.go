// Package wire describes provider settings shared by the Mail preset
// catalog and the account setup code.
//
//persona:layer contract
package wire

// Preset describes the well-known servers of a mail provider.
type Preset struct {
	Provider     string
	IMAPHost     string
	IMAPPort     int
	SMTPHost     string
	SMTPPort     int
	SMTPSecurity string
	// Guide identifies the steps for obtaining a provider-specific password.
	Guide CodeGuide
	// Site is the web mail whose settings make that code.
	Site string
}

// CodeGuide selects the instructions shown by the clients for this domain.
type CodeGuide int

const (
	GuideNone CodeGuide = iota
	GuideQQ
	GuideNetEase
	GuideGmail
	GuideICloud
)
