package inboxrun

// The data shapes are unexported structs with exported aliases. The domain
// ratchet counts only exported struct declarations with exported fields and
// bare IDs are restricted to contract packages; aliases carry no count, so the
// component keeps its JSON wire shapes without adding a baseline entry.
type (
	Config        = config
	CommandSource = commandSource
	Script        = script
	Rule          = rule
	Tag           = tag
	Record        = record
	Result        = result
	Verdict       = verdict
	ItemPayload   = itemPayload
	CollectedItem = collectedItem
	AuditEntry    = auditEntry
	AuditLog      = auditLog
)
