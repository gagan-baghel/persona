// One quote or comment on one line: the sent bubble's comment rows (SentCommentsChip), the pending comments over the
// input (CommentsChip) and the queued messages' rows (QueuePanel) draw the same preview. Kept apart from CommentCard so a
// queued row does not load the comment editor and its popovers.
import type { MouseEventHandler, ReactNode } from "react";
import { diffLabel, rangeLabel, type CodeSpot, type ElementSpot } from "../../lib/comments";
import type { DraftQuote } from "../../lib/drafts";
import { plainMarkdown } from "../../lib/plain-markdown";
import { addressOf } from "../../lib/preview";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";

/** `staged`, `unstaged`, `commit 1a2b3c4d`, worded for the reader. */
export function diffName(d: NonNullable<CodeSpot["diff"]>): string {
  if (d.kind === "review") {
    if (d.scope === "uncommitted") return t("chat-comments.review_uncommitted");
    return t(d.scope === "branch" ? "chat-comments.review_branch" : d.scope === "turn" ? "chat-comments.review_turn" : "chat-comments.review_since", { sha: d.base });
  }
  return d.kind === "commit" ? t("chat-comments.commit", { sha: diffLabel(d).slice(7) }) : t(d.kind === "staged" ? "chat-comments.staged" : "chat-comments.unstaged");
}

/** `src/app.ts:12-14 · staged`, worded for the reader. */
export function spotWhere(s: CodeSpot): string {
  return [`${s.file}:${rangeLabel(s.from, s.to)}`, s.old ? t("chat-comments.side_old") : "", s.diff ? diffName(s.diff) : ""].filter(Boolean).join(" · ");
}

/** `button.save · /settings`: an element comment's element and the page it is on. */
export function elementWhere(e: ElementSpot): string {
  return [e.selector, e.port ? addressOf(e.url, e.port) : e.url].join(" · ");
}

/** Where a comment points in a reply, a file, or a preview. */
export function whereOf(c: NonNullable<DraftQuote["comment"]>): string {
  if (c.image) return t("chat-comments.image_target", { src: c.image.src });
  if (c.file) return c.file.location;
  return c.element ? elementWhere(c.element) : c.spot ? spotWhere(c.spot) : "";
}

/** What a quote shows of what it quotes, on one line: a comment's place or its words, a task, a plain quote's words. */
export function previewExcerpt(q: DraftQuote): string {
  if (q.comment) return whereOf(q.comment) || q.text.replace(/\s+/g, " ").trim();
  if (q.task) return t("chat-quote.task_title", { title: q.task.title });
  return (plainMarkdown(q.text) || q.text).replace(/\s+/g, " ").trim();
}

/** A comment on one line: the quote mark, where or what it quotes (accent), its note; `children` are its actions.
 *  `inline`: as wide as its words in a line of others (a queued row), so the excerpt's cap is a length, not a share. */
export function CommentPreview({ quote, onJump, inline, className, children }: {
  quote: DraftQuote; onJump?: MouseEventHandler<HTMLButtonElement>; inline?: boolean; className?: string; children?: ReactNode;
}) {
  const excerpt = previewExcerpt(quote);
  const note = quote.comment!.body.trim();
  const excerptClass = cx("min-w-0 truncate text-accent-ink", note && (inline ? "max-w-[10em]" : "max-w-[45%]"));
  return (
    <div className={cx("flex min-w-0 items-center gap-1.5 text-tree-row leading-snug", className)} data-comment-preview>
      <Icon name="quote" size={12} className="shrink-0 text-ink-3" />
      {excerpt && (onJump ? (
        <button type="button" data-comment-preview-excerpt onClick={onJump} title={t("chat-comments.jump")}
          className={cx(excerptClass, "rounded-control text-left hover:underline pointer-coarse:min-h-11 pointer-coarse:min-w-11")}>{excerpt}</button>
      ) : (
        <span data-comment-preview-excerpt className={excerptClass}>{excerpt}</span>
      ))}
      {note && <span className="min-w-0 truncate text-ink" data-comment-preview-note>{note}</span>}
      {children}
    </div>
  );
}

/** Any leading quote of a message on one line, as wide as its words: a comment as CommentPreview, a plain or task
 *  quote as its words. */
export function QuotePreview({ quote, className }: { quote: DraftQuote; className?: string }) {
  if (quote.comment) return <CommentPreview quote={quote} inline className={className} />;
  return (
    <div className={cx("flex min-w-0 items-center gap-1.5 text-tree-row leading-snug", className)} data-quote-preview>
      <Icon name={quote.task ? "check" : "quote"} size={12} className="shrink-0 text-ink-3" />
      <span className="min-w-0 truncate text-accent-ink">{previewExcerpt(quote)}</span>
    </div>
  );
}
