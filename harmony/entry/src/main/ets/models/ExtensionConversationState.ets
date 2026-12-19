import type { ExtensionConversationHost } from '../core/ExtensionConversation';
import type {
  ExtensionConversationActionKind,
  ExtensionConversationActions,
  ExtensionConversationBinding,
  ExtensionConversationContextSummary,
  ExtensionConversationFeedback,
  ExtensionConversationHostOptions,
  ExtensionConversationPresentationMode
} from '../core/ExtensionConversationPresentation';
import { ExtensionConversationPresenter } from '../core/ExtensionConversationPresentation';

/**
 * ArkUI V2 reactive wrapper around `ExtensionConversationPresenter`.
 * Keeps all state transitions and lifecycle fences inside the pure core presenter
 * while exposing `@Trace` fields for `ExtensionConversationSheet` and `Index.ets`.
 */
@ObservedV2
export class ExtensionConversationState {
  @Trace visible: boolean = false;
  @Trace presentation: ExtensionConversationPresentationMode = 'page';
  @Trace hasVisit: boolean = false;
  @Trace binding: ExtensionConversationBinding = { status: 'unsupported' };
  @Trace bound: boolean = false;
  @Trace draft: string = '';
  @Trace scopeExpanded: boolean = false;
  @Trace headerTitle: string = '';
  @Trace titleShownInHeader: boolean = false;
  @Trace subtitle: string = '';
  @Trace scopeFocusLead: string = '';
  @Trace includedItems: string[] = [];
  @Trace excludedItems: string[] = [];
  @Trace busyAction: ExtensionConversationActionKind | '' = '';
  @Trace feedback: ExtensionConversationFeedback | undefined = undefined;
  @Trace canSendDraft: boolean = false;
  @Trace showComposerDock: boolean = false;
  @Trace revision: number = 0;

  readonly presenter: ExtensionConversationPresenter;
  private unsubscribe: (() => void) | undefined;

  constructor(options?: ExtensionConversationHostOptions) {
    this.presenter = new ExtensionConversationPresenter(options);
    this.unsubscribe = this.presenter.subscribe(() => this.syncFromPresenter());
    this.syncFromPresenter();
  }

  get host(): ExtensionConversationHost {
    return this.presenter.host;
  }

  private syncFromPresenter(): void {
    const snap = this.presenter.snapshot();
    this.visible = snap.visible;
    this.presentation = snap.presentation;
    this.hasVisit = snap.hasVisit;
    this.binding = snap.binding;
    this.bound = snap.bound;
    this.draft = snap.draft;
    this.scopeExpanded = snap.scopeExpanded;
    this.headerTitle = snap.headerTitle;
    this.titleShownInHeader = snap.titleShownInHeader;
    this.subtitle = snap.subtitle;
    this.scopeFocusLead = snap.scopeFocusLead;
    this.includedItems = snap.includedItems.slice();
    this.excludedItems = snap.excludedItems.slice();
    this.busyAction = snap.busyAction;
    this.feedback = snap.feedback;
    this.canSendDraft = snap.canSendDraft;
    this.showComposerDock = snap.showComposerDock;
    this.revision++;
  }

  dismiss(): void { this.presenter.dismiss(); }
  reopen(): boolean { return this.presenter.reopen(); }
  syncViewport(): void { this.presenter.syncViewport(); }
  setDraft(text: string): void { this.presenter.setDraft(text); }
  useSuggestedStarter(suggestion: string): void { this.presenter.useSuggestedStarter(suggestion); }
  toggleScopeDetails(): void { this.presenter.toggleScopeDetails(); }
  setContext(context?: ExtensionConversationContextSummary): void { this.presenter.setContext(context); }
  setActions(actions?: ExtensionConversationActions): void { this.presenter.setActions(actions); }
  applyBinding(binding: ExtensionConversationBinding): void { this.presenter.applyBinding(binding); }
  sendDraft(): Promise<boolean> { return this.presenter.sendDraft(); }
  startNew(): Promise<boolean> { return this.presenter.startNew(); }
  reconnect(): Promise<boolean> { return this.presenter.reconnect(); }
  retry(): Promise<boolean> { return this.presenter.retry(); }
  openBoundSession(): Promise<boolean> { return this.presenter.openBoundSession(); }

  dispose(): void {
    if (this.unsubscribe) {
      this.unsubscribe();
      this.unsubscribe = undefined;
    }
    this.presenter.dismiss();
  }
}
