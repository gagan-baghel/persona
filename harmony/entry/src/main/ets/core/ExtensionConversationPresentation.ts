import type {
  ExtensionConversation,
  ExtensionConversationHost,
  ExtensionConversationOrigin
} from './ExtensionConversation.ts';
import { validConversationOrigin } from './ExtensionConversation.ts';

export type ExtensionConversationPresentationMode = 'sheet' | 'page';

export type ExtensionConversationBindingStatus =
  | 'active'
  | 'unbound'
  | 'archived'
  | 'invalidated'
  | 'unsupported';

export interface ExtensionConversationBinding {
  readonly status: ExtensionConversationBindingStatus;
  readonly machine?: string;
  readonly session?: string;
  readonly title?: string;
  readonly suggestedPrompt?: string;
  readonly reason?: string;
}

export interface ExtensionConversationContextSummary {
  readonly title?: string;
  readonly focus?: string;
  readonly included?: readonly string[];
  readonly excluded?: readonly string[];
}

export type ExtensionConversationActionKind = 'sendDraft' | 'startNew' | 'reconnect' | 'retry' | 'openFull';

export interface ExtensionConversationFeedback {
  readonly tone: 'info' | 'error';
  readonly messageKey: string;
}

export interface ExtensionConversationActions {
  readonly sendDraft?: (draft: string, visit: ExtensionConversation) => Promise<ExtensionConversationBinding | void>;
  readonly startNew?: (draft: string, visit: ExtensionConversation) => Promise<ExtensionConversationBinding | void>;
  readonly reconnect?: (draft: string, visit: ExtensionConversation) => Promise<ExtensionConversationBinding | void>;
  readonly retry?: (visit: ExtensionConversation) => Promise<ExtensionConversationBinding | void>;
}

export interface ExtensionConversationPresentationInput {
  readonly supportsSheet: boolean;
  readonly wide: boolean;
  readonly requested?: 'adaptive' | 'panel' | 'sheet' | 'page';
  readonly hostPresentation?: ExtensionConversationPresentationMode;
}

export interface ExtensionConversationHostOptions {
  readonly supportsSheet?: () => boolean;
  readonly isWide?: () => boolean;
  readonly canPresent?: (origin: ExtensionConversationOrigin) => boolean;
  readonly initialBinding?: (visit: ExtensionConversation) => ExtensionConversationBinding;
  readonly resolveBinding?: (visit: ExtensionConversation) => Promise<ExtensionConversationBinding>;
  readonly resolveContext?: (visit: ExtensionConversation) => ExtensionConversationContextSummary | undefined;
  readonly actions?: ExtensionConversationActions;
}

export interface ExtensionConversationSnapshot {
  readonly visible: boolean;
  readonly presentation: ExtensionConversationPresentationMode;
  readonly hasVisit: boolean;
  readonly binding: ExtensionConversationBinding;
  readonly bound: boolean;
  readonly draft: string;
  readonly scopeExpanded: boolean;
  readonly headerTitle: string;
  readonly titleShownInHeader: boolean;
  readonly subtitle: string;
  readonly scopeFocusLead: string;
  readonly includedItems: readonly string[];
  readonly excludedItems: readonly string[];
  readonly busyAction: ExtensionConversationActionKind | '';
  readonly feedback: ExtensionConversationFeedback | undefined;
  readonly canSendDraft: boolean;
  readonly showComposerDock: boolean;
}

const DEFAULT_UNSUPPORTED_BINDING: ExtensionConversationBinding = { status: 'unsupported' };

/**
 * Selects the host-advertised collaboration presentation.
 * Prefers native Sheet on narrow sheet-capable surfaces and falls back to a full-screen page
 * when Sheet is unavailable or on wide / compatibility layouts.
 */
export function resolveHostPresentation(
  supportsSheet: boolean,
  wide: boolean
): ExtensionConversationPresentationMode {
  return supportsSheet && !wide ? 'sheet' : 'page';
}

/**
 * Resolves the effective container mode for an open extension conversation visit.
 */
export function resolveConversationPresentation(
  input: ExtensionConversationPresentationInput
): ExtensionConversationPresentationMode {
  if (!input.supportsSheet || input.wide) return 'page';
  if (input.requested === 'page' || input.hostPresentation === 'page') return 'page';
  return 'sheet';
}

/**
 * Returns true only when a binding carries both an active/archived status and non-empty
 * host-verified machine and logical conversation identifiers.
 */
