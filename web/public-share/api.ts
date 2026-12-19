import type { Execution, PublicShareMessage, PublicSharePage, ShareOpenAt } from "./types";

export const PUBLIC_PAGE_LIMIT = 30;

export type PublicReadQuery =
  | { mode: "initial"; limit?: number }
  | { mode: "start"; limit?: number }
  | { mode: "latest"; limit?: number }
  | { mode: "before"; cursor: string; limit?: number }
  | { mode: "after"; cursor: string; limit?: number }
  | { mode: "around"; messageId: string; limit?: number }
  | { mode: "cursor"; cursor: string; limit?: number };

export class PublicReadError extends Error {
  constructor(readonly status: number, readonly code: string, readonly retryAfter = 0) {
    super("public_read_failed");
  }
}

export function retryAfter(value: string | null, now = Date.now()): number {
  if (!value) return 0;
  const seconds = /^\d+$/.test(value) ? Number(value) * 1000 : Date.parse(value) - now;
  return Number.isFinite(seconds) ? Math.max(0, seconds) : 0;
}

const record = (x: unknown): Record<string, unknown> => {
  if (!x || typeof x !== "object" || Array.isArray(x)) throw new PublicReadError(0, "invalid_response");
  return x as Record<string, unknown>;
};

const text = (x: unknown, max = 32768): string => {
  if (typeof x !== "string" || new TextEncoder().encode(x).length > max) throw new PublicReadError(0, "invalid_response");
  return x;
};

const optionalText = (x: unknown, max: number): string | undefined => {
  if (x === undefined || x === null) return undefined;
  const value = text(x, max).trim();
  return value || undefined;
};

const optionalCursor = (x: unknown): string | null => {
  if (x === undefined || x === null) return null;
  const value = text(x, 256);
  return value || null;
};

const optionalBool = (x: unknown, fallback: boolean): boolean => {
  if (x === undefined || x === null) return fallback;
  if (typeof x !== "boolean") throw new PublicReadError(0, "invalid_response");
  return x;
};

const optionalDate = (x: unknown): string | undefined => {
  if (x === undefined || x === null) return undefined;
  const value = text(x, 64);
  if (!Number.isFinite(Date.parse(value))) throw new PublicReadError(0, "invalid_response");
  return value;
};

const optionalOpenAt = (x: unknown): ShareOpenAt => {
  if (x === undefined || x === null) return "start";
  if (x === "start" || x === "latest") return x;
  throw new PublicReadError(0, "invalid_response");
};

const integer = (x: unknown, min = 1): number => {
  if (!Number.isSafeInteger(x) || Number(x) < min) throw new PublicReadError(0, "invalid_response");
  return Number(x);
};

function execution(input: unknown): Execution {
  const e = record(input);
  if (e.kind === "text") return { kind: "text", text: text(e.text) };
  if (e.kind === "agent") return { kind: "agent", tool_id: text(e.tool_id, 256), text: text(e.text) };
  if (e.kind === "tool") {
    // Older snapshots and producers built before ShareExecution's custom JSON
    // marshaler omit the field (the DTO tag is omitempty); the current server
    // always sends a results array. Absence or null means "not finished", not a
    // malformed page: normalize to an empty list so the call still renders.
    const rawResults = e.results === undefined || e.results === null ? [] : e.results;
    if (!Array.isArray(rawResults) || rawResults.length > 100) throw new PublicReadError(0, "invalid_response");
    return {
      kind: "tool",
      tool_id: text(e.tool_id, 256),
      name: text(e.name, 256),
      arguments: text(e.arguments),
      results: rawResults.map((r) => ({ text: text(record(r).text) })),
    };
  }
  throw new PublicReadError(0, "invalid_response");
}

