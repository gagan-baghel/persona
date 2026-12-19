import { conversationHeaderBinding, NEW_CHAT_PLACEMENT, TOPICS_PLACEMENT } from '../core/ConversationPlacements';
import type { ConversationHeaderAction, ConversationHeaderLayout } from '../core/ConversationPlacements';
import { PhoneIconButton } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { ConversationTopicsHeaderBadge } from './ConversationTopicsSection';
import type { ChatActionEntry } from './SessionReviewMenu';

export function pinnedConversationActions(layout: ConversationHeaderLayout, collect: () => ChatActionEntry[]): ChatActionEntry[] {
  if (!layout.limit || !layout.pinned.some((id: ConversationHeaderAction) => id !== NEW_CHAT_PLACEMENT)) return [];
  const candidates = collect();
  const pinned: ChatActionEntry[] = [];
  for (const id of layout.pinned) {
    if (id === NEW_CHAT_PLACEMENT) continue;
    const action = candidates.find((item: ChatActionEntry) => conversationHeaderBinding(item.identity || '')?.id === id);
    if (action) pinned.push(action);
  }
  return pinned.slice(0, layout.limit);
}

export function overflowConversationActions(actions: ChatActionEntry[], layout: ConversationHeaderLayout,
  pinned: ChatActionEntry[]): ChatActionEntry[] {
  return actions.filter((item: ChatActionEntry) => {
    const binding = conversationHeaderBinding(item.identity || '');
    if (!binding) return true;
    const visibility = layout.visibility.get(binding.id);
    if (binding.id === NEW_CHAT_PLACEMENT || binding.id === 'core/conversation.share') return visibility === 'more' ||
      (binding.id !== NEW_CHAT_PLACEMENT && visibility === 'pinned' && !pinned.some((entry: ChatActionEntry) => entry.identity === item.identity));
    return visibility !== undefined && visibility !== 'hidden' &&
      !pinned.some((action: ChatActionEntry) => action.identity === item.identity);
  });
}

export function guardConversationLayoutActions(actions: ChatActionEntry[],
  current: () => ChatActionEntry[]): ChatActionEntry[] {
  return actions.map((item: ChatActionEntry): ChatActionEntry => {
    const binding = conversationHeaderBinding(item.identity || '');
    if (!binding) return item;
    return {
      title: item.title, identity: item.identity, group: item.group, symbol: item.symbol,
      action: () => {
        if (current().some((action: ChatActionEntry) => action.identity === item.identity)) item.action();
      }
    };
  });
}

@ComponentV2
export struct ConversationHeaderShortcuts {
  @Require @Param model: ClientModel;
  @Require @Param layout: ConversationHeaderLayout;
  @Require @Param actions: ChatActionEntry[];
  @Require @Param diameter: number;
  @Param showTopicsBadge: boolean = true;
  @Event onTopics: () => void = () => {};
  @Event canRun: (menuID: string) => boolean = () => false;

  @Computed get topicsPinned(): boolean {
    return this.actions.some((item: ChatActionEntry) => conversationHeaderBinding(item.identity || '')?.id === TOPICS_PLACEMENT);
  }

  @Computed get showTopics(): boolean {
    return this.model.selected.kind === 'conversation' && !!(this.model.selected.session || this.model.selected.id) &&
      this.layout.visibility.get(TOPICS_PLACEMENT) !== 'hidden' && (this.showTopicsBadge || this.topicsPinned);
  }

  @Computed get titleButtons(): ChatActionEntry[] {
    return this.actions.filter((item: ChatActionEntry) => conversationHeaderBinding(item.identity || '')?.id !== TOPICS_PLACEMENT);
  }

  @Builder topicsBadge() {
    if (this.showTopics) ConversationTopicsHeaderBadge({
      model: this.model, conversationId: this.model.selected.session || this.model.selected.id,
      pinned: this.topicsPinned,
      onOpen: () => { if (this.showTopics) this.onTopics(); }
    })
  }

  build() {
    // The existing badge can render nothing. Give it no extra row until there are pinned title buttons.
    if (this.titleButtons.length === 0) this.topicsBadge()
    else {
      Row({ space: Tokens.spaceS }) {
        this.topicsBadge()
        ForEach(this.titleButtons, (item: ChatActionEntry) => {
          PhoneIconButton({ symbol: item.symbol || Symbols.document, label: item.title,
            controlDiameter: Math.max(this.diameter, Tokens.touch), identity: 'chat.title.' + item.identity, action: () => {
              if (this.canRun(item.identity || '')) item.action();
            } })
        }, (item: ChatActionEntry) => this.model.scope() + ':' + String(this.model.connectionGeneration()) + ':' +
          this.model.target() + ':' + item.identity + ':' + item.title)
      }.flexShrink(0)
    }
  }
}
