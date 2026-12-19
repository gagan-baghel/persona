import { i18n } from '@kit.LocalizationKit';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  CONVERSATION_TOPICS_FEATURE,
  TOPIC_RESOLUTION_MAX_CHARS,
  canJumpTopicSource,
  canResolveTopicDirectly,
  formatTopicUpdatedWhen,
  isTopicPendingDelivery,
  validTopicResolutionNote
} from '../core/ConversationTopics';
import type {
  ConversationTopic,
  ConversationTopicBoard,
  ConversationTopicLabels
} from '../core/ConversationTopics';
import { ClientModel } from '../models/ClientModel';
import { ConversationTopicsCell, conversationTopicsStore } from '../models/ConversationTopicsStore';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ConversationTopicsHeaderBadge {
  @Require @Param model: ClientModel;
  @Require @Param conversationId: string;
  @Param pinned: boolean = false;
  @Event onOpen: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;

  private groupId(): string {
    return this.model.profile.id || (this.model.demo ? 'demo' : '');
  }

  private get cell(): ConversationTopicsCell {
    return conversationTopicsStore.cell(this.groupId(), this.conversationId);
  }

  aboutToAppear(): void {
    this.triggerLoad();
  }

  @Monitor('conversationId', 'model.profile', 'model.connected', 'model.features')
  scopeChanged(): void {
    this.triggerLoad();
  }

  private triggerLoad(): void {
    if (!this.conversationId) return;
    void conversationTopicsStore.load(this.model, this.conversationId, true);
  }

  private badgeDiameter(): number {
    return this.env.isCompactSlab ? 38 : Tokens.controlBar;
  }

  build() {
    if (this.pinned || this.cell.badge.shown) {
      Stack({ alignContent: Alignment.TopEnd }) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.list_bullet'))
            .fontSize('17vp')
            .fontColor([this.cell.badge.needsAction > 0 ? Colors.needs : Colors.link])
        }
        .width(this.badgeDiameter())
        .height(this.badgeDiameter())
        .padding(0)
        .responseRegion(ButtonStyles.touchRegion(this.badgeDiameter()))
        .backgroundColor(Colors.styleID === 'glass' ? Colors.elevatedGlass : Colors.surface)
        .backgroundBlurStyle(Colors.styleID === 'glass' ? BlurStyle.COMPONENT_THICK : BlurStyle.NONE)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.floatingBorder(this.env.dark),
          radius: this.badgeDiameter() / 2
        })
        .shadow(PhoneStyle.floatingElevation(this.env.dark))
        .accessibilityText(
          this.cell.badge.needsAction > 0
            ? tr('topics_badge_needs_action').replace('{count}', String(this.cell.badge.needsAction))
            : tr('topics_title')
        )
        .onClick(() => {
          Haptics.tap();
          this.onOpen();
        })
        .id('chat.topics.badge')
        if (this.cell.badge.needsAction > 0) {
          Text(this.cell.badge.needsAction > 99 ? '99+' : String(this.cell.badge.needsAction))
            .fontSize(this.env.isCompactSlab ? 10 : 11)
            .minFontScale(Tokens.typeMinScale('badge'))
            .maxFontScale(Tokens.typeMaxScale('badge'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.onAction)
            .textAlign(TextAlign.Center)
            .maxLines(1)
            .constraintSize({ minWidth: 16, minHeight: 16 })
            .padding({ left: 4, right: 4 })
            .borderRadius(9)
            .backgroundColor(Colors.needs)
            .border({ width: 1.5, color: Colors.canvas, radius: 9 })
            .offset({ x: 2, y: -2 })
            .hitTestBehavior(HitTestMode.None)
            .accessibilityLevel('no')
        } else {
          Circle()
            .width(8)
            .height(8)
            .fill(Colors.unread)
            .stroke(Colors.canvas)
            .strokeWidth(1.5)
            .hitTestBehavior(HitTestMode.None)
            .accessibilityLevel('no')
        }
      }
      .flexShrink(0)
    }
  }
}

@ComponentV2
export struct ConversationTopicsSection {
  @Require @Param model: ClientModel;
  @Require @Param conversationId: string;
  @Param embedded: boolean = false;
  @Event onJumpMessage: (itemId: string) => void = () => {};
  @Event onOpenTodo: (todo: ResourceRow) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private addOpen: boolean = false;
  @Local private addTitle: string = '';
  @Local private addResolved: boolean = false;
  @Local private addResolution: string = '';
  @Local private addBusy: boolean = false;
  @Local private resolvingTopic: ConversationTopic | null = null;
  @Local private resolveResolution: string = '';
  @Local private resolveBusy: boolean = false;
  @Local private resolveError: string = '';
  private mounted: boolean = false;
  private formSeq: number = 0;
  private formScope: string = '';

