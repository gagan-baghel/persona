import { LengthMetrics } from '@kit.ArkUI';
import { bareDiagnosticModelId, formatReplyCostUsd, formatReplyDuration, ModelListPrice } from '../core/ChatDiagnostics';
import { formatHeldBlockerStatusLine } from '../core/HeldMessagePresentation';
import { parseModelFallbackView } from '../core/ModelFallback';
import type { FallbackView } from '../core/ModelFallback';
import {
  formatPromptCacheTokens,
  isPromptCacheExpired,
  parsePromptCache,
  promptCacheDismissStorageKey,
  promptCacheExtraUsd,
  promptCacheLeadKey,
  PromptCacheInfo,
  PromptCachePriceRates
} from '../core/TimeRule';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type { ActiveBackgroundBlockedHeld, ClientModel, HeldBlockerMeta, UndeliveredBackgroundTask } from '../models/ClientModel';
import { switchBackFromFallbackAction } from '../models/ConversationWave38Support';
import { toastCenter } from '../models/ToastCenter';
import type { ChatMessage } from '../models/Wire';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ModelFallbackCard } from './ModelFallbackCard';

const MAX_WAIT_MS: number = 2147483647;
const MAX_SHOWN_BLOCKER_TASKS: number = 3;
const dismissedPromptCaches: Map<string, string> = new Map<string, string>();

@ComponentV2
export struct ConversationFallbackSlot {
  @Param @Require model: ClientModel;
  @Param sessionData: Record<string, Object> | undefined = undefined;
  @Param viewingHistory: boolean = false;
  @Param active: boolean = false;

  @Local private dismissedRevision: string = '';
  @Local private busy: boolean = false;
  @Local private errorMessage: string = '';

  @Monitor('model.selected')
  private selectedChanged(): void {
    this.dismissedRevision = '';
    this.errorMessage = '';
  }

  private resolvedData(): Record<string, Object> | undefined {
    const selected = this.model.selected;
    if (!selected) return undefined;
    if (selected.kind === 'session') return this.sessionData || selected.data();
    if (selected.kind === 'conversation') return selected.data();
    return undefined;
  }

  private isTerminalSession(): boolean {
    const selected = this.model.selected;
    if (!selected || selected.kind !== 'session') return false;
    return !Wire.bool(this.resolvedData() || {}, 'assistant');
  }

  private activeFallback(): FallbackView | null {
    const selected = this.model.selected;
    if (!selected || (selected.kind !== 'session' && selected.kind !== 'conversation') || this.viewingHistory) return null;
    const view = parseModelFallbackView(this.resolvedData());
    if (!view || view.revisionKey === this.dismissedRevision) return null;
    return view;
  }

  private isWorking(): boolean {
    const data = this.resolvedData();
    return Wire.text(data || {}, 'state') === 'working' || this.model.turnWorking();
  }

  private async handleSwitchBack(): Promise<void> {
    const owner = this.model;
    const row = owner.selected;
    if (!row || (row.kind !== 'session' && row.kind !== 'conversation') || !row.machine || !(row.session || row.id) || this.busy) return;
    if (this.isTerminalSession()) return;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const target = owner.target();
    const admit = (): boolean => this.active && this.model === owner &&
      owner.owns(generation, scope) && owner.target() === target;
    this.busy = true;
    this.errorMessage = '';
    try {
      const result = await switchBackFromFallbackAction(owner, row.machine, row.session || row.id, admit);
      if (admit() && result.errorMessage) {
        this.errorMessage = result.errorMessage;
      }
    } finally {
      if (this.model === owner && owner.target() === target) {
        this.busy = false;
      }
    }
  }

  build() {
    if (this.activeFallback() !== null) {
      Column() {
        ModelFallbackCard({
          fallback: this.activeFallback()!,
          busy: this.busy,
          working: this.isWorking(),
          errorMessage: this.errorMessage,
          canSwitchBack: this.model.connected && !this.model.demo,
          terminalSession: this.isTerminalSession(),
          onSwitchBack: (): void => { void this.handleSwitchBack(); },
          onDismiss: (): void => {
            const current = this.activeFallback();
            if (current) this.dismissedRevision = current.revisionKey;
            this.errorMessage = '';
          }
        })
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page })
      .id('chat.fallback.slot')
    }
  }
}

