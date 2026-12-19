import { Children, isValidElement, type ReactNode } from "react";
import ReactMarkdown from "react-markdown";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import remarkMath from "remark-math";
import { t } from "../i18n";
import type { ExportMessage } from "../lib/pick-export";
import { linkify, normalizeMath, rehypeTableBreaks } from "./Markdown";
import remarkGfm from "./remark-gfm-parse";
import { replyBreaks, remarkSoftBreaks } from "./reply-breaks";
import { clipboardHtml } from "./richClipboard";

/** Use the reply parser without chat components so collapsed snapshots and paged replies copy in full. */
export function markdownClipboardHtml(text: string): string {
  const fragment = document.createElement("template").content;
  appendMarkdown(fragment, ReactMarkdown({
    children: linkify(normalizeMath(replyBreaks(text)), { math: true }),
    remarkPlugins: [remarkGfm, remarkMath, remarkCjkFriendly, remarkSoftBreaks],
    rehypePlugins: [rehypeTableBreaks],
  }));
  return clipboardHtml(fragment);
}

// The parser returns host elements and fragments when given no component overrides. Build their HTML in the inert
// template document so copying a written image or link cannot load it before clipboardHtml checks its attributes.
function appendMarkdown(target: DocumentFragment | Element, tree: ReactNode): void {
  for (const child of Children.toArray(tree)) {
    if (!isValidElement<{ children?: ReactNode } & Record<string, unknown>>(child)) {
      target.append(String(child));
      continue;
    }
    const { children, ...attributes } = child.props;
    if (typeof child.type !== "string") {
      appendMarkdown(target, children);
      continue;
    }
    const element = target.ownerDocument.createElement(child.type);
    for (const [key, value] of Object.entries(attributes)) {
      if (typeof value === "string" || typeof value === "number" || value === true) {
        element.setAttribute(key.toLowerCase(), value === true ? "" : String(value));
      }
    }
    appendMarkdown(element, children);
    target.append(element);
  }
}

export function transcriptClipboardHtml(messages: readonly ExportMessage[]): string {
  return messages.map((message) => {
    const author = document.createElement("p");
    const label = document.createElement("strong");
    label.textContent = t("chat-forwardto.copied_author", { author: message.author });
    author.append(label);
    if (message.role !== "user") return author.outerHTML + markdownClipboardHtml(message.text);

    const paragraph = document.createElement("p");
    paragraph.textContent = message.text;
    return author.outerHTML + paragraph.outerHTML.replace(/\r?\n/g, "<br>");
  }).join("");
}
