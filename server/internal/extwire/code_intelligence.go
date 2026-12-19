package extwire

// CodeIntelligenceEventType names the events of the code_intelligence extension point (docs/extensions/extensions.md
// "Code intelligence for the file viewer").
type CodeIntelligenceEventType string

// EventCodeIntelligenceChanged tells the apps to read GET /api/v1/machines/{mid}/code-intel/status again: a provider
// came or went, was switched on or off, or the computers it runs on changed.
const EventCodeIntelligenceChanged CodeIntelligenceEventType = "code_intelligence_changed"

// CodeIntelligenceChanged is the code_intelligence_changed event the manager broadcasts; on the wire
// {"type":"code_intelligence_changed"}.
type CodeIntelligenceChanged struct {
	Type CodeIntelligenceEventType `json:"type"`
}
