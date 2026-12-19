// Strict parser for budgeted system-event JSON summaries injected by the hub (#21993, server/internal/assistant/event_payload.go).
// Only exact protocol objects outside Markdown fenced code blocks are recognized; ordinary user JSON and fenced snippets stay verbatim.

export interface SystemEventSummary {
  title: string;
  source: string;
  status: string;
  excerpt: string;
  url?: string;
  eventId: string;
}

export type SystemEventTextPart =
  | { kind: "text"; text: string }
  | { kind: "summary"; summary: SystemEventSummary };

const ALLOWED_KEYS = new Set(["title", "source", "status", "excerpt", "url", "event_id", "expand_event"]);
const EXPAND_KEYS = new Set(["id", "offset"]);
const EVENT_ID_RE = /^event_[A-Za-z0-9_-]{6,64}$/;
const FENCE_OPEN_RE = /^ {0,3}(`{3,}|~{3,})/;
const UNTRUSTED_OPEN = "<persona-untrusted-inbox-event>";
const UNTRUSTED_CLOSE = "</persona-untrusted-inbox-event>";

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

/** Parses one complete budgeted system-event summary JSON object, or returns null if the shape does not match strictly. */
export function parseSystemEventSummary(raw: string): SystemEventSummary | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return null;
  if (!trimmed.includes('"event_id"') || !trimmed.includes('"expand_event"')) return null;

  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (!isPlainObject(parsed)) return null;

  for (const key of Object.keys(parsed)) {
    if (!ALLOWED_KEYS.has(key)) return null;
  }

  const { title, source, status, excerpt, url, event_id: eventId, expand_event: expandEvent } = parsed;
  if (
    typeof title !== "string" ||
    typeof source !== "string" ||
    typeof status !== "string" ||
    typeof excerpt !== "string" ||
    (url !== undefined && typeof url !== "string") ||
    typeof eventId !== "string" ||
    !EVENT_ID_RE.test(eventId) ||
    !isPlainObject(expandEvent)
  ) {
    return null;
  }

  for (const key of Object.keys(expandEvent)) {
    if (!EXPAND_KEYS.has(key)) return null;
  }
  if (expandEvent.id !== eventId) return null;
  if (expandEvent.offset !== undefined && (typeof expandEvent.offset !== "number" || !Number.isInteger(expandEvent.offset) || expandEvent.offset < 0)) {
    return null;
  }

  const cleanTitle = title.trim();
  const cleanSource = source.trim();
  const cleanStatus = status.trim();
  const cleanExcerpt = excerpt.trim();
  const cleanUrl = url?.trim();
  if (!cleanTitle && !cleanExcerpt && !cleanSource) return null;

  return {
    title: cleanTitle,
    source: cleanSource,
    status: cleanStatus,
    excerpt: cleanExcerpt,
    ...(cleanUrl ? { url: cleanUrl } : {}),
    eventId,
  };
}

function isFenceClose(line: string, marker: string): boolean {
  const trimmed = line.trim();
  return trimmed.length >= marker.length && trimmed.startsWith(marker) && [...trimmed].every((ch) => ch === marker[0]);
}

/** Splits text into prose segments and verified standalone system-event summaries while leaving fenced code blocks untouched. */
export function splitSystemEventSummaries(raw: string): SystemEventTextPart[] {
  if (!raw) return [];
  if (!raw.includes('"event_id"') || !raw.includes('"expand_event"')) {
    return [{ kind: "text", text: raw }];
  }

  const trimmed = raw.trim();
  if (!raw.includes("```") && !raw.includes("~~~")) {
    const whole = parseSystemEventSummary(trimmed);
    if (whole) return [{ kind: "summary", summary: whole }];
  }

  const lines = raw.split(/\r?\n/);
  const parts: SystemEventTextPart[] = [];
  let textLines: string[] = [];
  let fenceMarker: string | null = null;
  let foundSummary = false;

  const flushText = () => {
    const joined = textLines.join("\n").trim();
    if (joined) parts.push({ kind: "text", text: joined });
    textLines = [];
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (fenceMarker) {
      textLines.push(line);
      if (isFenceClose(line, fenceMarker)) fenceMarker = null;
      continue;
    }

    const open = FENCE_OPEN_RE.exec(line);
    if (open) {
      fenceMarker = open[1];
      textLines.push(line);
      continue;
    }

    const summary = parseSystemEventSummary(line);
    if (summary) {
      foundSummary = true;
      const wrappedByUntrusted =
        textLines.length > 0 &&
        textLines[textLines.length - 1].trim() === UNTRUSTED_OPEN &&
        i + 1 < lines.length &&
        lines[i + 1].trim() === UNTRUSTED_CLOSE;
      if (wrappedByUntrusted) {
        textLines.pop();
        i += 1;
      }
      flushText();
      parts.push({ kind: "summary", summary });
    } else {
      textLines.push(line);
    }
  }

  if (!foundSummary) return [{ kind: "text", text: raw }];
  flushText();
  return parts;
}

/** Fast check for whether a message contains at least one valid hub system-event summary outside code fences. */
export function hasSystemEventSummary(raw: string): boolean {
  if (!raw || !raw.includes('"event_id"') || !raw.includes('"expand_event"')) return false;
  return splitSystemEventSummaries(raw).some((part) => part.kind === "summary");
}
