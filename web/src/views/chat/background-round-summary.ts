import { replaceContextBlocks } from "../../lib/compatibility";
import { receiptOf } from "../../lib/main-chat-fold";
import { displaySourceTitle, specificSourceTitle } from "../../lib/message-source";
import { plainMarkdown } from "../../lib/plain-markdown";
import { readPersonaToolCall } from "../../lib/persona-tool-call";
import type { ChatLine } from "../../lib/turns";
import { parseSupervisionPrompt } from "./supervision-prompt";

type ReviewVerdict = "accepted" | "rework" | "cancelled" | "needs_user" | "parked";
type BackgroundSummary = { kind: "text"; text: string } | { kind: "review"; verdict: ReviewVerdict; title: string };

const SUMMARY_LENGTH = 96;
const graphemes = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : undefined;

function summaryText(raw: unknown): string {
  if (typeof raw !== "string") return "";
  const text = plainMarkdown(replaceContextBlocks(raw, () => " ")).replace(/^(?:🔔|⏰|⚠️)\s*/u, "");
  if (text.length <= SUMMARY_LENGTH) return text;
  const characters: string[] = [];
  for (const character of graphemes?.segment(text) ?? text) {
    characters.push(typeof character === "string" ? character : character.segment);
    if (characters.length > SUMMARY_LENGTH) break;
  }
  if (characters.length <= SUMMARY_LENGTH) return text;
  const prefix = characters.slice(0, SUMMARY_LENGTH - 1).join("");
  const boundary = prefix.lastIndexOf(" ");
  const cutWord = !/\s/u.test(characters[SUMMARY_LENGTH - 1]) && boundary > 0 && prefix.length - boundary <= 12;
  return `${(cutWord ? prefix.slice(0, boundary) : prefix).trimEnd()}…`;
}

function reviewVerdict(value: unknown): value is ReviewVerdict {
  return value === "accepted" || value === "rework" || value === "cancelled" || value === "needs_user" || value === "parked";
}

/** Takes the latest screen-readable outcome at each priority, across the round's segments. The caller localizes
 * verdicts and supplies the running or empty state. Raw prompt prose and context bodies never become previews. */
export function summarizeBackgroundRound(line: ChatLine): BackgroundSummary | undefined {
  if (line.kind !== "supervision" || line.live) return undefined;
  const segments = line.lines.flatMap((child) => child.kind === "segment" ? [child.seg] : []).reverse();
  let reviewed: BackgroundSummary | undefined;
  const sourceTitle = displaySourceTitle(line.source);
  // Receipts for historical task_review calls typically contain an ID only. Resolve it from the round's canonical
  // supervision prompt, without showing the prompt's reasoning or accidentally borrowing a different task's title.
  const reviewTitle = (id: unknown): string | undefined => {
    if (typeof id !== "string" || !id) return undefined;
    for (const segment of segments) {
      const user = segment.user;
      if (user?.injected?.todo_id === id && user.injected.title) return user.injected.title;
      if (user?.injected?.state !== "supervise") continue;
      for (const input of user.rawInput ?? []) {
        const task = input.text && parseSupervisionPrompt(input.text)?.find((entry) => entry.id === id);
        if (task) return task.title;
      }
    }
  };
  for (const segment of segments) {
    for (const step of segment.steps.toReversed()) {
      if (step.kind !== "tool" || step.result?.is_error) continue;
      const { bareName: name, input: args } = readPersonaToolCall(step.use);
      if (name === "supervision_finish") {
        const receipt = receiptOf(step.result ?? step.use);
        const text = summaryText(receipt?.summary) || summaryText(args?.summary);
        if (text) return { kind: "text", text };
      }
      if (name === "task_review" && step.result && !reviewed) {
        const verdict = args?.verdict;
        if (!reviewVerdict(verdict)) continue;
        const receipt = receiptOf(step.result);
        const title = summaryText(specificSourceTitle(receipt?.task_title) ?? specificSourceTitle(receipt?.title)
          ?? reviewTitle(args?.todo_id) ?? specificSourceTitle(args?.task_title) ?? specificSourceTitle(args?.title));
        if (title) reviewed = { kind: "review", verdict, title };
      }
    }
  }
  if (reviewed) return reviewed;

  for (const segment of segments) {
    const injected = segment.user?.injected;
    if (!injected || injected.state === "supervise") continue;
    for (const candidate of [injected.line, injected.title]) {
      const text = summaryText(candidate);
      // A scheduled label often only repeats the badge. Let its actual answer have the line when there is one.
      if (specificSourceTitle(text) && text !== sourceTitle) return { kind: "text", text };
    }
  }
  for (const segment of segments) {
    const text = summaryText(segment.answer?.text);
    if (text) return { kind: "text", text };
  }
  const text = summaryText(sourceTitle);
  if (text) return { kind: "text", text };
}
