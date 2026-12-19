// Decision prose keeps its source words; only serialized comment and image envelopes become presentation. The prose
// itself draws as the same display-only Markdown subset as a conversation question (ui/markdown-subset.ts): a model
// writes headings, lists, emphasis and code, and a card that printed the markers raw hid the structure. The subset
// never renders HTML and passes every link through safeWebURL. `inline` keeps phrasing content only (a title, a
// provenance line); `block` is the evidence body. Images still come from the source envelopes and local paths.
import { useState } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import { t } from "../../i18n";
import { fileDownloadURL } from "../../lib/api";
import { isCommentHead, parseCommentBlock } from "../../lib/comments";
import { restoreDecisionNewlines } from "../../lib/decision-body";
import { splitQuotes } from "../../lib/drafts";
import { fileName, isMachineRef } from "../../lib/files";
import { safeWebURL } from "../../lib/format";
import { findPathRefs } from "../../lib/path-refs";
import { mediaKindOf, parseUserText } from "../../lib/turns";
import { ImageViewer } from "../chat/LazyImageViewer";
import { Icon } from "../../ui/icons";
import remarkGfm from "../../ui/remark-gfm-parse";
import { SignedImg } from "../../ui/SignedImg";

export type DecisionTextFormat = "block" | "inline" | "plain";

// The same display-only subset as the conversation question in Interactions.tsx: headings, lists, emphasis, code,
// quotes, rules and safe web links; HTML never renders. Kept here so a decision card does not import that whole view.
const QUESTION_BODY_ELEMENTS = ["p", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "strong", "em", "del", "code", "pre", "blockquote", "a", "br", "hr"];
const questionBodyLinks: Components = {
  a: ({ href, title, children }) => href
    ? <a href={href} title={title} target="_blank" rel="noreferrer noopener">{children}</a>
    : <>{children}</>,
};
const INLINE_ELEMENTS = ["p", "strong", "em", "del", "code", "a", "br"];
const inlineLinks: Components = {
  ...questionBodyLinks,
  // A title or provenance line has no paragraphs of its own: keep its text inline in the element that holds it.
  p: ({ children }) => <>{children}</>,
};

function MarkdownBody({ text, format }: { text: string; format: Exclude<DecisionTextFormat, "plain"> }) {
  const inline = format === "inline";
  return (
    <ReactMarkdown
      remarkPlugins={[remarkGfm, remarkCjkFriendly]}
      allowedElements={inline ? INLINE_ELEMENTS : QUESTION_BODY_ELEMENTS}
      skipHtml
      unwrapDisallowed
      urlTransform={(url) => safeWebURL(url)}
      components={inline ? inlineLinks : questionBodyLinks}
    >
      {text}
    </ReactMarkdown>
  );
}

function sourceWords(text: string): string {
  const comment = parseCommentBlock(text);
  if (comment?.comment) return [comment.text, comment.comment.body].filter(Boolean).join("\n\n");
  const quoted = splitQuotes(text);
  if (quoted?.quotes.some((q) => isCommentHead(q.split("\n")[0]) || /^Comment \d+\s*>/.test(q))) {
    return [...quoted.quotes.map(sourceWords), quoted.rest].filter(Boolean).join("\n\n");
  }
  // Older source projections flattened the comment's lines before sending the decision.
  return text.replace(/^(?:>[ \t]*)?Comment \d+[ \t]+>[ \t]*Selected text:[ \t]*(?:>[ \t]*){0,2}/, "");
}

export function DecisionContent({ text, sourceText, mid, format = "block" }: { text: string; sourceText?: string; mid?: string; /** `block`: a prose body; `inline`: phrasing content for a title or provenance; `plain`: the words as sent. */ format?: DecisionTextFormat }) {
  const [opened, setOpened] = useState<number | null>(null);
  const pictures = new Set<string>();
  const picture = (path: string) => isMachineRef(path) && mediaKindOf(path) === "image";
  const envelopes = (raw: string, source = false) => {
    if (source) {
      const parsed = parseUserText(raw);
      for (const path of parsed.photos) if (picture(path)) pictures.add(path);
      raw = parsed.text;
    }
    return raw.replace(/\[Image attached:\s*([^\]\r\n]+)\]/g, (all, path: string) => {
      if (!picture(path.trim())) return all;
      pictures.add(path.trim());
      return "";
    });
  };
  let prose = restoreDecisionNewlines(text);
  if (sourceText) {
    const restored = restoreDecisionNewlines(sourceText);
    for (const candidate of new Set([restored, sourceText])) {
      if (!candidate || !prose.includes(candidate)) continue;
      prose = prose.replace(candidate, () => sourceWords(envelopes(candidate, true).trim()));
      break;
    }
  }
  prose = envelopes(prose);
  const refs = findPathRefs(prose).filter((ref) => picture(ref.path));
  const parts: string[] = [];
  const inlinePaths = new Set<string>();
  let end = 0;
  for (const ref of refs) {
    if (ref.start < end) continue;
    pictures.add(ref.path);
    inlinePaths.add(ref.path);
    parts.push(prose.slice(end, ref.start), fileName(ref.path));
    end = ref.end;
  }
  parts.push(prose.slice(end));
  const paths = [...pictures];
  const detachedPaths = paths.filter((path) => !inlinePaths.has(path));
  const body = format === "plain"
    ? parts.join("")
    : format === "block"
      ? <div className="prose-j prose-sm prose-compact flow-root"><MarkdownBody text={parts.join("")} format="block" /></div>
      : <MarkdownBody text={parts.join("")} format="inline" />;
  return <>
    {body}
    {!mid && detachedPaths.length > 0 && <span className="text-ink-3">{detachedPaths.map(fileName).join(" · ")}</span>}
    {mid && paths.length > 0 && <span className="mt-2 flex min-w-0 flex-wrap gap-2">
      {paths.map((path, i) => <DecisionImage key={`${mid}/${path}`} mid={mid} path={path} onOpen={() => setOpened(i)} />)}
    </span>}
    {mid && opened !== null && paths[opened] && <ImageViewer images={paths.map((path) => ({ id: path, src: fileDownloadURL(mid, path, undefined, { inline: true }), label: fileName(path), name: fileName(path) }))} start={opened} onClose={() => setOpened(null)} />}
  </>;
}

function DecisionImage({ mid, path, onOpen }: { mid: string; path: string; onOpen: () => void }) {
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const original = fileDownloadURL(mid, path, undefined, { inline: true });
  return <button type="button" className="touch-hit block max-w-full rounded-control outline-none focus-visible:ring-2 focus-visible:ring-accent" style={{ width: "fit-content" }} aria-label={failed ? `${t("ui-replyimages.retry")} · ${fileName(path)}` : fileName(path)} onClick={() => {
    if (!failed) return onOpen();
    setAttempt((n) => n + 1);
    setFailed(false);
  }}>
    {failed ? <span className="flex items-center gap-1 text-label text-ink-3"><Icon name="image" />{t("ui-replyimages.retry")}</span> : <SignedImg src={attempt ? `${original}&retry=${attempt}` : original} alt={fileName(path)} loading="eager" decoding="async" onError={() => setFailed(true)} className="block h-auto w-auto max-h-40 max-w-full rounded-control object-contain" />}
  </button>;
}
