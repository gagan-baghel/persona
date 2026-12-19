// Wire types for GET /api/v1/assistant/overview-digest (server/internal/assistantwire/overview_digest.go).
// The JSON is snake_case and every field is optional on the wire (omitempty rolling compatibility); the client
// treats missing arrays as empty.

export type DigestAxis = "category" | "direction" | "project";

export const DIGEST_AXES: readonly DigestAxis[] = ["category", "direction", "project"];

export interface DigestReason {
  code: string;
  params?: Record<string, unknown>;
}

export interface DigestDeepLink {
  todo_id?: string;
  task_id?: string;
  session_id?: string;
  conversation_id?: string;
}

export interface DigestPriorityItem {
  id: string;
  kind?: string;
  wait_kind?: "decision" | "acceptance" | (string & {});
  title?: string;
  cluster_key?: string;
  cluster_label?: string;
  score: number;
  reasons?: DigestReason[];
  age_seconds?: number;
  waiting_seconds?: number;
  observed_at?: string;
  board_bucket?: string;
  lifecycle_state?: string;
  priority?: string;
  blocked_children?: number;
  due_at?: string;
  deep_link?: DigestDeepLink;
}

export interface DigestCluster {
  key: string;
  label?: string;
  axis?: string;
  total: number;
  open?: number;
  score?: number;
  needs_you?: number;
  buckets?: Record<string, number>;
  lifecycle?: Record<string, number>;
  age_buckets?: Record<string, number>;
  top_item_ids?: string[];
}

export interface DigestTotals {
  items?: number;
  open?: number;
  waiting_on_owner?: number;
  acceptance_pending?: number;
  top_n?: number;
  clusters?: number;
}

export interface OverviewDigest {
  generated_at?: string;
  axis?: string;
  top_n?: DigestPriorityItem[];
  clusters?: DigestCluster[];
  totals?: DigestTotals;
}

export const emptyDigest = (): OverviewDigest => ({ top_n: [], clusters: [] });

export const topNOf = (d: OverviewDigest | null | undefined): DigestPriorityItem[] => d?.top_n ?? [];
export const clustersOf = (d: OverviewDigest | null | undefined): DigestCluster[] => d?.clusters ?? [];
