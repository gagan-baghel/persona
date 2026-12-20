package artifactrules

import "github.com/nwverse/persona/server/internal/assistantwire"

// SourceKindOf resolves the artifact source kind from a stored raw value and the legacy auto-conversion marker.
// A valid stored kind wins; otherwise the legacy marker maps to assistant tooling, and the default is owner upload.
func SourceKindOf(raw, autoConv string) assistantwire.ArtifactSourceKind {
	k := assistantwire.ArtifactSourceKind(raw)
	if k.Valid() {
		return k
	}
	if autoConv != "" {
		return assistantwire.ArtifactSourceAssistantTool
	}
	return assistantwire.ArtifactSourceOwnerUpload
}

// DefaultSourceKind fills an empty source kind with the assistant-tool default.
func DefaultSourceKind(k assistantwire.ArtifactSourceKind) assistantwire.ArtifactSourceKind {
	if k == "" {
		return assistantwire.ArtifactSourceAssistantTool
	}
	return k
}
