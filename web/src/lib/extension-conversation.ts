import { $defs } from "../../../schema/extension/workspace.schema.json";
import { isObject } from "./extension-ui-read";
import { WORKSPACE_PRESENTATIONS, type ConversationIntent } from "./extension-wire";
import { outcome, type UIActionResult } from "./extension-ui";

const scope = new RegExp($defs.ConversationScopeID.pattern);
const objectRef = new RegExp($defs.WorkspaceObjectRef.pattern);
const contextRef = new RegExp($defs.WorkspaceContextRef.pattern);
const prompt = new RegExp($defs.WorkspacePromptID.pattern);

export function readConversation(result: { conversation?: unknown; open_url?: string; push?: unknown; pop?: boolean }): ConversationIntent | undefined {
  const raw = result.conversation;
  if (result.open_url || result.push || result.pop || !isObject(raw)) return;
  if (Object.keys(raw).some((key) => !Object.hasOwn($defs.ConversationIntent.properties, key))) return;
  if (typeof raw.scope !== "string" || !scope.test(raw.scope) || typeof raw.object_ref !== "string" || !objectRef.test(raw.object_ref)) return;
  if (raw.context_ref !== undefined && (typeof raw.context_ref !== "string" || !contextRef.test(raw.context_ref))) return;
  if (raw.prompt_id !== undefined && (typeof raw.prompt_id !== "string" || !prompt.test(raw.prompt_id))) return;
  if (raw.presentation !== undefined && !WORKSPACE_PRESENTATIONS.some((value) => value === raw.presentation)) return;
  return raw as unknown as ConversationIntent;
}

export function pageOutcome(result: UIActionResult, item?: string, extension?: string): ReturnType<typeof outcome> & { conversation?: ConversationIntent } {
  if (result.conversation === undefined) return outcome(result, item, extension);
  return { view: result.view, items: result.items, toast: result.toast, reload: false, conversation: readConversation(result) };
}

export type ConversationOrigin = { manager: string; extension: string; ui: string };

export interface ConversationContextSummary {
  /** Plain-language title of the item or page being discussed. */
  title?: string;
  /** Optional plain-language focus within the item. */
  focus?: string;
  /** Plain-language items included in this discussion. */
  included?: readonly string[];
  /** Plain-language items kept out of this discussion. */
  excluded?: readonly string[];
}

export type ConversationBinding =
  | { status: "unsupported"; reason?: string }
  | { status: "unbound"; suggestedPrompt?: string }
  | { status: "invalidated"; reason?: string }
  | { status: "active" | "archived"; mid: string; sid: string; title?: string };

export interface ConversationReturnTarget {
  opener?: HTMLElement | null;
  scroll?: { element: HTMLElement; top: number };
}

export interface ExtensionConversationActions {
  /** Sends the initial draft to start a bound discussion from the unbound state. */
  sendDraft?: (draft: string, conversation: ExtensionConversation) => Promise<ConversationBinding | void>;
  /** Starts a fresh discussion from an archived or invalidated state. */
  startNew?: (draft: string, conversation: ExtensionConversation) => Promise<ConversationBinding | void>;
  /** Reconnects an invalidated discussion while preserving the user's draft. */
  reconnect?: (draft: string, conversation: ExtensionConversation) => Promise<ConversationBinding | void>;
  /** Retries resolving or loading the discussion from an unsupported or failed state. */
  retry?: (conversation: ExtensionConversation) => Promise<ConversationBinding | void>;
}

export interface ExtensionConversationOptions {
  binding?: ConversationBinding;
  context?: ConversationContextSummary;
  actions?: ExtensionConversationActions;
  returnTarget?: ConversationReturnTarget;
}

export function hasBoundConversation(
  binding: ConversationBinding,
): binding is Extract<ConversationBinding, { status: "active" | "archived" }> {
  return (binding.status === "active" || binding.status === "archived") && Boolean(binding.mid && binding.sid);
}

function nearestScrollContainer(from: Element | null): HTMLElement | null {
  if (typeof document === "undefined") return null;
  for (let node = from instanceof HTMLElement ? from : from?.parentElement ?? null; node; node = node.parentElement) {
    if (node.closest?.("[data-side-panel]")) continue;
    const style = typeof getComputedStyle === "function" ? getComputedStyle(node) : null;
    const overflowY = style?.overflowY;
    if ((overflowY === "auto" || overflowY === "scroll" || overflowY === "overlay") && node.scrollHeight >= node.clientHeight) {
      return node;
    }
    if (node.scrollTop > 0) return node;
  }
  const main = document.querySelector<HTMLElement>("main");
  if (main) {
    for (const candidate of [main, ...main.querySelectorAll<HTMLElement>("[class*='overflow-y-auto'], [data-extension-scroll]")]) {
      if (candidate.scrollTop > 0) return candidate;
    }
    return main;
  }
  return document.scrollingElement instanceof HTMLElement ? document.scrollingElement : null;
}

/** Snapshots the focused trigger and reading scroll position before an async action disables or obscures the page. */
export function captureReturnTarget(source?: Element | null): ConversationReturnTarget {
  if (typeof document === "undefined") return {};
  const active = source ?? document.activeElement;
  const opener = active instanceof HTMLElement && active !== document.body && !active.closest?.("[data-side-panel]")
    ? active
    : null;
  const scroller = nearestScrollContainer(opener);
  return {
    opener,
    scroll: scroller ? { element: scroller, top: scroller.scrollTop } : undefined,
  };
}

export class ExtensionConversation {
  readonly key: string;
  private snapshot: { draft: string; binding: ConversationBinding };
  private context?: ConversationContextSummary;
  private actions?: ExtensionConversationActions;
  private returnTarget?: ConversationReturnTarget;
  private generation = 0;
  private listeners = new Set<() => void>();

  constructor(
    readonly origin: ConversationOrigin,
    readonly intent: ConversationIntent,
    previous?: ExtensionConversation,
    options?: ExtensionConversationOptions,
  ) {
    this.key = JSON.stringify([origin.manager, origin.extension, origin.ui, intent.scope, intent.object_ref]);
    this.snapshot = {
      draft: previous?.key === this.key ? previous.snapshot.draft : "",
      binding: options?.binding ?? { status: "unsupported" },
    };
    this.context = options?.context;
    this.actions = options?.actions;
    this.returnTarget = options?.returnTarget;
  }

  getSnapshot = () => this.snapshot;
  getContext = () => this.context;
  getActions = () => this.actions;
  getReturnTarget = () => this.returnTarget;

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  private update(change: Partial<typeof this.snapshot>) {
    this.snapshot = { ...this.snapshot, ...change };
    this.listeners.forEach((listener) => listener());
  }

  setDraft = (draft: string) => this.update({ draft });

  setContext = (context: ConversationContextSummary | undefined) => {
    this.context = context;
    this.update({});
  };

  setActions = (actions: ExtensionConversationActions | undefined) => {
    this.actions = actions;
    this.update({});
  };

  setReturnTarget = (returnTarget: ConversationReturnTarget | undefined) => {
    this.returnTarget = returnTarget;
  };

  applyBinding = (binding: ConversationBinding) => {
    ++this.generation;
    this.update({ binding });
  };

  async resolve(lookup: (origin: ConversationOrigin, intent: ConversationIntent) => Promise<ConversationBinding>) {
    const request = ++this.generation;
    const binding = await lookup(this.origin, this.intent);
    if (request === this.generation) this.update({ binding });
  }
}
