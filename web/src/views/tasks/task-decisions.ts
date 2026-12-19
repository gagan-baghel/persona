// Pure helpers for TaskDetailView recorded decisions (#19908 P4-18c):
// - Order-preserving grouping by normalized question (merges repeated titles such as multiple pitfalls)
// - Safe http(s) URL extraction & compact link labeling backed by safeWebURL
// - Progressive-disclosure threshold (default 3 visible groups, prioritizing outcome entries)

import { safeWebURL } from "../../lib/format";
import type { TaskDecisionRow } from "../../features/tasks";

/** Default number of decision groups visible before offering the expand toggle. */
export const DEFAULT_VISIBLE_DECISION_GROUPS = 3;

// Hub-generated outcome titles across locales (server/internal/i18n/locales/*/assistant-tasks.json).
const OUTCOME_QUESTIONS = new Set([
  "outcome",
  // i18n-ignore
  "做完的结论",
  // i18n-ignore
  "完了時の結論",
]);

export interface TaskDecisionGroup {
  /** Stable React key derived from normalized question (or row id when blank). */
  key: string;
  /** Display title (trimmed question from the first entry in this group). */
  question: string;
  /** Whether this group represents the task's outcome summary. */
  isOutcome: boolean;
  /** Latest created_at timestamp across entries in the group. */
  latestCreatedAt: string;
  /** Entries belonging to this group, preserving input order. */
  entries: TaskDecisionRow[];
}

export type DecisionTextSegment =
  | { kind: "text"; text: string }
  | { kind: "link"; href: string; label: string; raw: string };

export function isOutcomeDecisionQuestion(question: string): boolean {
  return OUTCOME_QUESTIONS.has(question.trim().toLowerCase());
}

function newerTimestamp(a: string, b: string): string {
  if (!a) return b;
  if (!b) return a;
  const ta = Date.parse(a);
  const tb = Date.parse(b);
  if (!Number.isNaN(ta) && !Number.isNaN(tb)) {
    return tb > ta ? b : a;
  }
  return b > a ? b : a;
}

/**
 * Groups recorded decisions by normalized `question.trim()` while preserving entry order.
 * Repeated titles (such as multiple pitfall notes) collapse into a single group with its
 * latest timestamp, and outcome groups are promoted to the top so they stay visible when folded.
 */
export function groupTaskDecisions(decisions: readonly TaskDecisionRow[]): TaskDecisionGroup[] {
  const byKey = new Map<string, TaskDecisionGroup>();
  const ordered: TaskDecisionGroup[] = [];

  for (const row of decisions) {
    const trimmed = row.question.trim();
    const key = trimmed ? trimmed : `__blank__:${row.id}`;
    const existing = byKey.get(key);
    if (existing) {
      existing.entries.push(row);
      existing.latestCreatedAt = newerTimestamp(existing.latestCreatedAt, row.created_at);
      continue;
    }
    const group: TaskDecisionGroup = {
      key,
      question: trimmed || row.question,
      isOutcome: isOutcomeDecisionQuestion(trimmed),
      latestCreatedAt: row.created_at,
      entries: [row],
    };
    byKey.set(key, group);
    ordered.push(group);
  }

  // Stable partition: keep outcome summary group(s) first so progressive disclosure never hides them.
  const outcomeGroups: TaskDecisionGroup[] = [];
  const otherGroups: TaskDecisionGroup[] = [];
  for (const group of ordered) {
    if (group.isOutcome) {
      outcomeGroups.push(group);
    } else {
      otherGroups.push(group);
    }
  }
  return [...outcomeGroups, ...otherGroups];
}

// Match http(s) candidates while stopping cleanly before whitespace, quotes, angle brackets,
// and CJK/Japanese/fullwidth punctuation commonly adjacent in multilingual prose.
const URL_CANDIDATE_RE = /https?:\/\/[^\s<>"'`\u3000-\u303f\u3040-\u30ff\u4e00-\u9fff\uff00-\uffef]+/gi;

function countChar(text: string, ch: string): number {
  let count = 0;
  for (let i = 0; i < text.length; i++) {
    if (text[i] === ch) count++;
  }
  return count;
}

function trimTrailingPunctuation(raw: string): string {
  let s = raw;
  while (s.length > 0) {
    const last = s[s.length - 1];
    if (/[.,;:!?]/.test(last)) {
      s = s.slice(0, -1);
      continue;
    }
    if (last === ")" && countChar(s, ")") > countChar(s, "(")) {
      s = s.slice(0, -1);
      continue;
    }
    if (last === "]" && countChar(s, "]") > countChar(s, "[")) {
      s = s.slice(0, -1);
      continue;
    }
    if (last === "}" && countChar(s, "}") > countChar(s, "{")) {
      s = s.slice(0, -1);
      continue;
    }
    break;
  }
  return s;
}

const GITHUB_PR_OR_ISSUE_RE = /^\/([^/]+)\/([^/]+)\/(?:pull|issues)\/(\d+)(?:\/.*)?$/;

/** Formats a validated http(s) URL into a concise, readable link label (full URL stays in `title`). */
export function formatDecisionLinkLabel(href: string): string {
  try {
    const u = new URL(href);
    if (u.hostname.toLowerCase() === "github.com") {
      const gh = GITHUB_PR_OR_ISSUE_RE.exec(u.pathname);
      if (gh) {
        return `${gh[1]}/${gh[2]}#${gh[3]}`;
      }
    }
    const pathPart = u.pathname === "/" && !u.search && !u.hash ? "" : `${u.pathname}${u.search}${u.hash}`;
    const compact = `${u.host}${pathPart}`;
    if (compact.length > 56) {
      return `${compact.slice(0, 53)}…`;
    }
    return compact;
  } catch {
    return href;
  }
}

function pushTextSegment(out: DecisionTextSegment[], text: string): void {
  if (!text) return;
  const prev = out[out.length - 1];
  if (prev && prev.kind === "text") {
    prev.text += text;
  } else {
    out.push({ kind: "text", text });
  }
}

/**
 * Splits plain text into text and safe external-link segments.
 * Only URLs accepted by `safeWebURL` become links; unsafe schemes (`javascript:`, `data:`,
 * userinfo URLs, single-slash bypasses) stay inert plain text.
 */
export function tokenizeDecisionText(text: string): DecisionTextSegment[] {
  if (!text) return [];
  const out: DecisionTextSegment[] = [];
  let cursor = 0;

  URL_CANDIDATE_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = URL_CANDIDATE_RE.exec(text)) !== null) {
    const matchStart = match.index;
    const rawMatch = match[0];
    const candidate = trimTrailingPunctuation(rawMatch);
    const trailing = rawMatch.slice(candidate.length);
    const safeHref = candidate ? safeWebURL(candidate) : undefined;

    if (matchStart > cursor) {
      pushTextSegment(out, text.slice(cursor, matchStart));
    }

    if (safeHref) {
      out.push({
        kind: "link",
        href: safeHref,
        label: formatDecisionLinkLabel(safeHref),
        raw: candidate,
      });
      if (trailing) {
        pushTextSegment(out, trailing);
      }
    } else {
      pushTextSegment(out, rawMatch);
    }

    cursor = matchStart + rawMatch.length;
  }

  if (cursor < text.length) {
    pushTextSegment(out, text.slice(cursor));
  }

  return out;
}
