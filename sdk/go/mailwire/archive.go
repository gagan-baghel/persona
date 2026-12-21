package mailwire

// ArchivePage is the in-process result for a single folder. A first-page
// error leaves its checkpoint unchanged. A gap error allows partial progress.
type ArchivePage struct {
	Messages         []ArchiveMessage
	More             bool
	FirstErr, GapErr error
}

// ArchiveMessage carries the receipt to publish with this summary.
type ArchiveMessage struct {
	Summary MailSummary
	Receipt string
}
