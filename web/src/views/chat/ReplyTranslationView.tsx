// A reply's translation on screen (#20453; docs/web/web.md "One-click translation"), loaded with the translation code
// on intent, never on the first screen. Two ways to show it (lib/reply-translation-stream.ts ReplyTranslationMode):
//
// - Bilingual: the reply as it always draws (its Markdown, cards, pictures and links unchanged, and still mounted),
//   with each block's translation under it as plain text, in its own language (lang) and a quieter color.
//   MessageActions hands the reply's Markdown the entry's override (ui/markdown-context.ts MarkdownOverride): the original
//   with a placeholder at the end of every block, which rehypeSlots turns into a TranslationSlot following its own
//   block. The original is parsed once; a streamed piece redraws one slot. A block still to come shows a quiet line
//   while the translation runs.
// - Translation only: the reply's own Markdown with each block's text replaced, growing as a streamed reply does.
//
// An older manager's whole translation (no blocks) shows in place of the reply, as before.
import { memo, useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkMath from "remark-math";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import type { PluggableList } from "unified";
import { t } from "../../i18n";
import { defaultReplyMode, setDefaultReplyMode, type ReplyTranslationMode } from "../../lib/reply-translation-mode";
import { installSlots, SLOT, translatedText, type ReplyTranslationEntry } from "../../lib/reply-translation-stream";
import { cx, Menu } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { hasMath, linkify, Markdown, markdownComponents, markdownUrl, normalizeMath } from "../../ui/Markdown";
import remarkGfm from "../../ui/remark-gfm-parse";
import { useMath } from "../../ui/stream/math";
import { repairStreamingMarkdown } from "../../ui/stream/repair";
import "./reply-translation.css";

const ANSWER = "[&_.prose-j]:text-[length:var(--chat-body)]! [&_.prose-j]:leading-[1.6]!";

/** The translation in place of the reply: Translation only, growing as a streamed reply does, or an older manager's
 *  whole translation. */
export default function ReplyTranslationView({ entry, itemId, fingerprint }: { entry: ReplyTranslationEntry; itemId?: string; fingerprint?: string }) {
  useSyncExternalStore(entry.subscribe, () => entry.version);
  return (
    <div data-reply-translation={entry.target} lang={entry.target} data-answer="true" data-items={itemId} data-source-fingerprint={fingerprint} aria-busy={entry.running || undefined} className={ANSWER}>
      <Markdown text={translatedText(entry)} streaming={entry.running || undefined} lineBreaks />
    </div>
  );
}

/** Under the reply while a translation shows Bilingual: says when there was nothing to translate, and puts the
 *  translation in place when the reply's Markdown drew none of its slots (it shows other text than the one sent). */
export function ReplyTranslationStatus({ entry }: { entry: ReplyTranslationEntry }) {
  const shape = useSyncExternalStore(entry.subscribe, () => `${entry.visible}|${entry.phase}|${entry.blocks?.length ?? -1}|${entry.override !== null}`);
  useLayoutEffect(() => {
    if (entry.override && entry.placed === 0) entry.notPlaced();
  }, [entry, shape]);
  if (!entry.visible || entry.inPlace || entry.blocks?.length !== 0 || entry.running) return null;
  return <p role="status" className="mt-1 text-xs text-ink-3">{t("chat-messageactions.translation_same")}</p>;
}

interface HastNode {
  type: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: HastNode[];
}

/** Turns each placeholder in the reply's text into a `persona-tr` element naming its block (never inside code). */
export function rehypeSlots() {
  const walk = (node: HastNode) => {
    if (!node.children || node.tagName === "code" || node.tagName === "pre") return;
    const out: HastNode[] = [];
    for (const child of node.children) {
      if (child.type !== "text" || !child.value?.includes("")) {
        walk(child);
        out.push(child);
        continue;
      }
      let at = 0;
      for (const m of child.value.matchAll(SLOT)) {
        const before = child.value.slice(at, m.index).replace(/ $/, "");
        if (before) out.push({ type: "text", value: before });
        out.push({ type: "element", tagName: "persona-tr", properties: { id: m[1] }, children: [] });
        at = m.index! + m[0].length;
      }
      if (at < child.value.length) out.push({ type: "text", value: child.value.slice(at) });
    }
    node.children = out;
  };
  return (tree: HastNode) => walk(tree);
}

/** One block's translation, under it: what came so far while it streams, a quiet line while it waits. */
const TranslationSlot = memo(function TranslationSlot({ entry, id }: { entry: ReplyTranslationEntry; id: string }) {
  useLayoutEffect(() => {
    entry.placed++;
    return () => { entry.placed--; };
  }, [entry]);
  const read = useCallback(() => `${entry.kept.has(id) ? "k" : entry.ended.has(id) ? "e" : entry.running ? "r" : "-"}${entry.texts.get(id) ?? ""}`, [entry, id]);
  const now = useSyncExternalStore(entry.subscribe, read);
  const state = now[0];
  const text = now.slice(1);
  if (state === "k" || (!text && state !== "r")) return null;
  // Keyed apart: the waiting line (an animated layer) is replaced, never turned into the translation.
  if (!text) return <span key="waiting" className="reply-tr reply-tr-waiting" data-reply-translation-slot={id} aria-hidden="true" />;
  return (
    <span key="text" className="reply-tr" lang={entry.target} data-reply-translation-slot={id}>
      <SlotMarkdown text={text} streaming={state !== "e"} />
    </span>
  );
});

installSlots({
  rehype: [rehypeSlots],
  components: (entry) => ({ "persona-tr": ({ id }: { id?: string }) => (id ? <TranslationSlot entry={entry} id={id} /> : null) }) as unknown as Components,
});

const REMARK: PluggableList = [remarkGfm, remarkMath, remarkCjkFriendly];
const INLINE: Components = { ...markdownComponents, p: ({ children }) => <>{children}</> };

/** A block's translation as inline Markdown, with the reply's links, code and math. */
function SlotMarkdown({ text, streaming }: { text: string; streaming: boolean }) {
  const md = useMemo(() => linkify(normalizeMath(streaming ? repairStreamingMarkdown(text) : text), { math: true }), [text, streaming]);
  const katex = useMath(useMemo(() => hasMath(md), [md]));
  const rehype = useMemo<PluggableList>(() => (katex ? [katex] : []), [katex]);
  return <ReactMarkdown remarkPlugins={REMARK} rehypePlugins={rehype} components={INLINE} urlTransform={markdownUrl}>{md}</ReactMarkdown>;
}

/** Beside the Translate button while a translation shows: Bilingual or Translation only, for this reply; the next
 *  translations start as the last choice (Settings › Translation sets it too). */
export function ReplyTranslationModeMenu({ entry, touch }: { entry: ReplyTranslationEntry; touch?: boolean }) {
  const mode = useSyncExternalStore(entry.subscribe, () => entry.mode);
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const label = t("chat-messageactions.translation_display");
  const choose = (next: ReplyTranslationMode) => () => {
    entry.setMode(next);
    if (next !== defaultReplyMode()) setDefaultReplyMode(next);
  };
  return (
    <>
      <button
        type="button"
        aria-label={label}
        title={label}
        aria-haspopup="menu"
        aria-expanded={Boolean(anchor)}
        onClick={(e) => setAnchor(anchor ? null : e.currentTarget)}
        className={cx("reply-tr-mode transition-colors hover:bg-hover-2 hover:text-ink", touch ? "touch-hit text-ink-3" : "text-accent")}
      >
        <Icon name="chevron" size={12} />
      </button>
      {anchor && (
        <Menu
          anchor={anchor}
          onClose={() => setAnchor(null)}
          header={label}
          items={[
            { key: "bilingual", label: t("chat-messageactions.translation_bilingual"), radio: true, checked: mode === "bilingual", onSelect: choose("bilingual") },
            { key: "translation", label: t("chat-messageactions.translation_only"), radio: true, checked: mode === "translation", onSelect: choose("translation") },
          ]}
        />
      )}
    </>
  );
}