export function hasBoundExtensionSession(binding: ExtensionConversationBinding): boolean {
  if (binding.status !== 'active' && binding.status !== 'archived') return false;
  return Boolean(binding.machine && binding.machine.trim() && binding.session && binding.session.trim());
}

/**
 * Appends a suggested starter prompt into the current draft without discarding existing text.
 */
export function appendSuggestedStarter(currentDraft: string, suggestion: string): string {
  const clean = suggestion.trim();
  if (!clean) return currentDraft;
  return currentDraft.trim() ? currentDraft.trimEnd() + '\n' + clean : clean;
}

function cleanTextList(items?: readonly string[]): readonly string[] {
  if (!items || items.length === 0) return [];
  const out: string[] = [];
  for (const raw of items) {
    const trimmed = typeof raw === 'string' ? raw.trim() : '';
    if (trimmed) out.push(trimmed);
  }
  return out;
}

/**
 * Normalizes plain-language context summary fields and never synthesizes internal identifiers.
 */
export function sanitizeConversationContext(
  context?: ExtensionConversationContextSummary
): ExtensionConversationContextSummary {
  if (!context) return {};
  const title = typeof context.title === 'string' ? context.title.trim() : '';
  const focus = typeof context.focus === 'string' ? context.focus.trim() : '';
  return {
    title: title || undefined,
    focus: focus || undefined,
    included: cleanTextList(context.included),
    excluded: cleanTextList(context.excluded)
  };
}

function normalizeBinding(binding?: ExtensionConversationBinding): ExtensionConversationBinding {
  if (!binding) return DEFAULT_UNSUPPORTED_BINDING;
  const status = binding.status;
  if (status === 'active' || status === 'archived') {
    const machine = typeof binding.machine === 'string' ? binding.machine.trim() : '';
    const session = typeof binding.session === 'string' ? binding.session.trim() : '';
    const title = typeof binding.title === 'string' ? binding.title.trim() : '';
    if (!machine || !session) return DEFAULT_UNSUPPORTED_BINDING;
    return {
      status,
      machine,
      session,
      title: title || undefined
    };
  }
  if (status === 'unbound') {
    const suggestedPrompt = typeof binding.suggestedPrompt === 'string' ? binding.suggestedPrompt.trim() : '';
    return {
      status: 'unbound',
      suggestedPrompt: suggestedPrompt || undefined
    };
  }
  if (status === 'invalidated') {
    const reason = typeof binding.reason === 'string' ? binding.reason.trim() : '';
    return {
      status: 'invalidated',
      reason: reason || undefined
    };
  }
  const reason = typeof binding.reason === 'string' ? binding.reason.trim() : '';
  return {
    status: 'unsupported',
    reason: reason || undefined
  };
}

class BoundExtensionConversationHost implements ExtensionConversationHost {
  private readonly presenter: ExtensionConversationPresenter;

  constructor(presenter: ExtensionConversationPresenter) {
    this.presenter = presenter;
  }

  get presentation(): ExtensionConversationPresentationMode {
    return this.presenter.hostPresentation();
  }

  available(origin: ExtensionConversationOrigin): boolean {
    return this.presenter.isAvailable(origin);
  }

  open(conversation: ExtensionConversation): boolean {
    return this.presenter.openVisit(conversation);
  }

  close(conversation: ExtensionConversation): void {
    this.presenter.closeVisit(conversation);
  }
}

/**
 * Pure presentation controller for HarmonyOS extension collaboration (C24).
 *
 * Bridges C23's scoped `ExtensionConversation` visit lifecycle to a five-state everyday-user
 * presentation without inheriting side-question semantics or skipping `isCurrent()` /
 * `openBoundSession(machine, session)` verification.
 */
export class ExtensionConversationPresenter {
  private readonly supportsSheetFn: () => boolean;
  private readonly isWideFn: () => boolean;
  private readonly canPresentFn: ((origin: ExtensionConversationOrigin) => boolean) | undefined;
  private readonly initialBindingFn: ((visit: ExtensionConversation) => ExtensionConversationBinding) | undefined;
  private readonly resolveBindingFn: ((visit: ExtensionConversation) => Promise<ExtensionConversationBinding>) | undefined;
  private readonly resolveContextFn: ((visit: ExtensionConversation) => ExtensionConversationContextSummary | undefined) | undefined;
  private actions: ExtensionConversationActions | undefined;

