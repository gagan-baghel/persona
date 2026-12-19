export type AttentionSourceState = "available" | "partial" | "unavailable";

export interface AttentionMetrics {
  generated_at: string;
  window_7d: AttentionWindow;
  window_30d: AttentionWindow;
}

export interface AttentionWindow {
  days: number;
  since: string;
  until: string;
  sources: AttentionSources;
  interruptions: AttentionInterruptions;
  confirmations: AttentionConfirmations;
  todos: AttentionTodos;
  queue: AttentionQueue;
  guardrails: AttentionGuardrails;
}

export interface AttentionSources {
  interruptions?: AttentionSourceState;
  confirmations?: AttentionSourceState;
  todos?: AttentionSourceState;
  decisions?: AttentionSourceState;
  acceptance?: AttentionSourceState;
  reopens?: AttentionSourceState;
  reconcile?: AttentionSourceState;
}

export interface AttentionInterruptions {
  total: number;
  held: number;
  silenced: number;
  by_reason?: { reason: string; count: number }[];
  daily?: { date: string; total: number; held: number; silenced: number }[];
  covered_since?: string;
}

export interface AttentionConfirmations {
  auto_authorized: number;
  user_notified: number;
}

export interface AttentionTodos {
  total_closed: number;
  owner_closed: number;
  auto_closed: number;
  review_closed: number;
  other_closed: number;
}

export interface AttentionQueue {
  decision_pending: number;
  acceptance_pending: number;
  expired_decision_pending?: number;
  age_buckets?: { key: string; decision: number; acceptance: number; total: number }[];
  response_samples: number;
  median_response_seconds?: number;
  decision_response_samples: number;
  median_decision_response_seconds?: number;
  acceptance_response_samples: number;
  median_acceptance_response_seconds?: number;
}

export interface AttentionGuardrails {
  auto_close: {
    available: boolean;
    closed: number;
    reopened: number;
    reopen_rate?: number;
  };
  reconcile: {
    available: boolean;
    proposed: number;
    confirmed: number;
    dismissed: number;
    pending: number;
    dismissal_rate?: number;
  };
}
