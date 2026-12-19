package wire

import "time"

// IMAPLimits combines session rotation, idle checks and paging budgets.
type IMAPLimits struct {
	MaxAge      time.Duration
	IdleTimeout time.Duration
	ProbeAfter  time.Duration
	ProbeWait   time.Duration
	Scan        LocalScan
	Fetch       PageFetch
}

// LocalScan bounds one page of a local header search.
type LocalScan struct {
	Batch  int // envelopes per FETCH: small, since one batch of old mail can take seconds (NetEase 163)
	Budget int // messages looked at per page
	// Time is how long a page may search, counted from the start of its IMAP work (SELECT and the server's own
	// search included), so the matches can still be fetched inside the operation timeout.
	Time time.Duration
}

// PageFetch bounds the summary fetch of one page.
type PageFetch struct {
	Batch   int           // summaries per FETCH
	Reserve time.Duration // no further batch once the operation has less than this left
}