@ComponentV2
export struct PromptCacheExpiryBanner {
  @Require @Param model: ClientModel;
  @Param sessionData: Record<string, Object> | undefined = undefined;
  @Param catalogPrices: ReadonlyMap<string, ModelListPrice | null> | undefined = undefined;
  @Param pricesRevision: number = 0;
  @Param canCompact: boolean = false;
  @Param active: boolean = false;
  @Event onCompact: () => Promise<boolean> = async (): Promise<boolean> => false;
  @Local private clockNowMs: number = Date.now();
  @Local private dismissedExpiresAt: string = '';
  @Local private compacting: boolean = false;
  @Local private startingNewChat: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;
  private expiryTimer: number = -1;

  aboutToAppear(): void {
    this.syncDismissed();
    this.rescheduleTimer();
  }

  aboutToDisappear(): void {
    this.clearTimer();
  }

  @Monitor('active', 'model', 'model.selected', 'sessionData')
  private sourceChanged(): void {
    this.syncDismissed();
    this.rescheduleTimer();
  }

  private clearTimer(): void {
    if (this.expiryTimer !== -1) {
      clearTimeout(this.expiryTimer);
      this.expiryTimer = -1;
    }
  }

  private syncDismissed(): void {
    const key = promptCacheDismissStorageKey(this.model.target());
    this.dismissedExpiresAt = dismissedPromptCaches.get(key) || '';
  }

  private parsedCache(): PromptCacheInfo | null {
    const row = this.model.selected;
    if (!row || (row.kind !== 'session' && row.kind !== 'conversation')) return null;
    const data = row.kind === 'session' ? (this.sessionData || row.data()) : row.data();
    return parsePromptCache(data);
  }

  private rescheduleTimer(): void {
    this.clearTimer();
    const cache = this.parsedCache();
    const now = Date.now();
    this.clockNowMs = now;
    if (!cache || !this.active) return;
    const remaining = cache.expiresAtMs - now;
    if (remaining <= 0) return;
    const waitMs = Math.min(remaining + 20, MAX_WAIT_MS);
    this.expiryTimer = setTimeout(() => {
      this.expiryTimer = -1;
      this.clockNowMs = Date.now();
    }, waitMs);
  }

  private dismiss(expiresAt: string, targetKey: string = this.model.target()): void {
    const key = promptCacheDismissStorageKey(targetKey);
    dismissedPromptCaches.set(key, expiresAt);
    if (this.model.target() === targetKey) {
      this.dismissedExpiresAt = expiresAt;
    }
  }

  private extraRates(): PromptCachePriceRates | undefined {
    const _rev = this.pricesRevision;
    void _rev;
    if (!this.catalogPrices) return undefined;
    const row = this.model.selected;
    const data = row.kind === 'session' ? (this.sessionData || row.data()) : row.data();
    const rawModel = Wire.text(data, 'model');
    if (!rawModel) return undefined;
    const bare = bareDiagnosticModelId(rawModel);
    const price = this.catalogPrices.get(bare) ?? this.catalogPrices.get(rawModel);
    if (!price) return undefined;
    const rec = price as Object as Record<string, Object>;
    const readVal = typeof rec['cacheReadPerMillion'] === 'number' ? rec['cacheReadPerMillion'] as number : undefined;
    const writeVal = typeof rec['cacheWritePerMillion'] === 'number' ? rec['cacheWritePerMillion'] as number : undefined;
    const write1hVal = typeof rec['cacheWrite1hPerMillion'] === 'number' ? rec['cacheWrite1hPerMillion'] as number : undefined;
    return { cacheReadPerMillion: readVal, cacheWritePerMillion: writeVal, cacheWrite1hPerMillion: write1hVal };
  }

  private bannerLine(cache: PromptCacheInfo): string {
    const lead = tr(promptCacheLeadKey(cache.ttl));
    const tokens = formatPromptCacheTokens(cache.rewriteTokens);
    const extra = promptCacheExtraUsd(cache, this.extraRates());
    if (extra !== null) {
      return tr('chat_prompt_cache_line_cost')
        .replace('{lead}', lead)
        .replace('{tokens}', tokens)
        .replace('{cost}', formatReplyCostUsd(extra));
    }
    return tr('chat_prompt_cache_line_tokens')
      .replace('{lead}', lead)
      .replace('{tokens}', tokens);
  }

  private activePromptCache(): PromptCacheInfo | null {
    const cache = this.parsedCache();
    if (!cache || this.dismissedExpiresAt === cache.expiresAt || !isPromptCacheExpired(cache, this.clockNowMs)) {
      return null;
    }
    return cache;
  }

