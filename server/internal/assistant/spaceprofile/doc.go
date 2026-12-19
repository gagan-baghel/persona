// Package spaceprofile models space defaults and workspace boundaries.
// The legacy supervisor override is validated only for compatibility.
// Active assignments live in the supervisor directory.
//
// The profile determines
//   - each space's default list scope (own space by default, while supporting explicit main, named-space, or
//     cross-space listing), and
//   - its permitted agent working-directory root (defaulting to "<space dir>/work/"), unifying agent directory checks
//     so the space directory itself stays reserved for assistant conversations while subagents may run under the
//     space's workdir root.
//
//persona:layer core
package spaceprofile
