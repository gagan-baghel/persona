// Package codereview owns the unified independent code-review helpers shared by #1808 explicit session reviews
// and #2173 automated task reviews: reviewer target resolution and read-only validation, diff rendering and
// deterministic diff digesting, cross-path Singleflight deduplication, server-side execution budgets and rework
// caps, direction-level policy evaluation, anti-self-skip guards, and cross-client card/observability formatting.
//
//persona:layer application
package codereview