  @Builder
  private cacheBannerContent(cache: PromptCacheInfo) {
    Row({ space: Tokens.spaceXs }) {
      Column({ space: Tokens.spaceXs }) {
        Text(this.bannerLine(cache))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.ink)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
          .id('chat.prompt_cache.text')

        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          Button(tr('chat_prompt_cache_continue_new'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.link)
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .enabled(!this.startingNewChat && !this.compacting)
            .accessibilityText(tr('chat_prompt_cache_continue_new'))
            .onClick(() => {
              Haptics.tap();
              const sourceTarget = this.model.target();
              const expiresAt = cache.expiresAt;
              this.startingNewChat = true;
              void this.model.continueInNewChat().then((ok: boolean) => {
                if (ok) this.dismiss(expiresAt, sourceTarget);
              }).finally(() => {
                this.startingNewChat = false;
              });
            })
            .id('chat.prompt_cache.continue')

          if (this.canCompact) {
            Button(tr('chat_prompt_cache_compact'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.link)
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
              .enabled(!this.startingNewChat && !this.compacting)
              .accessibilityText(tr('chat_prompt_cache_compact'))
              .onClick(() => {
                Haptics.tap();
                const sourceTarget = this.model.target();
                const expiresAt = cache.expiresAt;
                this.compacting = true;
                void this.onCompact().then((ok: boolean) => {
                  if (ok) this.dismiss(expiresAt, sourceTarget);
                }).finally(() => {
                  this.compacting = false;
                });
              })
              .id('chat.prompt_cache.compact')
          }
        }
        .width('100%')
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      Button({ type: ButtonType.Circle }) {
        SymbolGlyph($r('sys.symbol.xmark'))
          .fontSize('12vp')
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
      }
      .width(Tokens.controlBar)
      .height(Tokens.controlBar)
      .backgroundColor(Color.Transparent)
      .accessibilityText(tr('dismiss'))
      .onClick(() => {
        Haptics.tap();
        this.dismiss(cache.expiresAt);
      })
      .id('chat.prompt_cache.dismiss')
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceXs, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.workingWash)
    .borderRadius(Tokens.radiusCard)
    .alignItems(VerticalAlign.Top)
    .id('chat.prompt_cache.banner')
  }

  build() {
    Column() {
      if (this.activePromptCache()) {
        this.cacheBannerContent(this.activePromptCache()!)
      }
    }
    .width('100%')
    .visibility(this.activePromptCache() ? Visibility.Visible : Visibility.None)
  }
}

@ComponentV2
export struct BackgroundTasksBlockerBanner {
  @Require @Param model: ClientModel;
  @Param active: boolean = false;
  @Local private clockNowMs: number = Date.now();
  @Local private env: NativeEnvironment = nativeEnvironment;
  private minuteTimer: number = -1;

  aboutToAppear(): void {
    this.syncTicker();
  }

  aboutToDisappear(): void {
    this.clearTicker();
  }

  @Monitor('model.messages', 'active')
  private stateChanged(): void {
    this.syncTicker();
  }

  private clearTicker(): void {
    if (this.minuteTimer !== -1) {
      clearInterval(this.minuteTimer);
      this.minuteTimer = -1;
    }
  }

  private syncTicker(): void {
    const blocked = this.model.activeBackgroundBlockedHeld();
    const hasStarts = !!blocked && blocked.blocker.tasks.some((t: UndeliveredBackgroundTask) => t.startedAtMs !== null);
    if (!this.active || !hasStarts) {
      this.clearTicker();
      return;
    }
    this.clockNowMs = Date.now();
    if (this.minuteTimer === -1) {
      this.minuteTimer = setInterval(() => {
        this.clockNowMs = Date.now();
      }, 60000);
    }
  }

  private headlineText(blocker: HeldBlockerMeta): string {
    const count = Math.max(1, blocker.totalCount || blocker.tasks.length);
    if (count === 1) return tr('chat_undelivered_bg_headline_one');
    return tr('chat_undelivered_bg_headline_other').replace('{count}', String(count));
  }

