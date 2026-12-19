import { LengthMetrics } from '@kit.ArkUI';
import type { ConversationPhotoRequest, LoadedMessageImage } from '../core/MessageImageGallery';
import { ClientModel } from '../models/ClientModel';
import { AssistantFeedModel } from '../models/AssistantFeed';
import { BoundRow, reconcileBoundRows } from '../models/RowBinding';
import { parseAssistantViewBlocks } from '../models/AssistantView';
import { assistantCardResource } from '../models/AssistantCardLinks';
import { resolveChatEntityNavigation } from '../models/SideSessions';
import { ChatMessage, ResourceRow, Wire } from '../models/Wire';
import { AssistantMessagePart, assistantMessageParts } from '../core/AssistantCardText';
import { AssistantViewCard } from './AssistantViewCard';
import {
  ConversationMarkdownCache,
  extractReplyEntityLinks,
  resolveReplyMarkdownLinks
} from '../core/Markdown';
import type { MarkdownEntityKind, ReplyEntityLinkItem, TodoTitleEntry } from '../core/Markdown';
import { ReplyTranslationEntry } from '../models/ReplyTranslationStore';
import { MarkdownText } from './MarkdownText';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';

@ComponentV2
export struct AssistantMessage {
  @Require @Param model: ClientModel;
  @Require @Param feed: AssistantFeedModel;
  @Require @Param message: ChatMessage;
  @Param active: boolean = false;
  @Param streaming: boolean = false;
  @Param agentTranscript: boolean = false;
  @Param workspaceRoot: string = '';
  @Param mediaWidth: number = 0;
  @Param documents: ConversationMarkdownCache | undefined = undefined;
  @Param translation: ReplyTranslationEntry | undefined = undefined;
  @Param translationVersion: number = 0;
  @Event onEditImage: (image: LoadedMessageImage) => void = () => {};
  @Event onPreview: (request: ConversationPhotoRequest) => void = () => {};
  @Event onOpenFile: (path: string) => void = (_path: string) => {};
  @Event onLink: (address: string) => void = () => {};
  @Event onOpenResource: (row: ResourceRow) => void = () => {};
  @Event onQuoteSelection: (text: string) => void = () => {};
  @Event onCreateTodoSelection: (text: string) => void = () => {};
  @Event onReadAloudSelection: (text: string) => void = () => {};
  @Local parts: BoundRow<AssistantMessagePart>[] = [];
  @Local item: Record<string, Object> = {};
  @Local private entityLinks: ReplyEntityLinkItem[] = [];
  private partsOwner: ClientModel | undefined;
  private partsScope: string = '';
  private sourceText: string = '';
  private partsExtractSlots: boolean = false;
  private lastTodosStamp: string = '';

  private cachedTodos(): TodoTitleEntry[] {
    const out: TodoTitleEntry[] = [];
    const seen = new Set<string>();
    const addEntry = (id: string, title: string, manager: string): void => {
      if (!id || !title) return;
      const key = id + '|' + manager;
      if (seen.has(key)) return;
      seen.add(key);
      out.push({ id, title, manager });
    };
    const modelTodos = this.model.todos || [];
    for (let i = 0; i < modelTodos.length; i++) {
      const row = modelTodos[i];
      addEntry(row.id, row.title, row.manager || '');
    }
    const feedTodos = this.feed.todos || [];
    for (let i = 0; i < feedTodos.length; i++) {
      const row = feedTodos[i];
      addEntry(Wire.text(row, 'id'), Wire.text(row, 'title'), Wire.text(row, 'manager'));
    }
    return out;
  }

