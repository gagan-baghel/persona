// Package collabwire holds the generated wire and domain contract types for multi-agent group collaboration in the
// Messages tab (collab source) and the independent hierarchical organization / OKR graph (#18605), generated from
// schema/wire/collab.schema.json along with pure contract defaults and request shapes, plus the hand-written review
// panel contract (review_panel.go, collab Phase 2).
//
// The organization / OKR types (OrgNode and OrgNodeKind's organization, department, direction, team and position,
// ReportingEdge, Objective, KeyResult, GroupOrgLink and their requests) are EXPERIMENTAL and FROZEN: their wire shapes
// stay as generated for compatibility, but no new fields or kinds are added and default work dispatch does not consume
// them (server/internal/collab/org_freeze_test.go).
//
//persona:layer contract
package collabwire
