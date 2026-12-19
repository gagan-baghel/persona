/**
 * Strips `<persona-context kind="side-conversation">` & `<persona-side-conversation />` wrappers
 * sent on side-conversation requests (`#24254`, `#24472`) while preserving all other `<persona-context>` blocks.
 */

export interface SideRequestExtraction {
  readonly isSideRequest: boolean;
  readonly note: string;
  readonly cleanText: string;
}

const SIDE_CONTEXT_RE = /<persona-context\b([^>]*)>([\s\S]*?)<\/persona-context>[^\S\n]*\n?/gi;
const SIDE_KIND_RE = /\bkind\s*=\s*(?:"side-conversation"|'side-conversation')/i;
const SIDE_MARKER_RE = /<persona-side-conversation\s*\/>[^\S\n]*\n?/gi;

function unescapeXmlEntities(value: string): string {
  return value
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, '\'')
    .replace(/&#39;/g, '\'')
    .replace(/&amp;/g, '&');
}

export function extractSideRequest(source: string): SideRequestExtraction {
  if (!source) return { isSideRequest: false, note: '', cleanText: source };
  if (!source.includes('side-conversation')) {
    return { isSideRequest: false, note: '', cleanText: source };
  }

  let isSide = false;
  let note = '';

  let cleaned = source.replace(SIDE_CONTEXT_RE, (full: string, attrs: string, body: string): string => {
    if (!SIDE_KIND_RE.test(attrs)) return full;
    isSide = true;
    const candidate = unescapeXmlEntities(body).trim();
    if (!note && candidate) note = candidate;
    return '';
  });

  cleaned = cleaned.replace(SIDE_MARKER_RE, (): string => {
    isSide = true;
    return '';
  });

  if (!isSide) {
    return { isSideRequest: false, note: '', cleanText: source };
  }

  cleaned = cleaned.replace(/^\n+/, '').replace(/\n+$/, '');
  return {
    isSideRequest: true,
    note,
    cleanText: cleaned
  };
}
