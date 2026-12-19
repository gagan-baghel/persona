import { useEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import { credentialOwner, enc } from "../../lib/api";
import { defaultManager, MANAGER_HEADER } from "../../lib/manager-choice";
import { apiTaskTwin } from "../../lib/task-twin";
import type { CriterionArtifact, TodoClosingProducts, TodoDeliverables } from "../../lib/criterion-evidence-wire";
import type { Todo } from "../../lib/todos";
import { normalizedPR } from "../../lib/todos";
import { openPanel } from "../../lib/panel";
import { mediaKindOf, replyPaths } from "../../lib/turns";
import { cx } from "../../ui/atoms";
import { ReplyFiles } from "../chat/FileCards";
import { AcceptanceEvidence, evidenceURL } from "./AcceptanceEvidence";
import { todoWithDetail, useTodoDetail } from "../../features/tasks/todo-reads";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { ONE_PANE, useMedia } from "../../lib/viewport";
import { projectTasksDetailToolbar, TASKS_OPEN_DELIVERABLES } from "../tasks/tasks-detail-toolbar-placements";

function uniqueArtifacts(all: CriterionArtifact[]): CriterionArtifact[] {
  const products = new Map<string, CriterionArtifact>();
  for (const a of all) {
    const repository = a.url && /\/(?:pull|issues|(?:-\/)?merge_requests)\/\d+(?:[/?#]|$)/.test(new URL(evidenceURL(a.url) ?? "https://invalid.invalid").pathname);
    const key = repository ? normalizedPR(a.url) : JSON.stringify([a.kind, a.machine_id ?? "", a.path ?? "", a.url ?? "", a.build ?? "", a.kind === "deploy" ? a.head_oid ?? "" : ""]);
    const prior = products.get(key);
    const newer = (Date.parse(a.observed_at ?? "") || 0) > (Date.parse(prior?.observed_at ?? "") || 0);
    if (!prior || prior.observed_state !== "merged" && a.observed_state === "merged" || newer && (prior.observed_state !== "merged" || a.observed_state === "merged")) products.set(key, a);
  }
  return [...products.values()];
}

/** Current ledger observations win over historical claims of the same product. */
export function registeredTaskArtifacts(todo: Todo): CriterionArtifact[] {
  const sup = todo.supervision;
  return uniqueArtifacts([...(todo.goal_review?.artifacts ?? []), ...(sup?.criteria?.flatMap((c) => c.artifacts ?? []) ?? []), ...(sup?.reviews?.at(-1)?.checks?.flatMap((c) => c.artifacts ?? []) ?? [])]);
}

export function closingLinks(text: string): CriterionArtifact[] {
  const urls = [...new Set((text.match(/https?:\/\/[^\s<>"')\]]+/g) ?? []).map((s) => evidenceURL(s.replace(/[.,;!，。；！]+$/, ""))).filter((s): s is string => !!s))];
  return urls.map((url) => ({ kind: /\/(?:pull|merge_requests)\/\d+(?:[/?#]|$)/.test(new URL(url).pathname) ? "pr" : "url", url }));
}

/** Render only task-bound products, never final prose as a verdict or a live PR observation. */
export default function TaskDeliverables({ todo: row, preview = false }: { todo: Todo; preview?: boolean }) {
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(ONE_PANE);
  const detailPlacement = useMemo(
    () => projectTasksDetailToolbar(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const detail = useTodoDetail(row.id, row.manager);
  const todo = todoWithDetail(row, detail);
  const registered = registeredTaskArtifacts(todo);
  const complete = registered.some((a) => a.kind === "file") && registered.some((a) => a.kind === "image");
  const [closing, setClosing] = useState<{ key: string; value: TodoDeliverables }>();
  const manager = todo.manager ?? defaultManager();
  const key = `${manager}/${todo.id}/${todo.updated_at}`;
  useEffect(() => {
    if (complete) return;
    let active = true;
    const owner = credentialOwner();
    void apiTaskTwin<TodoDeliverables>(`/tasks/${enc(todo.id)}/deliverables`, `/todos/${enc(todo.id)}/deliverables`, { headers: { [MANAGER_HEADER]: manager } }).then((value) => {
      if (active && credentialOwner() === owner) setClosing({ key, value });
    }).catch(() => { /* Older/offline managers retain registered products; no unrelated session is guessed. */ });
    return () => { active = false; };
  }, [complete, key, todo.id, manager]);
  const fallback = closing?.key === key ? closing.value : undefined;
  const sources = (fallback?.sources ?? []).filter((s) => todo.agents?.some((a) => !a.dismissed_at && a.machine_id === s.machine_id && a.session_id === s.session_id));
  const artifacts = uniqueArtifacts([...registered, ...(fallback?.artifacts ?? []), ...sources.flatMap((s) => closingLinks(s.text))]);
  const facts = [todo.pr_status, ...(todo.other_prs ?? [])].filter((p) => p && !artifacts.some((a) => a.url && normalizedPR(a.url) === normalizedPR(p.url)));
  const shown: CriterionArtifact[] = [...artifacts, ...facts.filter((p) => !!p).map((p) => ({ kind: "pr" as const, url: p!.url }))];
  const seen = new Set(artifacts.filter((a) => a.path).map((a) => `${a.machine_id}/${a.path}`));
  const images: CriterionArtifact[] = [];
  const files: { source: TodoClosingProducts; text: string }[] = sources.flatMap((source) => {
    const paths = replyPaths(source.text).filter((path) => { const k = `${source.machine_id}/${path}`; if (seen.has(k)) return false; seen.add(k); return true; });
    const ordinary = paths.filter((path) => {
      if (mediaKindOf(path) !== "image") return true;
      images.push({kind:"image",machine_id:source.machine_id,path,label:path.split("/").pop()}); return false;
    });
    return ordinary.length ? [{ source, text: ordinary.map((p) => `file: ${p}`).join("\n") }] : [];
  });
  const media = [...shown.filter((a) => a.kind === "file" || a.kind === "image"), ...images];
  const links = shown.filter((a) => a.kind !== "file" && a.kind !== "image");
  if (!detailPlacement.showDeliverables) return null;
  if (!shown.length && !files.length && !images.length) return null;
  return <section data-task-deliverables data-ui-placement={TASKS_OPEN_DELIVERABLES} className={cx("flex min-w-0 flex-col gap-1.5 text-meta", !preview && "mt-2")}>
    <h4 className="font-medium text-ink-2">{t("todos.deliverables_title")}</h4>
    {files.map(({source,text}) => <ReplyFiles key={`${source.machine_id}/${source.session_id}`} text={text} mid={source.machine_id} cwd={source.cwd} onOpenFile={(file) => openPanel({ kind: "file", mid: source.machine_id, path: file.path, readOnly: true })} />)}
    {(!preview || media.length > 0) && <AcceptanceEvidence todo={todo} entry={{ criterion: "", mark: "open", artifacts: media }} preview={preview ? "media" : undefined} />}
    {(!preview || links.length > 0) && <AcceptanceEvidence todo={todo} entry={{ criterion: "", mark: "open", artifacts: links }} preview={preview ? "links" : undefined} />}
  </section>;
}
