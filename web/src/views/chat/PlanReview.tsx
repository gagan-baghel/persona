import { createContext, Fragment, useContext, useId, useMemo, useRef, useState } from "react";
import type { ElementContent, Root } from "hast";
import type { Components } from "react-markdown";
import { t } from "../../i18n";
import { diffLines, type Op } from "../../lib/diff-lines";
import { planLinesText, type PlanNote } from "../../lib/plan-review";
import { Button, cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Markdown } from "../../ui/Markdown";
import { MarkdownOverride, MarkdownPartStart } from "../../ui/markdown-context";

function heading(node: ElementContent) {
  return node.type === "element" && /^h[1-6]$/.test(node.tagName);
}

function words(node: ElementContent): string {
  if (node.type === "text") return node.value;
  if (node.type !== "element") return "";
  return node.tagName === "img" ? String(node.properties.alt ?? "") : node.children.map(words).join("");
}

/** Group parsed top-level blocks, so a heading in code or a quote never starts a section. Parsing the whole plan
 * first also keeps reference links and tables intact. A plan without headings uses its natural blocks. */
function markSections() {
  return (root: Root) => {
    const children = root.children.filter((node) => node.type !== "doctype");
    const hasHeadings = children.some(heading);
    const sections: Root["children"] = [];
    let pending: ElementContent[] = [];
    const flush = () => {
      const first = pending.find((node) => node.type === "element" || (node.type === "text" && node.value.trim()));
      if (first) {
        const text = words(first).replace(/\s+/g, " ").trim();
        const anchor = text.length > 80 ? `${text.slice(0, 79).trimEnd()}…` : text;
        sections.push({ type: "element", tagName: "section", properties: { dataPlanSection: sections.length + 1, dataPlanAnchor: anchor }, children: pending });
      } else {
        sections.push(...pending);
      }
      pending = [];
    };
    for (const node of children) {
      if (heading(node) || (!hasHeadings && node.type === "element")) flush();
      pending.push(node);
    }
    flush();
    root.children = sections;
  };
}

type Notes = { notes: readonly PlanNote[]; onNote: (note: PlanNote) => void; disabled: boolean };
const PlanNotes = createContext<Notes>({ notes: [], onNote: () => {}, disabled: true });

const PlanSection: NonNullable<Components["section"]> = ({ node, children }) => {
  const { notes, onNote, disabled } = useContext(PlanNotes);
  const partStart = useContext(MarkdownPartStart);
  const section = typeof node?.properties.dataPlanSection === "number" ? node.properties.dataPlanSection : undefined;
  const saved = notes.find((note) => note.partStart === partStart && note.section === section)?.text;
  const anchor = String(node?.properties.dataPlanAnchor || t("chat-interactions.plan_part", { number: section ?? 1 }));
  const label = t(saved ? "chat-interactions.plan_edit_note" : "chat-interactions.plan_add_note", { section: anchor });
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const [editing, setEditing] = useState<string>();
  const end = () => {
    setEditing(undefined);
    trigger.current?.focus({ preventScroll: true });
  };
  if (section === undefined) return <section>{children}</section>;

  return (
    <section data-plan-section={section} className="group/plan-section grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-x-2 border-b border-line py-2 last:border-b-0">
      <div className="min-w-0 [overflow-wrap:anywhere]">{children}</div>
      <button
        ref={trigger}
        type="button"
        aria-label={label}
        title={label}
        aria-expanded={editing !== undefined}
        aria-controls={editing !== undefined ? id : undefined}
        disabled={disabled}
        className={cx(
          "flex size-7 items-center justify-center rounded-control text-ink-2 enabled:hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent disabled:opacity-45 [@media(pointer:coarse)]:size-11",
          !saved && editing === undefined && "[@media(hover:hover)_and_(pointer:fine)]:opacity-0 group-hover/plan-section:opacity-100 group-focus-within/plan-section:opacity-100",
        )}
        onClick={() => editing === undefined ? setEditing(saved ?? "") : end()}
      >
        <Icon name={saved ? "pencil" : "chat"} size={16} />
      </button>
      {editing !== undefined ? (
        <div id={id} className="col-span-2 mt-2 flex min-w-0 flex-col gap-2 rounded-control bg-inset p-2">
          <textarea
            autoFocus
            rows={3}
            aria-label={t("chat-interactions.plan_note_field", { section: anchor })}
            value={editing}
            disabled={disabled}
            onChange={(e) => setEditing(e.target.value)}
            className="w-full min-w-0 resize-y rounded-control bg-surface px-3 py-2 text-meta text-ink shadow-hairline focus-visible:outline-2 focus-visible:outline-accent"
          />
          <div className="flex flex-wrap justify-end gap-2">
            {saved && <Button size="sm" tone="quiet" className="min-h-11 motion-reduce:transition-none" disabled={disabled} onClick={() => {
              onNote({ partStart, section, anchor, text: "" });
              end();
            }}>{t("chat-interactions.plan_remove_note")}</Button>}
            <Button size="sm" tone="quiet" className="min-h-11 motion-reduce:transition-none" onClick={end}>{t("common.cancel")}</Button>
            <Button size="sm" tone="primary" className="min-h-11 motion-reduce:transition-none" disabled={disabled || !editing.trim()} onClick={() => {
              onNote({ partStart, section, anchor, text: editing.trim() });
              end();
            }}>{t("common.save")}</Button>
          </div>
        </div>
      ) : saved && <div className="col-span-2 mt-2 rounded-control bg-inset px-3 py-2 text-meta whitespace-pre-wrap text-ink [overflow-wrap:anywhere]">{saved}</div>}
    </section>
  );
};

