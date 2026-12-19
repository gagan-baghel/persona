// What a question card in the main conversation shows of a question the assistant left to the user (lib/delegate.ts):
// the context lines it filled in and the options it recommends. views/chat/Interactions.tsx draws them as soon as the
// conversation opens, so they have their own file; the rest of delegate.ts (the answer-again form, the history read and
// the re-answer request with its error words) loads with views/chat/Delegated.tsx.
import { formatDate, t } from "../i18n";
import type { Delegate, Question } from "./types";

export interface DelegateLine {
  key: keyof Delegate;
  label: string;
  text: string;
}

const FIELDS = ["what", "why_now", "recommend", "cost", "reason", "deadline"] as const;

function fieldLabel(key: Exclude<keyof Delegate, "links">): string {
  switch (key) {
    case "what":
      return t("chat-delegate.field_what");
    case "why_now":
      return t("chat-delegate.field_why_now");
    case "recommend":
      return t("chat-delegate.field_recommend");
    case "cost":
      return t("chat-delegate.field_cost");
    case "reason":
      return t("chat-delegate.field_reason");
    case "deadline":
      return t("chat-delegate.field_deadline");
  }
}

/** The context the assistant filled in, one line per field it gave, always in the same order; the deadline as a date. */
export function delegateLines(d: Delegate | undefined): DelegateLine[] {
  if (!d) return [];
  return FIELDS.map((key) => {
    const text = key === "deadline" ? (d.deadline ? formatDate(d.deadline, { dateStyle: "medium", timeStyle: "short" }) : "") : (d[key] ?? "").trim();
    return { key, label: fieldLabel(key), text };
  }).filter((l) => l.text);
}

// The hub writes a recommendation for several questions as their answers joined by a full-width semicolon
// (assistant/delegate.go answerLine), and a multi-select answer as its labels joined by ", ", as the apps send it.
const QUESTIONS_SEP = "；"; // i18n-ignore: the hub's wire format
export const PICKS_SEP = ", ";

/** The option labels `answer` picks on `q`: the label itself, or for a multi-select every one of its ", "-joined labels;
 *  [] for no answer, null when it is words of its own (or names something that is no option). */
export function labelsOf(q: Question, answer: string): string[] | null {
  const a = answer.trim();
  if (!a) return [];
  const labels = (q.options ?? []).map((o) => o.label);
  if (labels.includes(a)) return [a];
  if (!q.multi_select) return null;
  const parts = a.split(PICKS_SEP).map((p) => p.trim()).filter(Boolean);
  return parts.length && parts.every((p) => labels.includes(p)) ? parts : null;
}

/** For each question, the options the assistant recommends, when its recommendation is the options' own words; none
 *  when it said something else (it may recommend not answering at all). */
export function recommendedLabels(questions: Question[], recommend: string | undefined): string[][] {
  const r = (recommend ?? "").trim();
  const parts = questions.length > 1 ? r.split(QUESTIONS_SEP) : [r];
  const fits = parts.length === questions.length;
  return questions.map((q, i) => (fits ? (labelsOf(q, parts[i]) ?? []) : []));
}