  private resetForms(): void {
    this.formSeq++;
    this.resolvingTopic = null;
    this.resolveResolution = '';
    this.resolveError = '';
    this.resolveBusy = false;
    this.addOpen = false;
    this.addTitle = '';
    this.addResolved = false;
    this.addResolution = '';
    this.addBusy = false;
  }

  private topicLocale(): string {
    return this.model.language === 'default' ? i18n.getSystemLanguage() : this.model.language;
  }

  private topicWhenText(topic: ConversationTopic): string {
    return formatTopicUpdatedWhen(topic.updatedAt, this.topicLocale());
  }

  private topicTooltipText(topic: ConversationTopic): string {
    const parts: string[] = [];
    if (topic.resolution.trim()) parts.push(topic.resolution.trim());
    const when = this.topicWhenText(topic);
    if (when) parts.push(when);
    return parts.join(' · ');
  }

  private groupId(): string {
    return this.model.profile.id || (this.model.demo ? 'demo' : '');
  }

  private get cell(): ConversationTopicsCell {
    return conversationTopicsStore.cell(this.groupId(), this.conversationId);
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.formScope = this.groupId() + ':' + this.conversationId;
    if (this.conversationId) {
      void conversationTopicsStore.load(this.model, this.conversationId, false);
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.resetForms();
  }

  @Monitor('conversationId', 'model.profile', 'model.connected', 'model.features')
  conversationChanged(): void {
    const nextScope = this.groupId() + ':' + this.conversationId;
    if (nextScope !== this.formScope) {
      this.formScope = nextScope;
      this.resetForms();
    }
    if (this.conversationId) {
      void conversationTopicsStore.load(this.model, this.conversationId, false);
    }
  }

  private summaryLine(board: ConversationTopicBoard, labels: ConversationTopicLabels): string {
    const parts: string[] = [];
    if (board.counts.needsAction > 0) {
      parts.push(String(board.counts.needsAction) + ' ' + (labels.needsAction || tr('topics_needs_action')));
    }
    if (board.counts.handedOff > 0) {
      parts.push(String(board.counts.handedOff) + ' ' + (labels.handedOff || tr('topics_handed_off')));
    }
    if (board.counts.resolved > 0) {
      parts.push(String(board.counts.resolved) + ' ' + (labels.resolved || tr('topics_resolved')));
    }
    if (parts.length > 0) return parts.join(' · ');
    if (!board.persistent && board.freshness === 'fresh') {
      return labels.fresh || tr('topics_fresh');
    }
    return '';
  }

  private freshnessBanner(board: ConversationTopicBoard, labels: ConversationTopicLabels): string {
    if (board.freshness === 'stale') return labels.stale || tr('topics_stale');
    if (board.freshness === 'incomplete') return labels.incomplete || tr('topics_incomplete');
    if (board.freshness === 'error') return labels.error || tr('topics_error');
    if (board.freshness === 'unavailable') return labels.unavailable || tr('topics_unavailable');
    if (board.freshness === 'unknown' && (board.topics.length > 0 || board.goal)) {
      return labels.unknown || tr('topics_unknown');
    }
    return '';
  }

  private todoBadgeLabel(topic: ConversationTopic): string {
    const proj = topic.todo;
    if (!proj) return tr('topics_todo_unknown');
    if (proj.state === 'missing') return tr('topics_todo_unavailable');
    if (proj.state !== 'available' || !proj.summary) return tr('topics_todo_unknown');
    if (proj.summary.reason === 'failed_start') return tr('topics_todo_failed_start');
    if (proj.summary.reason === 'canceled') return tr('topics_todo_canceled');
    const phase = proj.summary.phase;
    if (phase === 'needs_you') return tr('needs_you');
    if (phase === 'working') return tr('working');
    if (phase === 'waiting') return tr('todo_state_working');
    if (phase === 'ready') return tr('agent_group_just_finished');
    if (phase === 'done') return tr('done');
    return tr('todos');
  }

  private openTodoRow(todoId: string): void {
    if (!todoId) return;
    const found = this.model.todos.find((t: ResourceRow) => t.id === todoId);
    const base = found || new ResourceRow(todoId, '', 'todo');
    const row = new ResourceRow(base.id, base.title, base.kind);
    row.detail = base.detail;
    row.state = base.state;
    row.group = base.group || this.model.profile.id;
    row.machine = base.machine;
    row.session = base.session;
    row.path = base.path;
    row.manager = base.manager || this.model.profile.manager;
    row.raw = base.raw;
    this.onClose();
    this.onOpenTodo(row);
  }

  private confirmDeleteTopic(topic: ConversationTopic): void {
    this.getUIContext().showAlertDialog({
      title: tr('topics_delete_title'),
      message: topic.title,
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('delete'),
        action: () => {
          void conversationTopicsStore.deleteTopic(this.model, this.conversationId, topic);
        }
      }
    });
  }

