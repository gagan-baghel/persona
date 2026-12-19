import { ContextInspectorSheet } from './ContextInspectorSheet';
import { buildContextInspector, ContextInspection, ContextSource, registerContextLine } from '../core/ContextInspector';
import { hidesBotmuxSentinel } from '../core/BotmuxPresentation';
import type { JsonObject, WorkInspectionStep } from '../core/Domain';
import type { ClientModel } from '../models/ClientModel';
import { ChatMessage, Wire } from '../models/Wire';
import { contextMeter } from '../core/ModelDisplay';
import type { ContextUsageTier, UnifiedContextUsage } from '../core/ContextUsage';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function tierColor(tier: ContextUsageTier): ResourceColor {
  if (tier === 'danger') return Colors.danger;
  if (tier === 'warn') return Colors.working;
  return Colors.teal;
}

function tierTextColor(tier: ContextUsageTier): ResourceColor {
  if (tier === 'danger') return Colors.danger;
  if (tier === 'warn') return Colors.working;
  return Colors.secondary;
}

function formatNumber(value: number, language: string): string {
  try {
    return language ? value.toLocaleString(language) : value.toLocaleString();
  } catch (_) {
    return String(value);
  }
}

export interface ContextLine {
  id: string;
  message?: ChatMessage;
  workBatch?: WorkInspectionStep[];
}

// Use the visible timeline, including the header of an already loaded collapsed process.
// Looking up a source must never trigger history paging or expand a folded work group.
export function contextLocations(model: ClientModel, lines: ContextLine[], hidden: Map<string, string>): Map<string, string> {
  const visible = new Set<string>();
  const owner = model.target();
  const locations = new Map<string, string>();
  const register = (m: ChatMessage, lineId: string, batch?: WorkInspectionStep[]): void => {
    if (m.historical || m.ownerTarget !== owner || m.supervisionActivity || m.localOperation || m.held ||
      hidesBotmuxSentinel(m.text, m.role, model.botmuxDisplayMode)) return;
    // Standalone cards carry the tool use in itemId. Their receipts are not displayed as separate lines.
    if (m.role === 'user' || m.role === 'assistant' || m.role === 'event' ||
      (m.role === 'collaboration' && m.collaboration) || (m.role === 'next_step' && m.nextStep)) {
      registerContextLine(locations, m.itemId, lineId);
    }
    for (const recap of m.recaps) registerContextLine(locations, recap.id, lineId);
    if (!m.work) return;
    for (const step of batch || m.work.inspectionSteps) {
      if (step.kind === 'tool') {
        registerContextLine(locations, step.use.id, lineId);
        for (const output of step.results) registerContextLine(locations, output.id, lineId);
      } else if (step.kind === 'narration' && step.role !== 'thinking') {
        registerContextLine(locations, step.item.id, lineId);
      }
    }
  };
  for (const line of lines) {
    visible.add(line.id);
    if (line.message) register(line.message, line.id, line.workBatch);
  }
  if (hidden.size) {
    for (const m of model.messages) {
      const parent = hidden.get('message:' + (m.itemId || m.id));
      if (parent && visible.has(parent)) register(m, parent);
    }
  }
  return locations;
}


@ComponentV2
export struct ContextUsagePill {
  @Require @Param model: ClientModel;
  @Require @Param usage: UnifiedContextUsage | null;
  @Param fallback: string = '';
  @Param active: boolean = false;
  @Param language: string = '';
  @Param reduceMotion: boolean = false;
  @Event onLocations: () => Map<string, string> = () => new Map<string, string>();
  @Event onLocate: (id: string) => void = () => {};
  @Local private contextOpen: boolean = false;
  @Local private contextView: ContextInspection = new ContextInspection();
  private contextOwner: string = '';
  private contextVersion: number = -1;
  private mounted: boolean = false;

  aboutToAppear(): void { this.mounted = true; }
  aboutToDisappear(): void { this.mounted = false; this.closeContextInspector(); }

  private composerOwnerKey(): string {
    return JSON.stringify([this.model.scope(), this.model.connectionGeneration(), this.model.target()]);
  }

  private canInspectContext(): boolean {
    return this.active && !!this.model.selected.id && (this.model.connected || this.model.demo) &&
      !Wire.bool(this.model.selected.data(), 'usage_unknown') && !Wire.bool(this.model.revisionSessionRow().data(), 'usage_unknown');
  }