  @Builder
  private blockerContent(activeBlocked: ActiveBackgroundBlockedHeld) {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph($r('sys.symbol.clock'))
          .fontSize('14vp')
          .fontColor([Colors.working])
          .accessibilityLevel('no')
        Text(this.headlineText(activeBlocked.blocker))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.working)
          .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (activeBlocked.blocker.tasks.length > 0) {
        Column({ space: Tokens.spaceXxs }) {
          ForEach(activeBlocked.blocker.tasks.slice(0, MAX_SHOWN_BLOCKER_TASKS), (task: UndeliveredBackgroundTask, index: number) => {
            Row({ space: Tokens.spaceS }) {
              Text(task.description)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.ink)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
              if (task.startedAtMs !== null && this.clockNowMs > task.startedAtMs) {
                Text(formatReplyDuration(this.clockNowMs - task.startedAtMs))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
              }
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
          }, (task: UndeliveredBackgroundTask, index: number) => 'bg-task:' + String(index) + ':' + task.description.slice(0, 32))

          if (activeBlocked.blocker.totalCount > MAX_SHOWN_BLOCKER_TASKS) {
            Text(tr('chat_undelivered_bg_more').replace('{count}', String(activeBlocked.blocker.totalCount - MAX_SHOWN_BLOCKER_TASKS)))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }
        }
        .width('100%')
      }

      Text(tr('chat_undelivered_bg_auto_send'))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .width('100%')

      if (this.model.stopBackgroundError()) {
        Text(this.model.stopBackgroundError())
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.danger)
          .width('100%')
          .id('chat.blocker.error')
      }

      if (activeBlocked.message.held && this.model.selected.kind === 'conversation' && this.model.canCompose()) {
        Button(tr('chat_undelivered_stop_bg_send'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .backgroundColor(Colors.control)
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.inset, right: Tokens.inset })
          .enabled(!this.model.isStoppingBackground())
          .accessibilityText(tr('chat_undelivered_stop_bg_send'))
          .onClick(() => {
            Haptics.tap();
            const id = activeBlocked.message.held?.id || '';
            if (!id) return;
            void this.model.stopBackgroundTasksAndSend(id).then((ok: boolean) => {
              if (!ok && this.model.stopBackgroundError()) {
                toastCenter.error(this.model.stopBackgroundError());
              }
            });
          })
          .id('chat.blocker.stop_and_send')
      }
    }
    .width('100%')
    .padding(Tokens.inset)
    .backgroundColor(Colors.workingWash)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .alignItems(HorizontalAlign.Start)
    .id('chat.blocker.banner')
  }

  build() {
    Column() {
      if (this.model.activeBackgroundBlockedHeld()) {
        this.blockerContent(this.model.activeBackgroundBlockedHeld()!)
      }
    }
    .width('100%')
    .visibility(this.model.activeBackgroundBlockedHeld() !== undefined ? Visibility.Visible : Visibility.None)
  }
}

@ComponentV2
export struct HeldBackgroundBlockerRow {
  @Require @Param model: ClientModel;
  @Require @Param message: ChatMessage;
  @Require @Param blocker: HeldBlockerMeta;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private statusLine(): string {
    return formatHeldBlockerStatusLine(this.message.held?.line || '', this.blocker, tr);
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph($r('sys.symbol.clock'))
          .fontSize('13vp')
          .fontColor([Colors.working])
          .accessibilityLevel('no')
        Text(this.statusLine())
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.working)
          .wordBreak(WordBreak.BREAK_WORD)
          .constraintSize({ maxWidth: '100%' })
          .id('chat.held.blocker_status.' + (this.message.held?.id || this.message.id))
      }
      .alignItems(VerticalAlign.Center)
      .justifyContent(FlexAlign.End)
      .width('100%')

      if (this.model.stopBackgroundError()) {
        Text(this.model.stopBackgroundError())
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.danger)
          .textAlign(TextAlign.End)
          .width('100%')
      }

      if (this.message.held && this.model.selected.kind === 'conversation' && this.model.canCompose()) {
        Button(tr('chat_undelivered_stop_bg_send'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .backgroundColor(Colors.control)
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.inset, right: Tokens.inset })
          .enabled(!this.model.isStoppingBackground())
          .accessibilityText(tr('chat_undelivered_stop_bg_send'))
          .onClick(() => {
            Haptics.tap();
            const id = this.message.held?.id || '';
            if (!id) return;
            void this.model.stopBackgroundTasksAndSend(id).then((ok: boolean) => {
              if (!ok && this.model.stopBackgroundError()) {
                toastCenter.error(this.model.stopBackgroundError());
              }
            });
          })
          .id('chat.undelivered.stop_background.' + (this.message.held?.id || this.message.id))
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.End)
  }
}
