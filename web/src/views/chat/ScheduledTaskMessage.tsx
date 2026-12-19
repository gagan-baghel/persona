import { useRpgRoleIcons } from "../../ui/RpgRoleIcon";
import { useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { replaceContextBlocks } from "../../lib/compatibility";
import { clock } from "../../lib/format";
import { isRelayContext, sourceLabel } from "../../lib/message-source";
import { plainMarkdown } from "../../lib/plain-markdown";
import { parseUserText } from "../../lib/turns";
import { cx } from "../../ui/atoms";
import { DisclosureButton } from "../../ui/Disclosure";
import { Icon } from "../../ui/icons";
import { MarkdownOnDemand } from "../../ui/MarkdownOnDemand";
import { useChatContext } from "./chat-context";
import { ContextGroup } from "./ContextGroup";
import { useExpanded } from "./expanded";
import { useFullText } from "./FullText";
import { keepLineBreaks } from "../shell/chat/Messages";
import { useReveal } from "./search-reveal";
import { FADE, sourceItemIds, type SourceProps } from "./SourceMessage";

/** A Codex-style automation input: two lines that cannot scroll, with the rest behind a disclosure.
 *  In direction leader conversations (`compactAutomated`), renders as a left-aligned single-line muted strip. */
export default function ScheduledTaskMessage({ msg, mid, sid }: SourceProps) {
  const rpgIcons = useRpgRoleIcons();
  const { scope } = useChatContext();
  const [open, setOpen] = useExpanded(`${scope}source:${msg.id}`);
  const detail = useId();
  const ids = sourceItemIds(msg);
  const item = msg.rawInput?.find((part) => part.id === msg.id);
  const full = useFullText(item, mid, sid);
  // Its words are read as every other bubble reads them: a script's send to a terminal leads with its message-source
  // block, which is the label above and never text, and a context it quotes is a chip (#26843).
  const parsed = useMemo(() => (item ? parseUserText(full.text) : undefined), [item, full.text]);
  const text = parsed ? parsed.text : msg.text;
  const contexts = (parsed ? parsed.contexts : msg.contexts).filter((context) => context.kind !== "message-source" && !isRelayContext(context));
  const preview = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState<boolean>();
  const compact = msg.compactAutomated === true;
  useLayoutEffect(() => {
    const el = preview.current;
    if (!el || open || compact) return;
    const measure = () => {
      if (el.clientHeight > 0) setOverflow(el.scrollHeight > el.clientHeight + 1);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [text, open, compact]);
  const long = open || !!full.more || (overflow ?? (text.length > 90 || text.split("\n").length > 2));
  useReveal(scope, ids, () => {
    if (open) return;
    setOpen(true);
    return () => setOpen(false);
  });
  const toggleExpanded = () => setOpen((value) => !value);
  const label = sourceLabel(msg.source!);
  if (compact) {
    const firstLine = replaceContextBlocks(text, () => "\n").split(/\r?\n/).find((line) => line.trim()) ?? "";
    const summaryRaw = plainMarkdown(firstLine).replace(/^(?:🔔|⏰|📋|⚠️)\s*/u, "").trim();
    const summary = summaryRaw && summaryRaw.toLowerCase() !== label.toLowerCase() ? summaryRaw : "";
    return (
      <div className="chat-source py-1.5" data-message-source="scheduled_task" data-compact-automated="true" data-items={ids.join(" ")}>
        <div className="flex w-full min-w-0 items-center gap-2">
          <span className={cx("chat-source-label min-w-0", summary && "shrink-0 max-w-[45%]")} title={label}>
            <span className="inline-flex min-w-0 items-center gap-1.5">
              {rpgIcons ? <rpgIcons.RpgRoleIcon role="courier" size={26} decorative /> : <Icon name="clock" size={12} className="shrink-0 text-ink-3" />}
              <span className="min-w-0 truncate">{label}</span>
            </span>
          </span>
          {summary && <span data-compact-summary className="min-w-0 flex-1 truncate text-[length:var(--chat-secondary)] text-ink-3" title={summary}>{summary}</span>}
          {msg.ts && <span className="shrink-0 tabular-nums text-[length:var(--chat-secondary)] text-ink-3 max-sm:hidden">{clock(msg.ts)}</span>}
          <DisclosureButton kind="full" open={open} controls={detail} onToggle={toggleExpanded} className="ml-auto shrink-0 whitespace-nowrap" />
        </div>
        {!open && <div id={detail} hidden />}
        {open && (
          <div id={detail} className="chat-source-body">
            <MarkdownOnDemand text={keepLineBreaks(text)} mid={mid} small />
            {contexts.length > 0 && <ContextGroup contexts={contexts} align="start" />}
            {full.more}
          </div>
        )}
      </div>
    );
  }
  return (
    <div className="ml-auto flex w-fit max-w-[min(100%,488px)] min-w-0 flex-col items-end gap-1.5" data-message-source="scheduled_task" data-items={ids.join(" ")}>
      <span className={cx("flex max-w-full items-center text-right text-[length:var(--chat-secondary)] text-ink-3", rpgIcons ? "gap-1.5" : "gap-1")}>
        {rpgIcons ? <rpgIcons.RpgRoleIcon role="courier" size={26} decorative /> : <Icon name="clock" size={13} className="shrink-0" />}
        {label}
      </span>
      {contexts.length > 0 && <ContextGroup contexts={contexts} />}
      <div className="min-w-0 rounded-card bg-neutral-bubble px-4 py-2.5 text-ink" data-disclosure-anchor>
        <div ref={preview} className={cx("text-[length:var(--chat-body)] leading-[1.6] whitespace-pre-wrap [overflow-wrap:anywhere]", !open && "line-clamp-2 overflow-clip", !open && long && FADE)} data-scheduled-body data-source-folded={!open && long || undefined}>{text}</div>
        {open && full.more}
        {long && <DisclosureButton kind="full" open={open} onToggle={toggleExpanded} className="mt-1.5" />}
      </div>
    </div>
  );
}
