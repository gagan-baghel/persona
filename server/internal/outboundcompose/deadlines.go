package outboundcompose

import "time"

// Async decoupled deadlines shared by the adapter's bound deadline helper
// (Invariant I5: 0 online retries, realistic IM/Inbox budgets). The document
// route uses the longer DefaultDocBriefDeadline in doc_brief_result.go.
const (
	DefaultIMDeadline    = 8 * time.Second
	MaxIMDeadline        = 10 * time.Second
	DefaultInboxDeadline = 30 * time.Second
)