  private openContextInspector(): void {
    if (!this.mounted || !this.canInspectContext() || this.contextOpen) return;
    const selected = this.model.selected.data();
    const session = this.model.revisionSessionRow().data();
    const facts: JsonObject = {
      context_breakdown: (session['context_breakdown'] ?? selected['context_breakdown']) as JsonObject,
      context_window: this.usage?.window || 0,
      context_tokens: this.usage?.tokens || Wire.number(selected, 'context_tokens') || Wire.number(session, 'context_tokens')
    };
    this.contextOwner = this.composerOwnerKey();
    this.contextVersion = this.model.transcriptVersion;
    this.contextView = buildContextInspector(this.model.transcriptItems(), facts, this.onLocations(), this.model.hasMoreMessages);
    this.contextOpen = true;
  }

  private contextCurrent(): boolean {
    return this.mounted && this.canInspectContext() && this.contextOwner === this.composerOwnerKey() &&
      this.contextVersion === this.model.transcriptVersion;
  }

  private closeContextInspector(): void {
    if (!this.contextOwner) return;
    this.contextOpen = false;
    this.contextOwner = '';
    this.contextVersion = -1;
    this.contextView = new ContextInspection();
  }

  @Monitor('model.messages', 'model.profile', 'model.selected', 'model.connected', 'model.demo', 'active')
  contextOwnerChanged(): void {
    if (this.contextOwner && !this.contextCurrent()) this.closeContextInspector();
  }

  private jumpToContextSource(source: ContextSource): void {
    if (!this.contextOpen || !this.contextCurrent() || !this.contextView.contains(source) || !source.itemId || !source.lineId ||
      this.onLocations().get(source.itemId) !== source.lineId) { this.closeContextInspector(); return; }
    this.closeContextInspector();
    this.onLocate(source.lineId);
  }

  @Builder contextInspectorBuilder() {
    ContextInspectorSheet({
      view: this.contextView,
      onClose: (): void => this.closeContextInspector(),
      onJump: (source: ContextSource): void => this.jumpToContextSource(source)
    })
  }

  build() {
    Column() {
      if (this.usage !== null) {
        ContextMeterButton({
          usage: this.usage, language: this.language, reduceMotion: this.reduceMotion, canInspect: this.canInspectContext(),
          onInspect: (): void => this.openContextInspector()
        })
      } else if (this.fallback) {
        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          Text(this.fallback)
            .fontSize(Tokens.caption).minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
            .fontColor(Colors.secondary).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        }.padding(0).backgroundColor(Color.Transparent).constraintSize({ minHeight: 28 })
          .responseRegion(ButtonStyles.barTouchRegion(28)).accessibilityText(this.fallback + ' · ' + tr('ci_open'))
          .enabled(this.canInspectContext()).onClick(() => this.openContextInspector()).id('chat.context.tokens')
      }
    }.bindSheet($$this.contextOpen, this.contextInspectorBuilder(), {
      height: SheetSize.LARGE, preferType: nativeEnvironment.isCompactSlab ? SheetType.BOTTOM : SheetType.CENTER,
      dragBar: true, showClose: false, backgroundColor: Colors.sheetBackground,
      onDisappear: (): void => { if (!this.contextOpen) this.closeContextInspector(); }
    })
  }
}

@ComponentV2
struct ContextMeterButton {
  @Require @Param usage: UnifiedContextUsage;
  @Param language: string = '';
  @Param reduceMotion: boolean = false;
  @Param canInspect: boolean = false;
  @Event onInspect: () => void = () => {};
  @Local private popupOpen: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private summaryText(): string {
    return tr('chat_context_tokens')
      .replace('{used}', formatNumber(this.usage.tokens, this.language))
      .replace('{window}', formatNumber(this.usage.window, this.language))
      .replace('{left}', String(this.usage.leftPercent));
  }

  private ratioText(): string {
    return tr('context_used_window')
      .replace('{used}', formatNumber(this.usage.tokens, this.language))
      .replace('{window}', formatNumber(this.usage.window, this.language));
  }

  private cacheLine(): string {
    if (this.usage.cacheHitPercent !== null) {
      return tr('context_cache_hit').replace('{rate}', String(this.usage.cacheHitPercent));
    }
    if (this.usage.cacheExpired) {
      return tr('context_cache_expired');
    }
    return '';
  }

