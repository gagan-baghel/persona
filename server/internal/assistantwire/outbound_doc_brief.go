package assistantwire

// RouteOutboundDocBrief prepares an optional read-only Decision Brief above an
// authoritative document body while keeping the raw body byte-identical when
// disabled, shadowed, ineligible, or rejected.
const RouteOutboundDocBrief = "POST /api/v1/assistant/outbound/doc-brief"

func init() { Routes = append(Routes, RouteOutboundDocBrief) }
