// Package overviewdigest owns the server-owned, deterministic overview digest (PR-D2): hard-signal scoring with
// stable reason codes, an explainable priority Top-N, and theme clusters on a switchable axis (category, direction,
// project). It is a read-only application component: it never imports the assistant root, reads no database itself
// and performs no writes. The assistant root maps its board projection buckets, category catalog/assignments,
// lifecycle columns and schedulebackoff state into assistantwire.OverviewDigestInput and wires Handler to the
// GET /api/v1/assistant/overview-digest route. Web, iOS, Android and the Feishu summary share this one口径.
//
// The JSON shapes are the contract types in internal/assistantwire (aliased here as Digest, PriorityItem,
// Cluster and Reason). Register also installs the sibling manager-owned attentionmetrics read through
// the same root routing seam, without importing the assistant root.
//
//persona:layer application
package overviewdigest
