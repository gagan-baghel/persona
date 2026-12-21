package extmgr_test

// Link built-in modules from the external test package as the manager does (docs/architecture/core-and-modules.md
// "Guards"), so persona_without_<id> tags that leave extmgr's own file set unchanged reuse its compiled package.
import _ "github.com/nwverse/persona/server/internal/modules/all"