  private visit: ExtensionConversation | undefined = undefined;
  private visible: boolean = false;
  private presentation: ExtensionConversationPresentationMode = 'page';
  private binding: ExtensionConversationBinding = DEFAULT_UNSUPPORTED_BINDING;
  private context: ExtensionConversationContextSummary = {};
  private scopeExpanded: boolean = false;
  private busyAction: ExtensionConversationActionKind | '' = '';
  private feedback: ExtensionConversationFeedback | undefined = undefined;
  private visitSequence: number = 0;
  private bindingSequence: number = 0;
  private readonly listeners: Set<() => void> = new Set();

  readonly host: ExtensionConversationHost;

  constructor(options?: ExtensionConversationHostOptions) {
    this.supportsSheetFn = options?.supportsSheet || ((): boolean => true);
    this.isWideFn = options?.isWide || ((): boolean => false);
    this.canPresentFn = options?.canPresent;
    this.initialBindingFn = options?.initialBinding;
    this.resolveBindingFn = options?.resolveBinding;
    this.resolveContextFn = options?.resolveContext;
    this.actions = options?.actions;
    this.host = new BoundExtensionConversationHost(this);
  }

  hostPresentation(): ExtensionConversationPresentationMode {
    return resolveHostPresentation(this.supportsSheetFn(), this.isWideFn());
  }

  isAvailable(origin: ExtensionConversationOrigin): boolean {
    if (!this.resolveBindingFn || !this.actions?.sendDraft || !validConversationOrigin(origin)) return false;
    return this.canPresentFn ? this.canPresentFn(origin) : true;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return (): void => {
      this.listeners.delete(listener);
    };
  }

  private emit(): void {
    for (const listener of Array.from(this.listeners)) {
      listener();
    }
  }

  private resetInternal(): void {
    this.visitSequence++;
    this.bindingSequence++;
    this.visit = undefined;
    this.visible = false;
    this.binding = DEFAULT_UNSUPPORTED_BINDING;
    this.context = {};
    this.scopeExpanded = false;
    this.busyAction = '';
    this.feedback = undefined;
  }

  private ensureCurrentVisit(): ExtensionConversation | undefined {
    const active = this.visit;
    if (!active) return undefined;
    if (!active.isCurrent()) {
      this.resetInternal();
      this.emit();
      return undefined;
    }
    return active;
  }

  openVisit(visit: ExtensionConversation): boolean {
    if (!visit || !validConversationOrigin(visit.origin) || !visit.isCurrent()) return false;
    if (this.canPresentFn && !this.canPresentFn(visit.origin)) return false;

    const seq = ++this.visitSequence;
    this.bindingSequence++;
    this.visit = visit;
    this.visible = true;
    this.scopeExpanded = false;
    this.busyAction = '';
    this.feedback = undefined;
    this.presentation = resolveConversationPresentation({
      supportsSheet: this.supportsSheetFn(),
      wide: this.isWideFn(),
      requested: visit.intent.presentation,
      hostPresentation: this.hostPresentation()
    });
    this.context = sanitizeConversationContext(this.resolveContextFn ? this.resolveContextFn(visit) : undefined);
    this.binding = normalizeBinding(this.initialBindingFn ? this.initialBindingFn(visit) : DEFAULT_UNSUPPORTED_BINDING);
    this.emit();

    if (this.resolveBindingFn) {
      const resolveSeq = ++this.bindingSequence;
      const resolver = this.resolveBindingFn;
      void resolver(visit)
        .then((resolved: ExtensionConversationBinding) => {
          if (seq !== this.visitSequence || resolveSeq !== this.bindingSequence || this.visit !== visit || !visit.isCurrent()) {
            return;
          }
          this.binding = normalizeBinding(resolved);
          this.feedback = undefined;
          this.emit();
        })
        .catch(() => {
          if (seq !== this.visitSequence || resolveSeq !== this.bindingSequence || this.visit !== visit || !visit.isCurrent()) {
            return;
          }
          this.binding = DEFAULT_UNSUPPORTED_BINDING;
          this.emit();
        });
    }
    return true;
  }

  closeVisit(visit: ExtensionConversation): void {
    if (!visit || this.visit !== visit) return;
    this.resetInternal();
    this.emit();
  }