  @Builder
  topicMenu(topic: ConversationTopic) {
    Menu() {
      if (canJumpTopicSource(topic)) {
        MenuItem({ content: tr('topics_view_message') })
          .onClick(() => {
            Haptics.tap();
            this.onClose();
            this.onJumpMessage(topic.sourceItemId);
          })
          .id('overview.topics.source.' + topic.id)
      }
      if (topic.todoId) {
        MenuItem({ content: tr('topics_open_todo') })
          .onClick(() => {
            Haptics.tap();
            this.openTodoRow(topic.todoId);
          })
          .id('overview.topics.todo.' + topic.id)
      }
      if (topic.status === 'resolved') {
        MenuItem({ content: tr('topics_reopen') })
          .onClick(() => {
            Haptics.tap();
            void conversationTopicsStore.reopenTopic(this.model, this.conversationId, topic);
          })
      } else {
        MenuItem({ content: tr('topics_mark_resolved') })
          .onClick(() => {
            Haptics.tap();
            if (canResolveTopicDirectly(topic)) {
              void conversationTopicsStore.resolveTopic(this.model, this.conversationId, topic, topic.resolution);
            } else {
              this.resolveError = '';
              this.resolveResolution = '';
              this.resolvingTopic = topic;
            }
          })
      }
      MenuItem({ content: tr('delete') })
        .onClick(() => {
          Haptics.tap();
          this.confirmDeleteTopic(topic);
        })
    }
  }

