import { useRef } from "react";
import { t } from "../../i18n";
import { Icon } from "../../ui/icons";
import { Markdown } from "../../ui/Markdown";
import { clipboardHtml, copyRichClipboard } from "../../ui/richClipboard";

/** Render the full hand-off and its copy control when the reader expands the sent message. */
export default function SentText({ text }: { text: string }) {
  const body = useRef<HTMLDivElement>(null);
  return (
    <div data-testid="sent-detail" className="flex flex-col gap-2 px-3 pt-0.5 pb-2.5">
      <div ref={body} className="min-w-0 text-ink select-text [overflow-wrap:anywhere]">
        <Markdown text={text} compact lineBreaks />
      </div>
      <button
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          if (body.current) void copyRichClipboard({ text, html: clipboardHtml(body.current) });
        }}
        className="inline-flex items-center gap-1 self-start whitespace-nowrap text-xs font-semibold text-accent hover:underline"
      >
        <Icon name="copy" size={12} />
        {t("assistant-tasks.copy")}
      </button>
    </div>
  );
}
