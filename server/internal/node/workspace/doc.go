// Package workspace converges the node's first workspace domain (tracking issue #33387,
// Wave 8 P1 W8-1a, Plan X+ docs/architecture/control-plane-evolution.md section 3):
// the file, Git and disk-workspace pure logic and read-only projections that used to
// live in the node root and in the flat node/githunk, node/toolpath and node/diskmap
// micro-packages.
//
// The package keeps three cohesive clusters under one bounded context:
//
//   - git hunks: fail-closed unified-diff parsing, validation and hunk apply for
//     git.stage / unstage / discard (githunk_patch.go);
//   - PATH composition: de-duplicated PATH ordering, version-manager shims and
//     hub-configured extra directories (toolpath.go);
//   - disk usage map: the bounded filesystem walk, cache, plist/app overview and
//     trash/offload protection rules for machine.storage.usage (diskmap*.go).
//
// It holds no *Node state: the node root keeps the RPC entry points, the Node-coupled
// wiring and the mutable caches, and calls these pure pieces through the exported API.
//
//persona:layer library
package workspace
