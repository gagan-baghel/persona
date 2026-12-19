// A question option's preview (Claude Code's AskUserQuestion `preview`, carried by the hub as `options[].preview`):
// what the option would look like, drawn by the asker as a mockup, a snippet or a config.

/**
 * The preview's text as the question card shows it, in monospace with its lines and indentation kept (a mockup's
 * columns): without blank lines at either end, and without the fence around it when the whole preview is one fenced
 * block (Claude Code draws previews as Markdown, so a snippet often comes fenced). Undefined when there is nothing to show.
 */
export function optionPreviewText(raw: string | undefined | null): string | undefined {
  if (!raw?.trim()) return undefined;
  const text = raw.replace(/^\s*\n/, "").replace(/\n\s*$/, "");
  const fenced = /^\s*(`{3,}|~{3,})[^\n`]*\n([\s\S]*?)\n\s*\1\s*$/.exec(text);
  // only a fence that encloses the whole preview: a preview with several blocks keeps them all, fences included
  if (fenced && !fenced[2].includes(fenced[1])) return fenced[2].trim() ? fenced[2] : undefined;
  return text;
}