  private displayText(): string {
    const t = this.translation;
    const raw = (t && t.visible)
      ? (t.inPlace ? t.translatedMarkdown() : t.bilingualMarkdown())
      : this.message.text;
    const todos = typeof this.cachedTodos === 'function' ? this.cachedTodos() : [];
    if (todos.length === 0 || typeof resolveReplyMarkdownLinks !== 'function') return raw;
    return resolveReplyMarkdownLinks(raw, todos, this.model.selected.manager || this.model.profile.manager);
  }
  private extractsSlots(): boolean {
    const t = this.translation;
    return !!(t && t.visible && !t.inPlace);
  }
  aboutToAppear(): void { this.syncSource(); }
  @Monitor('message', 'model', 'model.profile', 'model.selected', 'model.todos', 'feed.todos', 'translation', 'translationVersion', 'agentTranscript')
  sourceChanged(): void { this.syncSource(); }
  private syncSource(): void {
    const target = this.model.target(), id = this.message.itemId;
    const scope = JSON.stringify([target, id, this.message.ownerTarget, this.agentTranscript ? '1' : '0']);
    const todos: TodoTitleEntry[] = typeof this.cachedTodos === 'function' ? this.cachedTodos() : [];
    const todosStamp = todos.map((e: TodoTitleEntry) => e.id + '=' + e.title + '|' + (e.manager || '')).join('\n');
    const t = this.translation;
    const raw = (t && t.visible)
      ? (t.inPlace ? t.translatedMarkdown() : t.bilingualMarkdown())
      : this.message.text;
    const manager = this.model.selected.manager || this.model.profile.manager;
    const source = (todos.length > 0 && typeof resolveReplyMarkdownLinks === 'function')
      ? resolveReplyMarkdownLinks(raw, todos, manager)
      : raw;
    const extractSlots = this.extractsSlots();
    if (this.partsOwner === this.model && this.partsScope === scope && this.sourceText === source &&
      this.partsExtractSlots === extractSlots && this.lastTodosStamp === todosStamp) {
      return;
    }
    const trusted = !this.agentTranscript && this.model.selected.kind === 'conversation' && this.message.role === 'assistant' && this.message.ownerTarget === target && !!id;
    this.item = Wire.payload(['id', 'item_id', 'kind', 'role', 'text', 'conversation', 'manager'],
      [id, id, 'text', 'assistant', this.message.text, this.model.selected.id, this.model.profile.manager]);
    const parts = trusted ? assistantMessageParts(source, parseAssistantViewBlocks(id, source), tr('assistant_view_unavailable')) :
      [new AssistantMessagePart('text:0', source)];
    this.parts = reconcileBoundRows(this.parts, parts, (part: AssistantMessagePart) => part.id,
      this.partsOwner, this.model, this.partsScope, scope);
    if (typeof extractReplyEntityLinks === 'function') {
      this.entityLinks = extractReplyEntityLinks(raw, todos, manager);
    }
    this.partsOwner = this.model; this.partsScope = scope; this.sourceText = source; this.partsExtractSlots = extractSlots;
    this.lastTodosStamp = todosStamp;
  }
  private entitySymbol(kind: MarkdownEntityKind): Resource {
    if (kind === 'task') return Symbols.calendar;
    if (kind === 'agent') return Symbols.agents;
    if (kind === 'conversation') return Symbols.persona;
    return Symbols.document;
  }
  private fillEntityTitle(row: ResourceRow): void {
    if (!row.title) {
      row.title = tr(row.kind === 'todo' ? 'todos' : row.kind === 'knowledge' ? 'knowledge' : row.kind === 'conversation' ? 'main_chat' : 'agents');
    }
  }
  private openEntityLink(link: ReplyEntityLinkItem): void {
    Haptics.tap();
    if (!this.active || this.message.ownerTarget !== this.model.target()) return;
    const targetManager = link.manager || this.model.selected.manager || this.model.profile.manager;
    const nav = resolveChatEntityNavigation(link.url || link.openAddress, this.model, targetManager);
    if (nav.action === 'jump_message') {
      this.onLink(nav.address);
      return;
    }
    if (nav.action === 'open_resource' && nav.row) {
      this.fillEntityTitle(nav.row);
      this.onOpenResource(nav.row);
      return;
    }
    if (link.openAddress.startsWith('persona://')) {
      this.openResource(link.openAddress);
      return;
    }
    this.onLink(link.url || link.openAddress);
  }
  private openResource(address: string): void {
    if (!this.active || this.message.ownerTarget !== this.model.target()) return;
    const row = assistantCardResource(address, this.model.profile.id, this.model.profile.manager, this.model.sessions.concat(this.model.conversations));
    if (!row) { this.model.error = 'assistant_view_invalid_target'; return; }
    this.fillEntityTitle(row);
    this.onOpenResource(row);
  }
  @Builder entityLinkChip(link: ReplyEntityLinkItem) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph(this.entitySymbol(link.kind))
          .fontSize(String(Tokens.typeSize('caption', false)) + 'vp')
          .fontColor([Colors.reference])
        Text(link.label)
          .fontFamily(link.isCodeLabel ? 'monospace' : undefined)
          .fontSize(Tokens.typeSize('caption', false))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(link.isCodeLabel ? Colors.link : Colors.reference)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .flexShrink(1)
      }
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .borderRadius(Tokens.radiusBadge)
      .backgroundColor(Colors.aiWash)
      .border({ width: Tokens.hairline, color: Colors.divider })
    }
    .constraintSize({ maxWidth: '100%', minHeight: Tokens.touch })
    .padding(0)
    .backgroundColor(Color.Transparent)
    .bindTips(link.hoverId || link.label)
    .accessibilityText(link.label)
    .onClick(() => this.openEntityLink(link))
    .id('chat.reply.entity_link.' + this.message.id + '.' + link.id)
  }
  build() {
    Column({ space: Tokens.gap }) {
      ForEach(this.parts, (part: BoundRow<AssistantMessagePart>, index: number) => {
        if (part.value.cardKey) AssistantViewCard({ model: this.model, feed: this.feed, item: this.item, cardKey: part.value.cardKey,
          active: this.active && this.model.connected, onLink: (address: string) => this.onLink(address), onOpenResource: (address: string) => this.openResource(address) })
        else if (part.value.text) MarkdownText({ streaming:this.streaming && index === this.parts.length - 1, transcript: true, agentTranscript: this.agentTranscript, chatReply: true, documents:this.documents, narration:this.message.narration, text: part.value.text, translation:this.translation, extractTranslationSlots:this.extractsSlots(), mediaModel:this.model, mediaActive:this.active, mediaWidth:this.mediaWidth,
          mediaTarget:this.message.ownerTarget, messageId:this.message.id, onPreview:this.onPreview, onEditImage:this.onEditImage, workspaceRoot:this.workspaceRoot, onOpenFile:(path: string) => this.onOpenFile(path), onLink: (address: string) => this.onLink(address),
          onQuoteSelection: (text: string) => this.onQuoteSelection(text), onCreateTodoSelection: (text: string) => this.onCreateTodoSelection(text),
          onReadAloudSelection: (text: string) => this.onReadAloudSelection(text) })
      }, (part: BoundRow<AssistantMessagePart>) => part.key)
      if (!this.streaming && this.entityLinks.length > 0) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          ForEach(this.entityLinks, (link: ReplyEntityLinkItem) => {
            this.entityLinkChip(link)
          }, (link: ReplyEntityLinkItem) => link.key || (link.url + ':' + link.label))
        }
        .width('100%')
        .id('chat.reply.entity_links.' + this.message.id)
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