export function publicPage(input: unknown): PublicSharePage {
  const p = record(input);
  if (
    !Array.isArray(p.messages) ||
    p.messages.length > 100 ||
    !["frozen", "live", "paused"].includes(String(p.publication_status))
  ) {
    throw new PublicReadError(0, "invalid_response");
  }
  const expires = optionalDate(p.expires_at);
  const created = optionalDate(p.created_at);
  const title = optionalText(p.title, 1024);
  const agent = optionalText(p.agent, 128);
  const agentLabel = optionalText(p.agent_label, 256);
  const targetKindRaw = optionalText(p.target_kind, 16);
  // Only the two closed values are accepted; an unknown/absent value stays undefined so
  // speakerLabel fails safe to the generic Agent word on older hubs.
  const targetKind: "assistant" | "agent" | undefined = targetKindRaw === "assistant" || targetKindRaw === "agent" ? targetKindRaw : undefined;
  const model = optionalText(p.model, 256);
  const totalMessages = p.total_messages === undefined || p.total_messages === null ? undefined : integer(p.total_messages, 0);
  const openAt = optionalOpenAt(p.open_at);
  const nextCursor = p.next_cursor === null || p.next_cursor === undefined ? null : text(p.next_cursor, 256);
  const beforeCursor = optionalCursor(p.before_cursor);
  const afterCursor = optionalCursor(p.after_cursor);
  const hasOlder = optionalBool(p.has_older, beforeCursor !== null);
  const hasNewer = optionalBool(p.has_newer, afterCursor !== null || nextCursor !== null);

  const seen = new Set<string>();
  const messages: PublicShareMessage[] = p.messages.map((item) => {
    const m = record(item);
    const id = text(m.message_id, 256);
    if (!id || seen.has(id) || (m.role !== "user" && m.role !== "assistant")) {
      throw new PublicReadError(0, "invalid_response");
    }
    seen.add(id);
    if (m.execution !== undefined && (!Array.isArray(m.execution) || m.execution.length > 1000)) {
      throw new PublicReadError(0, "invalid_response");
    }
    return {
      message_id: id,
      role: m.role,
      text: text(m.text),
      ...(Array.isArray(m.execution) ? { execution: m.execution.map(execution) } : {}),
    };
  });

  return {
    revision: integer(p.revision),
    content_version: integer(p.content_version),
    ...(expires ? { expires_at: expires } : {}),
    ...(created ? { created_at: created } : {}),
    ...(title ? { title } : {}),
    ...(agent ? { agent } : {}),
    ...(agentLabel ? { agent_label: agentLabel } : {}),
    ...(targetKind ? { target_kind: targetKind } : {}),
    ...(model ? { model } : {}),
    ...(totalMessages !== undefined ? { total_messages: totalMessages } : {}),
    open_at: openAt,
    publication_status: p.publication_status as PublicSharePage["publication_status"],
    poll_after_seconds: integer(p.poll_after_seconds),
    messages,
    next_cursor: nextCursor,
    before_cursor: beforeCursor,
    after_cursor: afterCursor,
    has_older: hasOlder,
    has_newer: hasNewer,
  };
}

export function buildPublicQuery(query?: PublicReadQuery | string): URLSearchParams {
  if (typeof query === "string") {
    return new URLSearchParams({ limit: "100", cursor: query });
  }
  const q: PublicReadQuery = query ?? { mode: "initial" };
  const limit = String(q.limit ?? (q.mode === "cursor" ? 100 : PUBLIC_PAGE_LIMIT));
  switch (q.mode) {
    case "initial":
      return new URLSearchParams({ from: "default", limit });
    case "start":
      return new URLSearchParams({ from: "start", limit });
    case "latest":
      return new URLSearchParams({ from: "latest", limit });
    case "before":
      return new URLSearchParams({ before: q.cursor, limit });
    case "after":
      return new URLSearchParams({ after: q.cursor, limit });
    case "around":
      return new URLSearchParams({ around: q.messageId, limit });
    case "cursor":
      return new URLSearchParams({ cursor: q.cursor, limit });
  }
}

export async function readPublic(
  token: string,
  query: PublicReadQuery | string | undefined,
  signal: AbortSignal,
): Promise<PublicSharePage> {
  const params = buildPublicQuery(query);
  const res = await fetch(`/api/public/agent-shares/${token}?${params}`, {
    credentials: "omit",
    cache: "no-store",
    redirect: "error",
    referrerPolicy: "no-referrer",
    signal,
    headers: { Accept: "application/json" },
  });
  if (!res.ok) {
    // Do not read or retain arbitrary error bodies or URLs, even for malformed capabilities.
    await res.body?.cancel().catch(() => {});
    throw new PublicReadError(
      res.status,
      res.status === 409 ? "share_changed" : "unavailable",
      retryAfter(res.headers.get("Retry-After")),
    );
  }
  if (!res.headers.get("Content-Type")?.includes("application/json")) throw new PublicReadError(0, "invalid_response");
  const reader = res.body?.getReader();
  if (!reader) throw new PublicReadError(0, "invalid_response");
  const parts: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.length;
      if (size > 512 * 1024) throw new PublicReadError(0, "response_limit");
      parts.push(value);
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
  const bytes = new Uint8Array(size);
  let at = 0;
  for (const part of parts) {
    bytes.set(part, at);
    at += part.length;
  }
  try {
    return publicPage(JSON.parse(new TextDecoder().decode(bytes)));
  } catch (e) {
    if (e instanceof PublicReadError) throw e;
    throw new PublicReadError(0, "invalid_response");
  }
}
