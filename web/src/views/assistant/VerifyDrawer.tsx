import { currentLanguage } from "../../i18n";
import { todoWithDetail, useTodoDetail } from "../../features/tasks/todo-reads";
import { askRow } from "../../lib/brief-rows";
import { plainMarkdown } from "../../lib/plain-markdown";
import { latestReview } from "../../lib/supervision";
import { openAsk, personalVerificationAsk, type Todo } from "../../lib/todos";
import { AcceptRow } from "./Brief";
import { ReviewChecklist } from "./ReviewChecklist";
import TaskDeliverables from "./TaskDeliverables";
import { TaskGoal } from "./TaskGoal";
import { TaskProvenance } from "./TaskSourceLabel";
import { VerifyPassRow } from "./TaskRows";

function reviewSummary(todo: Todo, fallback?: string): string[] {
  const review = latestReview(todo.supervision);
  const sources = [review?.note, review?.reason].filter((source): source is string => !!source?.trim());
  if (!sources.length && fallback) sources.push(fallback);
  const segmenter = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(currentLanguage(), { granularity: "sentence" }) : undefined;
  const sentences = sources.flatMap((source) => {
    const text = plainMarkdown(source).trim();
    return segmenter ? Array.from(segmenter.segment(text), ({ segment }) => segment.trim()) : [text];
  });
  return [...new Set(sentences.filter(Boolean))].slice(0, 2);
}

export function VerifyDrawer({ todo: row, conversation }: { todo: Todo; conversation: string }) {
  const detail = useTodoDetail(row.id, row.manager);
  const todo = todoWithDetail(row, detail);
  const listed = openAsk(todo);
  const ask = personalVerificationAsk(todo) ?? (listed?.outcome === "done" ? listed : undefined);
  const summary = reviewSummary(todo, ask?.verdict);
  const content = <>
    <div data-verify-drawer-head className="flex min-w-0 flex-wrap items-center gap-1.5">
      <h3 className="min-w-0 text-sm font-semibold text-ink [overflow-wrap:anywhere]">{todo.title}</h3>
      <TaskProvenance todo={todo} conversation={conversation} />
    </div>
    {summary.length > 0 && <div data-verify-drawer-summary className="select-text space-y-1 text-sm leading-relaxed text-ink-2 [overflow-wrap:anywhere]">
      {summary.map((sentence) => <p key={sentence}>{sentence}</p>)}
    </div>}
    <TaskDeliverables todo={todo} preview />
    <TaskGoal todo={todo} />
    <ReviewChecklist todo={todo} verificationDetails />
  </>;
  return ask
    ? <AcceptRow key={ask.asked_at} row={askRow(todo, ask)} manager={todo.manager} verification={todo} verifyDrawerContent={content} />
    : <VerifyPassRow todo={todo} verifyDrawerContent={content} />;
}
