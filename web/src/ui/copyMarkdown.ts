import { copyText } from "./atoms";
import { markdownClipboardHtml } from "./clipboardMarkdownHtml";
import { copyRichClipboard } from "./richClipboard";

/** Keep the source for plain-text destinations. HTTP needs the markup synchronously when the source is already ready. */
export async function copyMarkdown(text: string | Promise<string>, quiet = false): Promise<boolean> {
  const render = (value: string) => ({ text: value, html: markdownClipboardHtml(value) });
  try {
    return await copyRichClipboard(typeof text === "string" ? render(text) : text.then(render), quiet);
  } catch {
    return copyText(typeof text === "string" ? text : await text);
  }
}
