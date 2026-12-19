import type { JsonObject, JsonValue, TranscriptItem } from './Domain';
import { legacyProduct } from './WireCompatibility.ts';

/**
 * Names for MCP tool steps in plain words (#30953).
 *
 * Another server's tool reads the way the web and iOS clients name it (web `toolDisplayName` in `web/src/lib/turns.ts`,
 * iOS `ToolNaming`): "GitHub · Create issue", never the raw `server · tool_name`. The raw name stays in the step's
 * detail sheet.
 *
 * The Claude desktop app's in-app browser server (`Claude_Browser`) gets the action itself in words, as the desktop
 * transcript shows it: "Ran page script on localhost", "Captured page", "Zoomed in on 320, 0 to 800, 330",
 * "Resized browser to 390 x 844", and a group of them as "Ran page script 4 times, captured page, zoomed in".
 */

export type NamingWords = (key: string) => string;

function record(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}
function text(source: JsonObject | undefined, key: string): string {
  const value = source?.[key];
  return typeof value === 'string' ? value.trim() : '';
}
function numeric(source: JsonObject | undefined, key: string): number | undefined {
  const value = source?.[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}
function own<T>(table: Record<string, T>, key: string): T | undefined {
  return Object.prototype.hasOwnProperty.call(table, key) ? table[key] : undefined;
}

// i18n-ignore-start: product names and acronyms, the same in every language (web SPELLED, iOS ToolNaming.spelled)
const SPELLED: Record<string, string> = {
  api: 'API', ai: 'AI', aws: 'AWS', ci: 'CI', cli: 'CLI', csv: 'CSV', devtools: 'DevTools', dns: 'DNS', gcp: 'GCP', github: 'GitHub',
  gitlab: 'GitLab', graphql: 'GraphQL', html: 'HTML', http: 'HTTP', https: 'HTTPS', id: 'ID', ids: 'IDs', ide: 'IDE', ios: 'iOS',
  json: 'JSON', llm: 'LLM', lsp: 'LSP', macos: 'macOS', mcp: 'MCP', oauth: 'OAuth', openai: 'OpenAI', pdf: 'PDF', pr: 'PR', prs: 'PRs',
  sdk: 'SDK', sql: 'SQL', ssh: 'SSH', ui: 'UI', uri: 'URI', url: 'URL', urls: 'URLs', youtube: 'YouTube'
};
// i18n-ignore-end
const SPELLED_VALUES = new Set<string>(Object.keys(SPELLED).map((key: string) => SPELLED[key]));

/** An identifier cut into words at _ - . / : and spaces, and where camel case turns ("getPRComments": get, PR, Comments). */
export function nameWords(id: string): string[] {
  const words: string[] = [];
  for (const part of id.split(/[_\-./: ]+/)) {
    if (!part) continue;
    words.push(...part.replace(/([a-z0-9])([A-Z])/g, '$1\u0000$2').replace(/([A-Z])([A-Z][a-z])/g, '$1\u0000$2').split('\u0000'));
  }
  return words.filter((word: string) => !!word);
}

/** "create_issue" is "Create issue", "getPRComments" "Get PR comments". */
export function humanizeTool(id: string): string {
  const words = nameWords(id).map((word: string) => own(SPELLED, word.toLowerCase()) ??
    (word.length > 1 && /^[A-Z0-9]+$/.test(word) ? word : word.toLowerCase()));
  if (!words.length) return '';
  const first = words[0];
  return [SPELLED_VALUES.has(first) ? first : first.charAt(0).toUpperCase() + first.slice(1), ...words.slice(1)].join(' ');
}

/** "github" is "GitHub", "chrome-devtools" "Chrome DevTools", "Claude_Browser" "Claude Browser"; a plugin's server once. */
export function mcpServerName(server: string): string {
  let name = server;
  for (const prefix of ['plugin_', 'claude_ai_']) if (name.startsWith(prefix) && name.length > prefix.length) name = name.slice(prefix.length);
  let words = nameWords(name);
  const half = words.length / 2;
  if (half >= 1 && Number.isInteger(half) && words.slice(0, half).join(' ').toLowerCase() === words.slice(half).join(' ').toLowerCase()) {
    words = words.slice(0, half);
  }
  return words.map((word: string) => own(SPELLED, word.toLowerCase()) ?? word.charAt(0).toUpperCase() + word.slice(1)).join(' ');
}

export interface McpName { server: string; tool: string; }

/**
 * The server and tool of `mcp__<server>__<tool>` (the server may contain underscores; the tool follows the last `__`).
 * A host that relays another server's tools nests the name (`mcp__cchost__mcp__Claude_Browser__computer`): the inner
 * name is the one the reader knows.
 */
export function mcpName(raw: string): McpName | undefined {
  let name = (raw || '').trim().replace(/^(?:functions|multi_agent)\./, '');
  const nested = name.lastIndexOf('__mcp__');
  if (name.startsWith('mcp__') && nested > 0) name = name.slice(nested + 2);
  if (name.startsWith('mcp__')) {
    const rest = name.slice(5), split = rest.lastIndexOf('__');
    return split > 0 ? { server: rest.slice(0, split), tool: rest.slice(split + 2) } : undefined;
  }
  const dotted = /^mcp[./]([^./]+)[./](.+)$/.exec(name);
  return dotted ? { server: dotted[1], tool: dotted[2] } : undefined;
}

function isPersonaServer(server: string): boolean {
  const bare = server.replace(/^plugin_/, '');
  return bare === 'persona' || bare === legacyProduct;
}

/** Another server's MCP tool as "<Server> · <Tool>" (`spec/fixtures/tool-names` "mcp_label"); Persona's own and built-in tools have none. */
export function mcpLabel(raw: string): string | undefined {
  const parts = mcpName(raw);
  if (!parts || isPersonaServer(parts.server)) return undefined;
  const tool = humanizeTool(parts.tool);
  const server = mcpServerName(parts.server);
  return tool && server ? server + ' · ' + tool : tool || server;
}

/** An MCP tool's name for a row: Persona's own as "Persona · mail send", another server's in words ("GitHub · Create issue"). */
export function mcpDisplayName(raw: string): string {
  const parts = mcpName(raw);
  if (!parts) return '';
  if (isPersonaServer(parts.server)) return parts.tool ? 'Persona · ' + parts.tool.replace(/_/g, ' ') : 'Persona';
  return mcpLabel(raw) || '';
}

/** The Claude desktop app's in-app browser server, however it is relayed. */
export function isBrowserServer(server: string): boolean {
  return /^claude[_-]?browser$/i.test(server.replace(/^plugin_/, ''));
}

export function browserTool(raw: string): string {
  const parts = mcpName(raw);
  return parts && isBrowserServer(parts.server) ? parts.tool : '';
}

/**
 * One browser action: `op` groups like actions in a summary (and names its bare phrase `browser_<op>`), `label` is the
 * row's own words with what it acted on where the call says it.
 */
export interface BrowserAction { op: string; label: string; }

const COMPUTER_OPS: Record<string, string> = {
  screenshot: 'capture', zoom: 'zoom', left_click: 'click', right_click: 'click', double_click: 'click', triple_click: 'click',
  type: 'type', key: 'key', scroll: 'scroll', scroll_to: 'scroll', wait: 'wait', hover: 'hover', left_click_drag: 'drag'
};
const TOOL_OPS: Record<string, string> = {
  javascript_tool: 'script', resize_window: 'resize', navigate: 'navigate', get_page_text: 'read_text', read_page: 'read_page',
  find: 'find', form_input: 'form', read_console_messages: 'console', read_network_requests: 'network', tabs_context: 'tabs',
  tabs_create: 'tab_open', tabs_close: 'tab_close', tabs_select: 'tab_switch', preview_start: 'preview_start',
  preview_stop: 'preview_stop', preview_list: 'preview_list', preview_logs: 'preview_logs'
};
// The viewport presets resize_window documents.
const PRESET_SIZES: Record<string, number[]> = { mobile: [375, 812], tablet: [768, 1024] };

/** The site a page script ran on, from the tab the result says it ran in. */
export function browserResultHost(resultText: string): string {
  const executed = /Executed on tabId:\s*(\S+)/.exec(resultText)?.[1];
  let url = '';
  if (executed) {
    const escaped = executed.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    url = new RegExp('tabId ' + escaped + ':[^\\n]*\\("([^"\\n]+)"\\)').exec(resultText)?.[1] || '';
  }
  url = url || /\(captured at origin (\S+?)\)/.exec(resultText)?.[1] || '';
  return /^https?:\/\/([^/:?#]+)/i.exec(url)?.[1] || '';
}

function urlHost(url: string): string {
  return /^https?:\/\/([^/:?#]+)/i.exec(url)?.[1] || '';
}

function coordinates(value: JsonValue | undefined): number[] {
  if (!Array.isArray(value)) return [];
  const numbers: number[] = [];
  for (const entry of value) if (typeof entry === 'number' && Number.isFinite(entry)) numbers.push(Math.round(entry));
  return numbers;
}

/** One call of the browser server in words; `resultText` names the site a script ran on. */
export function browserAction(tool: string, input: JsonObject | undefined, t: NamingWords, resultText: string = ''): BrowserAction | undefined {
  if (tool === 'computer') {
    const action = text(input, 'action');
    const op = own(COMPUTER_OPS, action);
    if (!op) return undefined;
    if (op === 'zoom') {
      const region = coordinates(input?.region);
      return { op, label: region.length === 4 ? t('browser_zoom_region').replace('{x0}', String(region[0])).replace('{y0}', String(region[1]))
        .replace('{x1}', String(region[2])).replace('{y1}', String(region[3])) : t('browser_zoom') };
    }
    if (op === 'key') {
      const key = text(input, 'text');
      return { op, label: key && key.length <= 40 ? t('browser_key_named').replace('{key}', () => key) : t('browser_key') };
    }
    if (op === 'wait') {
      const seconds = numeric(input, 'duration');
      return { op, label: seconds !== undefined && seconds > 0 ? t('browser_wait_seconds').replace('{n}', String(seconds)) : t('browser_wait') };
    }
    return { op, label: t('browser_' + op) };
  }
  if (tool === 'browser_batch') {
    const actions = Array.isArray(input?.actions) ? input!.actions as JsonValue[] : [];
    const inner = batchActions(actions, t);
    return { op: 'batch', label: inner.length ? browserSummary(inner, t) : t('browser_batch') };
  }
  const op = own(TOOL_OPS, tool);
  if (!op) return undefined;
  if (op === 'script') {
    const host = browserResultHost(resultText);
    return { op, label: host ? t('browser_script_on').replace('{host}', () => host) : t('browser_script') };
  }
  if (op === 'resize') {
    const preset = text(input, 'preset');
    if (preset === 'desktop') return { op, label: t('browser_resize_reset') };
    const size = own(PRESET_SIZES, preset) ?? [numeric(input, 'width') ?? 0, numeric(input, 'height') ?? 0];
    return { op, label: size[0] > 0 && size[1] > 0 ? t('browser_resize_to').replace('{w}', String(size[0])).replace('{h}', String(size[1])) : t('browser_resize') };
  }
  if (op === 'navigate') {
    const url = text(input, 'url');
    if (url === 'back' || url === 'forward') return { op, label: t('browser_navigate_' + url) };
    const host = urlHost(url);
    return { op, label: host ? t('browser_navigate_to').replace('{host}', () => host) : t('browser_navigate') };
  }
  if (op === 'find') {
    const query = text(input, 'query');
    return { op, label: query && query.length <= 60 ? t('browser_find_named').replace('{query}', () => query) : t('browser_find') };
  }
  return { op, label: t('browser_' + op) };
}

function batchActions(actions: readonly JsonValue[], t: NamingWords): BrowserAction[] {
  const out: BrowserAction[] = [];
  for (const entry of actions) {
    const row = record(entry);
    const action = browserAction(text(row, 'name'), record(row?.input), t);
    if (action) out.push(action);
  }
  return out;
}

/** The calls a step stands for: a batch counts each action it ran. */
export function browserStepActions(use: TranscriptItem, t: NamingWords): BrowserAction[] {
  const tool = browserTool(typeof use.tool_name === 'string' ? use.tool_name : '');
  if (!tool) return [];
  const input = record(use.tool_input ?? use.input);
  if (tool === 'browser_batch') {
    const inner = batchActions(Array.isArray(input?.actions) ? input!.actions as JsonValue[] : [], t);
    return inner.length ? inner : [{ op: 'batch', label: t('browser_batch') }];
  }
  const action = browserAction(tool, input, t);
  return action ? [action] : [{ op: 'other:' + tool, label: humanizeTool(tool) }];
}

const summaryLimit = 4;

export function lowerFirst(phrase: string): string {
  // English phrases continue a sentence; "URL"-style words and scripts without case stay as they are.
  return /^[A-Z][a-z]/.test(phrase) ? phrase.charAt(0).toLowerCase() + phrase.slice(1) : phrase;
}

/** "Ran page script 4 times, captured page, zoomed in": like actions once, with a count, in the order they first ran. */
export function browserSummary(actions: readonly BrowserAction[], t: NamingWords): string {
  const order: string[] = [];
  const counts = new Map<string, number>();
  const phrases = new Map<string, string>();
  for (const action of actions) {
    if (!counts.has(action.op)) {
      order.push(action.op);
      phrases.set(action.op, action.op.startsWith('other:') || action.op === 'batch' ? action.label : t('browser_' + action.op));
    }
    counts.set(action.op, (counts.get(action.op) ?? 0) + 1);
  }
  const parts = order.slice(0, summaryLimit).map((op: string, index: number) => {
    const phrase = index === 0 ? phrases.get(op) || '' : lowerFirst(phrases.get(op) || '');
    const count = counts.get(op) ?? 1;
    return count > 1 ? t('browser_repeat').replace('{action}', () => phrase).replace('{n}', String(count)) : phrase;
  });
  if (order.length > summaryLimit) parts.push(t('browser_more').replace('{n}', String(order.length - summaryLimit)));
  return parts.join(t('activity_separator'));
}
