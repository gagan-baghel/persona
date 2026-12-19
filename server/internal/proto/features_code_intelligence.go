package proto

// FeatureCodeIntelligence advertises the file viewer's code intelligence: GET /api/v1/machines/{mid}/code-intel/status,
// POST …/definition, …/implementation, …/references, …/hover and …/symbols, and the code_intelligence_changed event
// (docs/extensions/extensions.md "Code intelligence for the file viewer"). A client that sees it asks status for the
// computer whose file it shows, and offers the questions only when available is true.
const FeatureCodeIntelligence = "code_intelligence"

func init() { Features = append(Features, FeatureCodeIntelligence) }
