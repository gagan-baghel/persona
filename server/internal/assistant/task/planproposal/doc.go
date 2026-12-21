// Package planproposal serves scoped, fail-closed task-plan proposals on existing eligible to-dos (#23074).
//
// Extensions granted the named-only tasks.plan scope submit idempotent proposals through POST /api/v1/todos/{id}/plans
// and inspect their own proposed plans through GET /api/v1/todos/{id}/plans/{plan_id}. Proposals always enter Persona
// Core's unified TaskPlan / launch.Resolve / dispatch_guard / dispatch_policy / privacy pipeline and open an unstarted
// plan card for explicit owner approval; they never auto-start Agents and grant no supervision or task_review authority.
//
//persona:layer application
package planproposal
