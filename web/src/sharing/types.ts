// Frozen sharing HTTP DTOs. These types deliberately have no authenticated application dependencies.
export type ShareTargetKind = "agent" | "assistant";
export type ShareOpenAt = "start" | "latest";
export type Selection = { mode: "all" } | { mode: "from"; from_message_id: string } | { mode: "individual"; message_ids: string[] };
export type Execution = { kind: "text"; text: string } | { kind: "tool"; tool_id: string; name: string; arguments: string; /** Absent or empty for a tool call that has no result yet (still running, interrupted, or result never arrived). */ results?: { text: string }[] } | { kind: "agent"; tool_id: string; text: string };
export interface PublicMessage {
  message_id: string;
  role: "user" | "assistant";
  text: string;
  execution?: Execution[];
}
export interface ShareMetadata {
  share_id: string; revision: number; content_version: number;
  selection: { mode: Selection["mode"]; count: number };
  include_future: boolean; show_tools: boolean; open_at?: ShareOpenAt;
  created_at: string; updated_at: string; expires_at: string;
  status: "active" | "revoked" | "expired";
  publication_status: "frozen" | "live" | "paused"; pause_reason: string | null;
  public_url?: string;
}
export interface Catalog {
  can_share: boolean; reason: string | null; can_include_future: boolean;
  can_claim?: boolean;
  claim_kind?: "candidate" | "single_owner";
  snapshot_id?: string; snapshot_version?: string; expires_at?: string; complete?: boolean;
  total_messages?: number; omitted_messages?: number; omissions?: string[];
  omission_counts?: Record<string, number>;
  first_message_at?: string | null;
  last_message_at?: string | null;
  recent_messages?: PublicMessage[];
  /** Frozen assistant display name for an assistant-conversation share (e.g. "Persona"); absent for Agent shares. */
  agent_label?: string;
  automated_summary_warning?: boolean;
  requires_insecure_transport_ack?: boolean;
  transport_warning?: string | null;
  messages: (PublicMessage & { selectable: boolean })[]; next_cursor?: string | null;
}
export interface OwnershipClaimResult {
  owner_subject: string; owner_revision: number; incarnation: string; audit_id: string;
}
export interface CreatePolicy {
  snapshot_id: string; snapshot_version: string; selection: Selection;
  include_future: boolean; show_tools: boolean; open_at?: ShareOpenAt; expires_in_days: 1 | 3 | 7 | 30;
}
export interface Acknowledgement { sensitive_content?: true; policy_version?: number; preview_id?: string; insecure_transport?: true }
export interface UpdatePolicy {
  expected_revision: number; expected_content_version?: number;
  snapshot_id?: string; snapshot_version?: string; selection?: Selection;
  remove_message_ids?: string[]; include_future?: boolean; show_tools?: boolean; open_at?: ShareOpenAt; expires_at?: string;
}
export interface Preview {
  preview_id: string; expires_at: string; policy_version: number;
  can_create?: boolean; reason?: string | null;
  selected_count: number; omitted_count: number;
  omissions?: string[]; omission_counts?: Record<string, number>;
  automated_summary_warning?: boolean;
  /** Frozen assistant display name for an assistant-conversation preview. */
  agent_label?: string;
  messages: PublicMessage[]; next_cursor: string | null;
  requires_insecure_transport_ack?: boolean;
  /** The hub's localized HTTP transport warning; null or absent for HTTPS origins. */
  transport_warning?: string | null;
}
export interface MessagePage { revision: number; content_version: number; messages: PublicMessage[]; next_cursor: string | null; /** Frozen assistant display name on an assistant share's sealed message page. */ agent_label?: string }
export interface PublicPage extends MessagePage {
  expires_at: string; publication_status: ShareMetadata["publication_status"]; poll_after_seconds: number;
}
/** GET/PUT /api/v1/sharing/site: the address conversation share links open at. `reason` says why `can_edit` is false. */
export interface SharingSite {
  origin: string;
  default_origin?: string;
  source: "config" | "settings" | "default" | "";
  ready: boolean;
  http: boolean;
  private_network?: boolean;
  can_edit: boolean;
  reason?: "config" | "private_network" | "member_hub" | "needs_admin" | "unavailable" | "";
}