  @Builder
  topicRow(topic: ConversationTopic, labels: ConversationTopicLabels) {
    Row({ space: Tokens.spaceM }) {
      Circle()
        .width(8)
        .height(8)
        .fill(
          topic.status === 'needs_action'
            ? Colors.needs
            : topic.status === 'handed_off'
              ? Colors.working
              : topic.status === 'resolved'
                ? Colors.secondary
                : Colors.tertiary
        )
        .margin({ top: 6 })
        .accessibilityLevel('no')

      Column({ space: Tokens.spaceXs }) {
        Text(topic.title)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(topic.status === 'needs_action' ? FontWeight.Bold : FontWeight.Medium)
          .fontColor(topic.status === 'resolved' ? Colors.secondary : Colors.ink)
          .maxLines(3)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')

        if (topic.resolution) {
          Text(topic.resolution)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        }

        if (this.topicWhenText(topic)) {
          Text(this.topicWhenText(topic))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.tertiary)
            .width('100%')
            .id('overview.topics.when.' + topic.id)
        }

        if (isTopicPendingDelivery(topic) || topic.todoId || canJumpTopicSource(topic)) {
          Row({ space: Tokens.spaceS }) {
            if (isTopicPendingDelivery(topic)) {
              PersonaStatusPill({
                tone: 'working',
                label: labels.pendingDelivery || tr('topics_pending_delivery')
              })
            }
            if (topic.todoId) {
              Button({ type: ButtonType.Capsule }) {
                Text(this.todoBadgeLabel(topic))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.link)
                  .maxLines(1)
              }
              .constraintSize({ minHeight: 28 })
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
              .backgroundColor(Colors.selection)
              .onClick(() => {
                Haptics.tap();
                this.openTodoRow(topic.todoId);
              })
              .id('overview.topics.todo.btn.' + topic.id)
            }
            if (canJumpTopicSource(topic)) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr('topics_view_message'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .maxLines(1)
              }
              .constraintSize({ minHeight: 28 })
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
              .backgroundColor(Colors.control)
              .onClick(() => {
                Haptics.tap();
                this.onClose();
                this.onJumpMessage(topic.sourceItemId);
              })
              .id('overview.topics.source.btn.' + topic.id)
            }
          }
          .width('100%')
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      Button({ type: ButtonType.Circle }) {
        Image(Symbols.more)
          .width(16)
          .height(16)
          .fillColor(Colors.secondary)
      }
      .width(Tokens.controlBar)
      .height(Tokens.controlBar)
      .padding(0)
      .backgroundColor(Color.Transparent)
      .enabled(!this.cell.mutating)
      .accessibilityText(tr('more'))
      .bindMenu(this.topicMenu(topic))
      .id('overview.topics.menu.' + topic.id)
    }
    .width('100%')
    .alignItems(VerticalAlign.Top)
    .padding({ left: Tokens.spaceL, right: Tokens.spaceM, top: Tokens.spaceM, bottom: Tokens.spaceM })
    .bindTips(this.topicTooltipText(topic))
    .id('overview.topics.row.' + topic.id)
  }

  @Builder
  topicGroup(title: string, items: ConversationTopic[], labels: ConversationTopicLabels) {
    if (items.length > 0) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: title + ' · ' + String(items.length) })
        Column() {
          ForEach(items, (topic: ConversationTopic, index: number) => {
            if (index > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            this.topicRow(topic, labels)
          }, (topic: ConversationTopic) => topic.id + ':' + topic.status + ':' + topic.updatedAt + ':' + topic.resolution)
        }
        .width('100%')
        .backgroundColor(Colors.sheetCard)
        .borderRadius(Tokens.radiusCard)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
        .clip(true)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder
  addTopicForm() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('topics_add_title'),
        closeIdentity: 'overview.topics.add.close',
        onClose: () => { this.addOpen = false; }
      })
      Column({ space: Tokens.spaceM }) {
        TextInput({ text: this.addTitle, placeholder: tr('topics_add_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((v: string) => this.addTitle = v)
          .id('overview.topics.add.title')

        Row({ space: Tokens.spaceS }) {
          Button(tr('topics_needs_action'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontColor(!this.addResolved ? Colors.onAction : Colors.ink)
            .backgroundColor(!this.addResolved ? Colors.action : Colors.control)
            .onClick(() => { this.addResolved = false; })
          Button(tr('topics_resolved'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontColor(this.addResolved ? Colors.onAction : Colors.ink)
            .backgroundColor(this.addResolved ? Colors.action : Colors.control)
            .onClick(() => { this.addResolved = true; })
        }
        .width('100%')

        if (this.addResolved) {
          TextInput({ text: this.addResolution, placeholder: tr('topics_outcome_placeholder') })
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .constraintSize({ minHeight: Tokens.controlTouch })
            .maxLength(TOPIC_RESOLUTION_MAX_CHARS)
            .onChange((v: string) => this.addResolution = v)
            .id('overview.topics.add.outcome')
          Text(tr('topics_resolve_note_required'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(validTopicResolutionNote(this.addResolution) ? Colors.secondary : Colors.danger)
            .width('100%')
            .id('overview.topics.add.outcome_hint')
        }

        if (this.cell.actionError) {
          Text(trError(this.cell.actionError))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .id('overview.topics.add.error')
        }

        Button(tr('add'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary)
          .width('100%')
          .enabled(!this.addBusy && !!this.addTitle.trim() && (!this.addResolved || validTopicResolutionNote(this.addResolution)))
          .onClick(() => {
            if (this.addBusy) return;
            const seq = ++this.formSeq;
            const targetConv = this.conversationId;
            const targetGroup = this.groupId();
            const title = this.addTitle;
            const resolved = this.addResolved;
            const resolution = this.addResolution;
            this.addBusy = true;
            void conversationTopicsStore.addTopic(this.model, targetConv, title, resolved, resolution)
              .then((ok: boolean) => {
                if (!this.mounted || seq !== this.formSeq || targetConv !== this.conversationId || targetGroup !== this.groupId()) {
                  return;
                }
                this.addBusy = false;
                if (ok) {
                  this.addOpen = false;
                  this.addTitle = '';
                  this.addResolved = false;
                  this.addResolution = '';
                }
              });
          })
          .id('overview.topics.add.submit')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceXl })
    }
    .width('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  @Builder
  resolveTopicForm() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('topics_resolve_title'),
        closeIdentity: 'overview.topics.resolve.close',
        onClose: () => {
          this.resolvingTopic = null;
          this.resolveError = '';
        }
      })
      Column({ space: Tokens.spaceM }) {
        if (this.resolvingTopic) {
          Text(this.resolvingTopic.title)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
        }
        Row({ space: Tokens.spaceS }) {
          Button(tr('topics_outcome_completed'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .onClick(() => {
              this.resolveResolution = tr('topics_outcome_completed');
              this.resolveError = '';
            })
          Button(tr('topics_outcome_declined'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .onClick(() => {
              this.resolveResolution = tr('topics_outcome_declined');
              this.resolveError = '';
            })
        }
        .width('100%')

        TextInput({ text: this.resolveResolution, placeholder: tr('topics_outcome_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.controlTouch })
          .maxLength(TOPIC_RESOLUTION_MAX_CHARS)
          .onChange((v: string) => {
            this.resolveResolution = v;
            if (this.resolveError) this.resolveError = '';
          })
          .id('overview.topics.resolve.outcome')

        Text(tr('topics_resolve_note_required'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')
          .id('overview.topics.resolve.required_hint')

        if (this.resolveError || this.cell.actionError) {
          Text(trError(this.resolveError || this.cell.actionError))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .id('overview.topics.resolve.error')
        }

        Button(tr('save'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary)
          .width('100%')
          .enabled(!this.resolveBusy && validTopicResolutionNote(this.resolveResolution) && !!this.resolvingTopic)
          .onClick(() => {
            const target = this.resolvingTopic;
            const res = this.resolveResolution;
            if (!target || this.resolveBusy || !validTopicResolutionNote(res)) {
              this.resolveError = 'topics_resolve_note_required';
              return;
            }
            const seq = ++this.formSeq;
            const targetConv = this.conversationId;
            const targetGroup = this.groupId();
            this.resolveBusy = true;
            this.resolveError = '';
            void conversationTopicsStore.resolveTopic(this.model, targetConv, target, res)
              .then((ok: boolean) => {
                if (!this.mounted || seq !== this.formSeq || targetConv !== this.conversationId || targetGroup !== this.groupId()) {
                  return;
                }
                this.resolveBusy = false;
                if (ok) {
                  this.resolvingTopic = null;
                  this.resolveResolution = '';
                  this.resolveError = '';
                } else {
                  this.resolveError = this.cell.actionError || 'failed';
                }
              });
          })
          .id('overview.topics.resolve.submit')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceXl })
    }
    .width('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  build() {
    Column() {
      Column({ space: Tokens.spaceM }) {
      if (!this.embedded) {
        PersonaSheetHeader({
          title: tr('topics_title'),
          closeIdentity: 'overview.topics.close',
          onClose: () => this.onClose()
        })
      }

      if (this.cell.state === 'loading') {
        Row() {
          LoadingProgress().width(Tokens.controlCompact).height(Tokens.controlCompact).color(Colors.link)
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .padding(Tokens.spaceL)
      } else if (this.cell.state === 'unavailable') {
        Text(this.cell.actionError || tr('topics_unavailable'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceL)
          .id('overview.topics.unavailable')
      } else if (this.cell.state === 'unknown') {
        Row({ space: Tokens.spaceS }) {
          Text(trError(this.cell.actionError || 'topics_unknown'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
          Button(tr('retry'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontColor(Colors.link)
            .backgroundColor(Colors.control)
            .onClick(() => { void conversationTopicsStore.load(this.model, this.conversationId, false); })
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .id('overview.topics.unknown')
      } else if (this.cell.state === 'ready' && this.cell.board) {
        Scroll() {
          Column({ space: Tokens.spaceM }) {
            Row({ space: Tokens.spaceS }) {
              Column({ space: Tokens.spaceXs }) {
                if (this.cell.board.goal) {
                  Text(this.cell.board.goal)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .width('100%')
                }
                if (this.summaryLine(this.cell.board, this.cell.labels)) {
                  Text(this.summaryLine(this.cell.board, this.cell.labels))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(this.cell.board.counts.needsAction > 0 ? Colors.needs : Colors.secondary)
                    .width('100%')
                    .id('overview.topics.summary')
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Button({ type: ButtonType.Circle }) {
                if (this.cell.refreshing) {
                  LoadingProgress().width(18).height(18).color(Colors.link)
                } else {
                  SymbolGlyph($r('sys.symbol.arrow_clockwise')).fontSize('17vp').fontColor([Colors.ink])
                }
              }
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .backgroundColor(Colors.control)
              .enabled(!this.cell.refreshing && !this.cell.mutating)
              .accessibilityText(tr('refresh'))
              .onClick(() => {
                Haptics.tap();
                void conversationTopicsStore.refresh(this.model, this.conversationId);
              })
              .id('overview.topics.refresh')

              Button({ type: ButtonType.Circle }) {
                SymbolGlyph(Symbols.plus).fontSize('17vp').fontColor([Colors.ink])
              }
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .backgroundColor(Colors.control)
              .enabled(!this.cell.mutating)
              .accessibilityText(tr('topics_add_title'))
              .onClick(() => {
                Haptics.tap();
                this.addOpen = true;
              })
              .id('overview.topics.add')
            }
            .width('100%')

            if (this.freshnessBanner(this.cell.board, this.cell.labels)) {
              Row({ space: Tokens.spaceS }) {
                Text(this.freshnessBanner(this.cell.board, this.cell.labels))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(this.cell.board.freshness === 'error' ? Colors.danger : Colors.working)
                  .layoutWeight(1)
                if (this.cell.board.freshness !== 'unavailable' && !this.cell.refreshing) {
                  Button(tr('refresh'), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                    .fontColor(Colors.link)
                    .backgroundColor(Colors.control)
                    .onClick(() => { void conversationTopicsStore.refresh(this.model, this.conversationId); })
                }
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .id('overview.topics.freshness')
            }

            if (this.cell.actionError) {
              Row({ space: Tokens.spaceS }) {
                Text(trError(this.cell.actionError))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
                Button(tr('close'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                  .fontColor(Colors.ink)
                  .backgroundColor(Colors.control)
                  .onClick(() => { conversationTopicsStore.dismissError(this.groupId(), this.conversationId); })
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusCard)
              .id('overview.topics.error')
            }

            this.topicGroup(
              this.cell.labels.needsAction || tr('topics_needs_action'),
              this.cell.grouped.needsAction,
              this.cell.labels
            )
            this.topicGroup(
              this.cell.labels.handedOff || tr('topics_handed_off'),
              this.cell.grouped.handedOff,
              this.cell.labels
            )
            this.topicGroup(
              this.cell.labels.resolved || tr('topics_resolved'),
              this.cell.grouped.resolved,
              this.cell.labels
            )
            this.topicGroup(
              tr('topics_other'),
              this.cell.grouped.other,
              this.cell.labels
            )
          }
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceXl })
        }
        .width('100%')
        .layoutWeight(1)
      } else {
        Column({ space: Tokens.spaceM }) {
          if (this.cell.board?.goal) {
            Text(this.cell.board.goal)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .width('100%')
          }
          Text(tr('topics_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
          Row({ space: Tokens.spaceS }) {
            Button(tr('refresh'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .fontColor(Colors.link)
              .backgroundColor(Colors.control)
              .enabled(!this.cell.refreshing && !this.cell.mutating)
              .onClick(() => {
                Haptics.tap();
                if (this.cell.state === 'empty') {
                  void conversationTopicsStore.refresh(this.model, this.conversationId);
                } else {
                  void conversationTopicsStore.load(this.model, this.conversationId, false);
                }
              })
              .id('overview.topics.empty.refresh')
            if (this.cell.currentVersion() !== null) {
              Button(tr('topics_add_title'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                .fontColor(Colors.onAction)
                .backgroundColor(Colors.action)
                .enabled(!this.cell.mutating)
                .onClick(() => {
                  Haptics.tap();
                  this.addOpen = true;
                })
                .id('overview.topics.empty.add')
            }
          }
          .width('100%')
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(Tokens.radiusCard)
        .margin({ left: Tokens.spaceL, right: Tokens.spaceL })
        .id('overview.topics.empty')
      }
    }
      .width('100%')
      .height(this.embedded ? undefined : '100%')
      .backgroundColor(Colors.sheetBackground)
      .bindSheet($$this.addOpen, this.addTopicForm(), {
        height: SheetSize.MEDIUM,
        keyboardAvoidMode: SheetKeyboardAvoidMode.RESIZE_ONLY,
        dragBar: true,
        showClose: false,
        backgroundColor: Colors.sheetBackground
      })
    }
    .width('100%')
    .height(this.embedded ? undefined : '100%')
    .bindSheet(this.resolvingTopic !== null, this.resolveTopicForm(), {
      height: SheetSize.MEDIUM,
      keyboardAvoidMode: SheetKeyboardAvoidMode.RESIZE_ONLY,
      dragBar: true,
      showClose: false,
      backgroundColor: Colors.sheetBackground,
      onDisappear: () => { this.resolvingTopic = null; }
    })
  }
}
