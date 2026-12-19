import type { Execution, PublicMessage, PublicPage as BasePublicPage, ShareOpenAt } from "../src/sharing/types";

export type { Execution, ShareOpenAt };
export type PublicShareMessage = PublicMessage;

export interface PublicSharePage extends Omit<BasePublicPage, "expires_at" | "messages"> {
  messages: PublicShareMessage[];
  /** Optional expiry timestamp; omitted or empty when a share has no expiry. */
  expires_at?: string;
  /** Display title stored on the share record. */
  title?: string;
  /** Agent/runtime identifier (e.g. "claude", "codex"). */
  agent?: string;
  /** Human-readable agent/runtime display label. */
  agent_label?: string;
  /** Authoritative share kind. Absent only from hubs older than the kind field; the viewer then fails safe to Agent. */
  target_kind?: "assistant" | "agent";
  /** Optional model name captured on the share record. */
  model?: string;
  /** Share creation timestamp. */
  created_at?: string;
  /** Total messages in the share across all pages. */
  total_messages?: number;
  /** Configured opening position for this share ("start" or "latest"). */
  open_at: ShareOpenAt;
  /** Opaque cursor to load older messages strictly before this window. */
  before_cursor: string | null;
  /** Opaque cursor to load newer messages strictly after this window. */
  after_cursor: string | null;
  /** Whether older messages exist before the loaded window. */
  has_older: boolean;
  /** Whether newer messages exist after the loaded window. */
  has_newer: boolean;
}
