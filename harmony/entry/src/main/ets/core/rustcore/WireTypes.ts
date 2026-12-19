/* Pure ArkTS-strict wire type declarations matching ./Wire.ts (`persona-core-typegen`). */

export type Action =
  | { readonly kind: "open_chat"; readonly chat: string; readonly snapshot: ChatSnapshot }
  | { readonly kind: "close_chat"; readonly chat: string }
  | { readonly kind: "chat"; readonly chat: string; readonly event: ChatEvent }
  | { readonly kind: "wire_payload"; readonly chat: string; readonly payload: Payload }
  | { readonly kind: "continue_fill"; readonly chat: string }
  | { readonly kind: "hub_changed"; readonly chat: string }
  | { readonly kind: "ack"; readonly chat: string; readonly seq: number };

export type ChatEvent =
  | { readonly kind: "latest"; readonly batch: WireBatch }
  | { readonly kind: "pushed"; readonly batch: WireBatch }
  | { readonly kind: "after"; readonly batch: WireBatch }
  | { readonly kind: "reloaded"; readonly items_json: string; readonly history: string | null; readonly to_seq: number | null; readonly committed_to_seq: number | null; readonly has_more: boolean }
  | { readonly kind: "older"; readonly items_json: string; readonly has_more: boolean }
  | { readonly kind: "range"; readonly fold_id: string | null; readonly items_json: string; readonly more: boolean }
  | { readonly kind: "reconnected" }
  | { readonly kind: "load_older" }
  | { readonly kind: "open_fold"; readonly fold_id: string }
  | { readonly kind: "fill_failed" }
  | { readonly kind: "older_failed" }
  | { readonly kind: "range_failed"; readonly fold_id: string | null };

export interface ChatPatch {
  readonly version: number;
  readonly covered: number;
  readonly history: string | null;
  readonly has_more: boolean | null;
  readonly loaded_once: boolean;
  readonly verified: boolean;
  readonly acked: number | null;
  readonly ops: ListOp[];
}

export interface ChatSnapshot {
  readonly items_json: string;
  readonly history: string | null;
  readonly covered: number;
  readonly has_more: boolean | null;
  readonly loaded_once: boolean;
}

export interface Config {
}

export type Effect =
  | { readonly kind: "fetch"; readonly chat: string; readonly request: Request }
  | { readonly kind: "rejected"; readonly reason: string };

export type ListOp =
  | { readonly kind: "remove"; readonly index: number }
  | { readonly kind: "insert"; readonly index: number; readonly id: string; readonly json: string }
  | { readonly kind: "update"; readonly index: number; readonly id: string; readonly json: string };

export type Payload =
  | { readonly kind: "latest"; readonly body: string }
  | { readonly kind: "newer"; readonly body: string }
  | { readonly kind: "reloaded"; readonly body: string }
  | { readonly kind: "older"; readonly body: string }
  | { readonly kind: "range"; readonly fold_id: string | null; readonly body: string }
  | { readonly kind: "frame"; readonly body: string };

export type Request =
  | { readonly kind: "fetch_after"; readonly after_seq: number }
  | { readonly kind: "fetch_latest"; readonly fold_work: boolean }
  | { readonly kind: "subscribe"; readonly since_seq: number | null; readonly fold_work: boolean }
  | { readonly kind: "fetch_older"; readonly before_seq: number; readonly fold_work: boolean }
  | { readonly kind: "fetch_range"; readonly fold_id: string | null; readonly from_seq: number; readonly through_seq: number };

export interface WireBatch {
  readonly items_json: string;
  readonly history: string | null;
  readonly from_seq: number | null;
  readonly to_seq: number | null;
  readonly committed_to_seq: number | null;
  readonly backlog: boolean;
  readonly has_more: boolean | null;
  readonly more_after: boolean;
}
