package prompts

import (
	_ "embed"
	"strings"
)

// memoryDreamEvidence is embedded here so the opt-in experiment does not change the shared prompt inventory.
//
//go:embed memory_dream_evidence.md
var memoryDreamEvidence string

// RenderMemoryDreamEvidence asks for preference changes tied to verbatim owner-message evidence.
func RenderMemoryDreamEvidence() string { return strings.TrimSuffix(memoryDreamEvidence, "\n") }