const planComponents: Components = { section: PlanSection };
const planPlugins = [markSections];

const isChange = (op?: Op) => op !== undefined && op.kind !== "same";

function PlanDiff({ previous, text }: { previous: string; text: string }) {
  const rows = useMemo(() => {
    // Myers keeps a trace for each edit. Bound that work in the browser for unusually large plans.
    const diff = diffLines(planLinesText(previous).split("\n"), planLinesText(text).split("\n"), 20_000, 1_000);
    return diff?.flatMap((line, index) => isChange(line) || isChange(diff[index - 1]) || isChange(diff[index + 1]) ? [{ ...line, index }] : []);
  }, [previous, text]);
  if (!rows) return <p className="text-meta text-ink-2">{t("chat-interactions.plan_changes_too_large")}</p>;
  return (
    <ul role="list" aria-label={t("chat-interactions.plan_compare")} className="min-w-0 overflow-clip rounded-control bg-inset text-ink shadow-hairline">
      {rows.map((row, i) => (
        <Fragment key={row.index}>
          {i > 0 && rows[i - 1].index + 1 < row.index && <li aria-hidden className="border-y border-line px-2 text-ink-2">…</li>}
          <li data-plan-diff={row.kind} className={cx("flex min-w-0 items-start gap-2 px-2 py-1 font-mono text-meta leading-snug",
            row.kind === "add" && "bg-diff-add-bg", row.kind === "del" && "bg-diff-del-bg")}>
            <span aria-hidden className="w-3 shrink-0 text-center font-semibold">{row.kind === "add" ? "+" : row.kind === "del" ? "-" : ""}</span>
            {row.kind !== "same" && <span className="sr-only">{t(row.kind === "add" ? "chat-interactions.plan_line_added" : "chat-interactions.plan_line_removed")}</span>}
            <span className="min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]">{row.text}</span>
          </li>
        </Fragment>
      ))}
    </ul>
  );
}

export function PlanReview({ text, previous, comparing, onCompare, ...notes }: Notes & {
  text: string; previous?: string; comparing: boolean; onCompare: () => void;
}) {
  const override = useMemo(() => ({ source: text, text, rehype: planPlugins, components: planComponents, key: "|plan-review" }), [text]);
  const [readPlan, setReadPlan] = useState(!comparing);
  if (!comparing && !readPlan) setReadPlan(true);
  return (
    <>
      {previous && <Button tone="quiet" size="sm" icon={comparing ? "chevronLeft" : "fileDiff"} onClick={onCompare} className="touch-hit self-start motion-reduce:transition-none">
        {t(comparing ? "chat-interactions.plan_back" : "chat-interactions.plan_compare")}
      </Button>}
      {readPlan && <div hidden={comparing}>
        <PlanNotes.Provider value={notes}>
          <MarkdownOverride.Provider value={override}>
            <Markdown text={text} small />
          </MarkdownOverride.Provider>
        </PlanNotes.Provider>
      </div>}
      {comparing && previous && <PlanDiff previous={previous} text={text} />}
    </>
  );
}
