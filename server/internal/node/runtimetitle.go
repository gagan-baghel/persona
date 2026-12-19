package node

import (
	"github.com/nwverse/persona/server/internal/agentexec/runtimereg"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Paseo title derivation and title-provenance rules live in
// agentexec/runtimereg/title.go. These wrappers keep the node call sites and
// white-box tests on the root names.

// paseoTitleMax is the most UTF-16 code units of a title Paseo derives from a prompt.
const paseoTitleMax = runtimereg.PaseoTitleMax

func runtimePromptTitle(title, cwd string, m quickMeta) bool {
	return runtimereg.PromptTitle(title, cwd, m.first)
}

func paseoPromptTitle(prompt string) string {
	return runtimereg.PaseoPromptTitle(prompt)
}

func jsSpace(r rune) bool { return runtimereg.JSSpace(r) }

func runtimeTitleSource(s *proto.Session, m quickMeta) {
	runtimereg.TitleSource(s, m.first)
}