  /**
   * Visually dismisses the Sheet or full-screen fallback while staying on the same page visit.
   * Keeps `visit.draft` intact so reopening the same object restores the user's draft;
   * C23 `close(visit)` clears the draft when leaving the page, switching objects, or revoking access.
   */
  dismiss(): void {
    if (!this.visit) {
      if (this.visible) {
        this.visible = false;
        this.emit();
      }
      return;
    }
    if (!this.visit.isCurrent()) {
      this.resetInternal();
      this.emit();
      return;
    }
    if (!this.visible && !this.feedback) return;
    this.visible = false;
    this.feedback = undefined;
    this.emit();
  }

  /**
   * Reopens the current visit if still authorized and current on the active page.
   */
  reopen(): boolean {
    const active = this.ensureCurrentVisit();
    if (!active) return false;
    this.presentation = resolveConversationPresentation({
      supportsSheet: this.supportsSheetFn(),
      wide: this.isWideFn(),
      requested: active.intent.presentation,
      hostPresentation: this.hostPresentation()
    });
    this.visible = true;
    this.feedback = undefined;
    this.emit();
    return true;
  }

  syncViewport(): void {
    const active = this.ensureCurrentVisit();
    if (!active) return;
    const next = resolveConversationPresentation({
      supportsSheet: this.supportsSheetFn(),
      wide: this.isWideFn(),
      requested: active.intent.presentation,
      hostPresentation: this.hostPresentation()
    });
    if (next !== this.presentation) {
      this.presentation = next;
      this.emit();
    }
  }

  setDraft(text: string): void {
    const active = this.ensureCurrentVisit();
    if (!active) return;
    if (active.draft === text) return;
    active.draft = text;
    this.emit();
  }

  useSuggestedStarter(suggestion: string): void {
    const active = this.ensureCurrentVisit();
    if (!active) return;
    const next = appendSuggestedStarter(active.draft, suggestion);
    if (next === active.draft) return;
    active.draft = next;
    this.emit();
  }

  toggleScopeDetails(): void {
    if (!this.ensureCurrentVisit()) return;
    this.scopeExpanded = !this.scopeExpanded;
    this.emit();
  }

  setContext(context?: ExtensionConversationContextSummary): void {
    if (!this.ensureCurrentVisit()) return;
    this.context = sanitizeConversationContext(context);
    this.emit();
  }

  setActions(actions?: ExtensionConversationActions): void {
    this.actions = actions;
    this.emit();
  }

  /**
   * Transitions the active visit's binding state without discarding the user's local draft.
   */
  applyBinding(binding: ExtensionConversationBinding): void {
    if (!this.ensureCurrentVisit()) return;
    this.bindingSequence++;
    this.binding = normalizeBinding(binding);
    this.busyAction = '';
    this.feedback = undefined;
    this.emit();
  }

  private async runAction(
    kind: ExtensionConversationActionKind,
    handler: ((visit: ExtensionConversation) => Promise<ExtensionConversationBinding | void>) | undefined,
    unavailableKey: string
  ): Promise<boolean> {
    const active = this.ensureCurrentVisit();
    if (!active || this.busyAction !== '') return false;
    if (!handler) {
      this.feedback = { tone: 'info', messageKey: unavailableKey };
      this.emit();
      return false;
    }

    const seq = this.visitSequence;
    const sentDraft = active.draft;
    this.busyAction = kind;
    this.feedback = undefined;
    this.emit();

    try {
      const next = await handler(active);
      if (seq !== this.visitSequence || this.visit !== active || !active.isCurrent()) {
        if (this.visit === active && !active.isCurrent()) {
          this.resetInternal();
          this.emit();
        }
        return false;
      }
      if (next) {
        this.bindingSequence++;
        const normalized = normalizeBinding(next);
        this.binding = normalized;
        if (kind === 'sendDraft' && normalized.status === 'active' && active.draft === sentDraft) {
          active.draft = '';
        }
      }
      return true;
    } catch (_) {
      if (seq !== this.visitSequence || this.visit !== active || !active.isCurrent()) {
        if (this.visit === active && !active.isCurrent()) {
          this.resetInternal();
          this.emit();
        }
        return false;
      }
      this.feedback = { tone: 'error', messageKey: 'ext_collab_action_failed' };
      return false;
    } finally {
      if (seq === this.visitSequence && this.visit === active) {
        this.busyAction = '';
        this.emit();
      }
    }
  }