  @Builder popupContent() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceM }) {
        Text(tr('context_remaining_title'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(tr('context_left_percent').replace('{left}', String(this.usage.leftPercent)))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontFeature(Tokens.tabularNumerals)
          .fontWeight(600)
          .fontColor(tierTextColor(this.usage.tier))
          .maxLines(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Progress({ value: this.usage.usedPercent, total: 100, type: ProgressType.Linear })
        .width('100%')
        .style({ strokeWidth: 6, enableSmoothEffect: !this.reduceMotion })
        .color(tierColor(this.usage.tier))
        .backgroundColor(Colors.control)
        .accessibilityLevel('no')

      Text(this.ratioText())
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.secondary)
        .width('100%')
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })

      if (this.cacheLine()) {
        Text(this.cacheLine())
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(this.usage.cacheExpired ? Colors.working : Colors.secondary)
          .width('100%')
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .id('chat.context.usage.cache')
      }
      if (this.canInspect) {
        Button(tr('ci_open'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .width('100%').constraintSize({ minHeight: Tokens.touch }).borderRadius(Tokens.radiusControl)
          .fontColor(Colors.link).backgroundColor(Colors.selection)
          .id('chat.context.inspect').onClick(() => { this.popupOpen = false; this.onInspect(); })
      }
    }
    .width(248)
    .padding(Tokens.spaceM)
    .alignItems(HorizontalAlign.Start)
    .id('chat.context.usage.popup')
  }

  build() {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Row({ space: Tokens.fine }) {
        Progress({ value: this.usage.usedPercent, total: 100, type: ProgressType.Ring })
          .width(13)
          .height(13)
          .style({ strokeWidth: 2, enableSmoothEffect: !this.reduceMotion })
          .color(tierColor(this.usage.tier))
          .backgroundColor(Colors.control)
          .accessibilityLevel('no')
        Text(contextMeter(this.usage.tokens, this.usage.window, tr))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontWeight(this.usage.tier === 'ok' ? FontWeight.Regular : FontWeight.Medium)
          .fontColor(tierTextColor(this.usage.tier))
          .maxLines(1)
      }
    }
    .padding({ left: Tokens.fine, right: Tokens.fine })
    .constraintSize({ minHeight: 28 })
    .responseRegion(ButtonStyles.barTouchRegion(28))
    .backgroundColor(Color.Transparent)
    .accessibilityText(tr('chat_context_used').replace('{percent}', String(this.usage.usedPercent)))
    .accessibilityDescription(this.summaryText())
    .onClick(() => {
      this.popupOpen = !this.popupOpen;
    })
    .bindPopup(this.popupOpen, {
      builder: (): void => this.popupContent(),
      placement: Placement.TopRight,
      autoCancel: true,
      popupColor: Colors.styleID === 'glass' ? Colors.elevatedGlass : Colors.surface,
      onStateChange: (event: PopupStateChangeParam): void => {
        if (!event.isVisible) this.popupOpen = false;
      },
    })
    .id('chat.context.usage')
  }
}

@ComponentV2
export struct ContextUsageDetailRow {
  @Require @Param usage: UnifiedContextUsage;
  @Param iconColumn: number = 28;
  @Param infoScale: number = 1;
  @Param language: string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;

  private ratioText(): string {
    return tr('context_used_window')
      .replace('{used}', formatNumber(this.usage.tokens, this.language))
      .replace('{window}', formatNumber(this.usage.window, this.language));
  }

  private cacheLine(): string {
    if (this.usage.cacheHitPercent !== null) {
      return tr('context_cache_hit').replace('{rate}', String(this.usage.cacheHitPercent));
    }
    if (this.usage.cacheExpired) {
      return tr('context_cache_expired');
    }
    return '';
  }

  build() {
    Row({ space: 13 }) {
      Stack() {
        SymbolGlyph(Symbols.health)
          .fontSize(String(Math.round(22 * this.infoScale * 10) / 10) + 'vp')
          .fontColor([tierColor(this.usage.tier)])
      }
      .width(this.iconColumn)
      .accessibilityLevel('no')
      .id('session.info.icon.context')

      Column({ space: Tokens.spaceXs }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('phone_session_context'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Text(tr('context_left_percent').replace('{left}', String(this.usage.leftPercent)))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(this.usage.tier === 'ok' ? FontWeight.Medium : 600)
            .fontColor(tierTextColor(this.usage.tier))
            .maxLines(1)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        Progress({ value: this.usage.usedPercent, total: 100, type: ProgressType.Linear })
          .width('100%')
          .style({ strokeWidth: 5, enableSmoothEffect: !this.env.reduceMotion })
          .color(tierColor(this.usage.tier))
          .backgroundColor(Colors.control)
          .accessibilityLevel('no')

        Row({ space: Tokens.spaceS }) {
          Text(this.ratioText())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          if (this.cacheLine()) {
            Text(this.cacheLine())
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(this.usage.cacheExpired ? Colors.working : Colors.secondary)
              .maxLines(1)
          }
        }
        .width('100%')
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .constraintSize({ minHeight: 30 + 20 * this.infoScale })
    .padding({ left: 16, right: 18, top: 9, bottom: 9 })
    .accessibilityGroup(true)
    .id('session.info.context')
  }
}
