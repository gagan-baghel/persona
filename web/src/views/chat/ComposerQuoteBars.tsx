// Pending quotes and comments need their own bar only while composing with them.
import { t } from "../../i18n";
import type { CommentImagePicker, DraftQuote } from "../../lib/drafts";
import { clock } from "../../lib/format";
import { plainMarkdown } from "../../lib/plain-markdown";
import { Icon } from "../../ui/icons";
import { CommentsChip } from "./CommentCard";
import { FoldedText, ReferenceBar } from "./ReferenceBar";

/** "Quoting Persona · 16:45" / "Quoting task "…" · 16:45": who said it, or which task, and when, as far as is known. */
export function quoteSource(q: DraftQuote): string {
  if (q.task) return [t("chat-quote.quoting_task", { title: q.task.title }), clock(q.ts)].filter(Boolean).join(" · ");
  return [q.from ? t("chat-quote.quoting_from", { name: q.from }) : t("chat-quote.quoting"), clock(q.ts)].filter(Boolean).join(" · ");
}

/** The quote waiting above the composer's input: two lines, and the whole passage in place on Show quote. */
export function QuoteBar({ quote, onRemove }: { quote: DraftQuote; onRemove: () => void }) {
  const summary = plainMarkdown(quote.text) || quote.text.trim();
  return (
    <ReferenceBar
      title={quote.task ? `${quote.task.title}\n${quote.text}` : quote.text}
      aria-label={t("chat-quote.quoted_message")}
      data-quote-bar
      heading={
        <>
          <Icon name={quote.task ? "check" : "quote"} size={12} className="shrink-0" />
          {quote.source?.url.startsWith("/") ? <a href={quote.source.url} className="min-w-0 truncate hover:underline">{quote.source.label}</a> : <span className="min-w-0 truncate">{quoteSource(quote)}</span>}
        </>
      }
      remove={{ label: t("chat-quote.remove"), run: onRemove }}
    >
      {summary && <FoldedText text={summary} expand={t("chat-quote.expand")} collapse={t("chat-quote.collapse")} />}
    </ReferenceBar>
  );
}

/** The references area's quote and comments, in that order: the message quote (one at most), then one bar holding
 *  every comment. */
export function QuoteBars({ draftKey, quotes, onRemove, onAddCommentImages }: {
  draftKey?: string; quotes: readonly DraftQuote[]; onRemove: (id: string) => void; onAddCommentImages?: CommentImagePicker;
}) {
  const messageQuotes = quotes.filter((q) => !q.comment);
  const comments = quotes.filter((q) => q.comment);
  return (
    <div className="relative flex flex-col gap-1.5" data-quotes>
      {messageQuotes.map((q) => (
        <QuoteBar key={q.id} quote={q} onRemove={() => onRemove(q.id!)} />
      ))}
      {comments.length > 0 && <CommentsChip draftKey={draftKey} comments={comments} onRemove={onRemove} onAddImages={onAddCommentImages} />}
    </div>
  );
}
