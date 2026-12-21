// Chat links, the files panel and the palette share these glyphs. Keep them apart from parts.tsx (#17321).
import { extOf, glyphOf } from "../../../lib/files";
import { Icon, type IconName } from "../../../ui/icons";

// The file families' glyphs, each an icon of the library (ui/icon-library). A language is said by the file's name
// beside it, not by letters drawn in the glyph: Go, Python, TypeScript and JavaScript share file-code.
const GLYPH = {
  code: "code",
  sheet: "sheet",
  data: "braces",
  python: "file-code",
  go: "file-code",
  typescript: "file-code",
  javascript: "file-code",
  markdown: "file-text",
  shell: "terminal",
  sql: "database",
} as const satisfies Record<string, IconName>;

const INLINE_GLYPH = new Map<string, keyof typeof GLYPH>([
  ["py", "python"], ["go", "go"], ["ts", "typescript"], ["tsx", "typescript"],
  ["js", "javascript"], ["jsx", "javascript"], ["md", "markdown"], ["markdown", "markdown"],
  ["sh", "shell"], ["bash", "shell"], ["zsh", "shell"], ["sql", "sql"],
]);

/** Listings use the base file families. Inline marks inherit the link color and distinguish common languages. */
export function FileGlyph({ name, dir, size = 16, inline }: { name: string; dir?: boolean; size?: number; inline?: boolean }) {
  const className = inline ? "path-link-glyph" : "shrink-0 text-ink-3";
  if (dir) return <Icon name="folder" size={size} className={className} />;
  const glyph = (inline ? INLINE_GLYPH.get(extOf(name)) : undefined) ?? glyphOf(name);
  if (glyph === "image" || glyph === "doc" || glyph === "pdf" || glyph === "file") {
    return <Icon name={glyph === "image" ? "image" : glyph === "doc" ? "book" : "file"} size={size} className={className} />;
  }
  return <Icon name={GLYPH[glyph]} size={size} className={className} />;
}