  async sendDraft(): Promise<boolean> {
    const active = this.ensureCurrentVisit();
    if (!active || this.binding.status !== 'unbound') return false;
    const trimmed = active.draft.trim();
    if (!trimmed) return false;
    const sendHandler = this.actions?.sendDraft;
    return this.runAction(
      'sendDraft',
      sendHandler ? (visit: ExtensionConversation) => sendHandler(trimmed, visit) : undefined,
      'ext_collab_send_not_connected'
    );
  }

  async startNew(): Promise<boolean> {
    const startHandler = this.actions?.startNew;
    return this.runAction(
      'startNew',
      startHandler ? (visit: ExtensionConversation) => startHandler(visit.draft, visit) : undefined,
      'ext_collab_action_unavailable'
    );
  }

  async reconnect(): Promise<boolean> {
    const reconnectHandler = this.actions?.reconnect;
    return this.runAction(
      'reconnect',
      reconnectHandler ? (visit: ExtensionConversation) => reconnectHandler(visit.draft, visit) : undefined,
      'ext_collab_action_unavailable'
    );
  }

  async retry(): Promise<boolean> {
    const retryHandler = this.actions?.retry || this.resolveBindingFn;
    return this.runAction(
      'retry',
      retryHandler ? (visit: ExtensionConversation) => retryHandler(visit) : undefined,
      'ext_collab_action_unavailable'
    );
  }

  /**
   * Hands off an active or archived bound conversation to the full-screen native Assistant route.
   * Strictly checks `visit.isCurrent()` and delegates to C23's verified `openBoundSession(machine, session)`.
   */
  async openBoundSession(): Promise<boolean> {
    const active = this.ensureCurrentVisit();
    if (!active || this.busyAction !== '' || !hasBoundExtensionSession(this.binding)) return false;

    const seq = this.visitSequence;
    const machine = this.binding.machine!.trim();
    const session = this.binding.session!.trim();
    this.busyAction = 'openFull';
    this.feedback = undefined;
    this.emit();

    try {
      const opened = await active.openBoundSession(machine, session);
      if (seq !== this.visitSequence || this.visit !== active || !active.isCurrent()) {
        if (this.visit === active && !active.isCurrent()) {
          this.resetInternal();
          this.emit();
        }
        return false;
      }
      if (opened) {
        this.visible = false;
        this.feedback = undefined;
        return true;
      }
      this.feedback = { tone: 'error', messageKey: 'ext_collab_open_failed' };
      return false;
    } catch (_) {
      if (seq !== this.visitSequence || this.visit !== active || !active.isCurrent()) {
        if (this.visit === active && !active.isCurrent()) {
          this.resetInternal();
          this.emit();
        }
        return false;
      }
      this.feedback = { tone: 'error', messageKey: 'ext_collab_open_failed' };
      return false;
    } finally {
      if (seq === this.visitSequence && this.visit === active) {
        this.busyAction = '';
        this.emit();
      }
    }
  }

  snapshot(): ExtensionConversationSnapshot {
    const active = this.visit && this.visit.isCurrent() ? this.visit : undefined;
    const bound = active ? hasBoundExtensionSession(this.binding) : false;
    const contextTitle = this.context.title || '';
    const boundTitle = bound && this.binding.title ? this.binding.title : '';
    const headerTitle = contextTitle || boundTitle;
    const titleShownInHeader = Boolean(contextTitle);
    const scopeFocusLead = !titleShownInHeader && contextTitle ? contextTitle : '';
    return {
      visible: Boolean(active && this.visible),
      presentation: this.presentation,
      hasVisit: Boolean(active),
      binding: active ? this.binding : DEFAULT_UNSUPPORTED_BINDING,
      bound,
      draft: active ? active.draft : '',
      scopeExpanded: Boolean(active && this.scopeExpanded),
      headerTitle,
      titleShownInHeader,
      subtitle: active ? (this.context.focus || '') : '',
      scopeFocusLead,
      includedItems: active ? (this.context.included || []) : [],
      excludedItems: active ? (this.context.excluded || []) : [],
      busyAction: active ? this.busyAction : '',
      feedback: active ? this.feedback : undefined,
      canSendDraft: Boolean(this.actions?.sendDraft),
      showComposerDock: Boolean(active && !bound)
    };
  }
}

export function createExtensionConversationPresenter(
  options?: ExtensionConversationHostOptions
): ExtensionConversationPresenter {
  return new ExtensionConversationPresenter(options);
}
