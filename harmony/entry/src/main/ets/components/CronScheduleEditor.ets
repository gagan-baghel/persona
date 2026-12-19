import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import type { ClientModel } from '../models/ClientModel';
import {
  buildCronPreviewPath,
  buildLocalCronPreview,
  compileVisualCron,
  CRON_PRESETS,
  formatCronRunTimestamp,
  isComplexCronExpression,
  parseCronPreviewResponse,
  parseVisualCron,
  validateCronExpression
} from '../core/CronSchedule';
import type {
  CronPreset,
  CronPreviewResult,
  VisualCronKind,
  VisualCronRule
} from '../core/CronSchedule';

type CronEditorMode = 'visual' | 'raw';

const VISUAL_FREQUENCIES: VisualCronKind[] = ['daily', 'weekdays', 'weekly', 'monthly'];
const WEEKDAY_ITEMS: Array<[number, string]> = [
  [1, 'cron_day_mon'],
  [2, 'cron_day_tue'],
  [3, 'cron_day_wed'],
  [4, 'cron_day_thu'],
  [5, 'cron_day_fri'],
  [6, 'cron_day_sat'],
  [7, 'cron_day_sun']
];
const QUICK_MINUTES: number[] = [0, 15, 30, 45];

/**
 * Dual-mode Scheduled Cron Editor (Visual builder + Raw 5-field expression) with live
 * debounced server preview (`GET /api/v1/assistant/tasks/cron?cron=<encoded>`) and
 * graceful local validation/next-run fallback.
 *
 * Complex cron expressions open directly in Raw mode and are NEVER normalized or overwritten
 * unless the user explicitly switches and modifies them.
 */
@ComponentV2
export struct CronScheduleEditor {
  @Require @Param model: ClientModel;
  @Require @Param cron: string;
  @Event onCronChange: (nextCron: string) => void = (_nextCron: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private mode: CronEditorMode = 'visual';
  @Local private visualHour: number = 9;
  @Local private visualMinute: number = 0;
  @Local private visualKind: VisualCronKind = 'weekdays';
  @Local private visualWeekdays: number[] = [1, 2, 3, 4, 5];
  @Local private visualDom: number = 1;
  @Local private preview: CronPreviewResult | undefined = undefined;
  @Local private previewChecking: boolean = false;
  @Local private previewError: string = '';
  private debounceTimer: number = -1;
  private previewSeq: number = 0;
  private mounted: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.syncModeFromCron(this.cron, true);
    this.schedulePreview(this.cron);
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.previewSeq++;
    if (this.debounceTimer !== -1) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
  }

  @Monitor('cron')
  onExternalCronChanged(): void {
    this.syncModeFromCron(this.cron, false);
    this.schedulePreview(this.cron);
  }

  private syncModeFromCron(expr: string, initial: boolean): void {
    const parsed = parseVisualCron(expr);
    if (parsed) {
      this.visualKind = parsed.kind;
      this.visualHour = parsed.hour;
      this.visualMinute = parsed.minute;
      this.visualWeekdays = parsed.weekdays.slice();
      this.visualDom = parsed.dayOfMonth;
      if (initial) this.mode = 'visual';
    } else if (expr.trim().length > 0) {
      this.mode = 'raw';
    }
  }

  private schedulePreview(expr: string): void {
    if (this.debounceTimer !== -1) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
    const clean = (expr || '').trim();
    const localCheck = validateCronExpression(clean);
    if (!localCheck.valid) {
      this.previewSeq++;
      this.preview = undefined;
      this.previewChecking = false;
      this.previewError = localCheck.errorCode;
      return;
    }

    this.previewError = '';
    this.previewChecking = true;
    const seq = ++this.previewSeq;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();

    this.debounceTimer = setTimeout(() => {
      this.debounceTimer = -1;
      void this.fetchServerPreview(clean, seq, owner, scope, generation);
    }, 300);
  }

  private async fetchServerPreview(
    expr: string,
    seq: number,
    owner: ClientModel,
    scope: string,
    generation: number
  ): Promise<void> {
    const isCurrent = (): boolean =>
      this.mounted && seq === this.previewSeq && owner === this.model && owner.owns(generation, scope);

    if (!owner.connected && !owner.demo) {
      if (isCurrent()) {
        this.preview = buildLocalCronPreview(expr) || undefined;
        this.previewChecking = false;
      }
      return;
    }

    try {
      const raw = await owner.repo().call(buildCronPreviewPath(expr));
      if (!isCurrent()) return;
      const parsed = parseCronPreviewResponse(raw);
      if (parsed) {
        this.preview = parsed;
        this.previewError = '';
      } else {
        this.preview = buildLocalCronPreview(expr) || undefined;
      }
    } catch (err) {
      if (!isCurrent()) return;
      const rec = err as Object as Record<string, Object>;
      const status = typeof rec['status'] === 'number' ? (rec['status'] as number) : 0;
      if (status === 400) {
        this.preview = undefined;
        const msg = typeof rec['userMessage'] === 'string' && (rec['userMessage'] as string).trim()
          ? (rec['userMessage'] as string).trim()
          : ((err as Error).message || 'cron_err_field_count');
        this.previewError = msg;
      } else {
        // Offline or older hub without /tasks/cron: graceful local 5-field preview fallback
        this.preview = buildLocalCronPreview(expr) || undefined;
        this.previewError = '';
      }
    } finally {
      if (isCurrent()) {
        this.previewChecking = false;
      }
    }
  }

  private emitVisual(rule: VisualCronRule): void {
    this.visualKind = rule.kind;
    this.visualHour = rule.hour;
    this.visualMinute = rule.minute;
    this.visualWeekdays = rule.weekdays.slice();
    this.visualDom = rule.dayOfMonth;
    this.onCronChange(compileVisualCron(rule));
  }

  private currentRule(): VisualCronRule {
    return {
      kind: this.visualKind,
      hour: this.visualHour,
      minute: this.visualMinute,
      weekdays: this.visualWeekdays.slice(),
      dayOfMonth: this.visualDom
    };
  }

  private stepHour(delta: number): void {
    Haptics.selection();
    const next = (this.visualHour + delta + 24) % 24;
    const rule = this.currentRule();
    this.emitVisual({
      kind: rule.kind,
      hour: next,
      minute: rule.minute,
      weekdays: rule.weekdays,
      dayOfMonth: rule.dayOfMonth
    });
  }

  private stepMinute(delta: number): void {
    Haptics.selection();
    const next = (this.visualMinute + delta + 60) % 60;
    const rule = this.currentRule();
    this.emitVisual({
      kind: rule.kind,
      hour: rule.hour,
      minute: next,
      weekdays: rule.weekdays,
      dayOfMonth: rule.dayOfMonth
    });
  }

  private stepDom(delta: number): void {
    Haptics.selection();
    const next = ((this.visualDom - 1 + delta + 31) % 31) + 1;
    const rule = this.currentRule();
    this.emitVisual({
      kind: rule.kind,
      hour: rule.hour,
      minute: rule.minute,
      weekdays: rule.weekdays,
      dayOfMonth: next
    });
  }

  private toggleWeekday(day: number): void {
    Haptics.selection();
    const set = new Set<number>(this.visualWeekdays);
    if (set.has(day)) {
      if (set.size <= 1) return; // keep at least one weekday selected
      set.delete(day);
    } else {
      set.add(day);
    }
    const sorted = Array.from(set).sort((a: number, b: number) => a - b);
    const rule = this.currentRule();
    this.emitVisual({
      kind: 'weekly',
      hour: rule.hour,
      minute: rule.minute,
      weekdays: sorted,
      dayOfMonth: rule.dayOfMonth
    });
  }

  private chooseFrequency(kind: VisualCronKind): void {
    Haptics.selection();
    const rule = this.currentRule();
    const days = kind === 'weekdays' ? [1, 2, 3, 4, 5] : (this.visualWeekdays.length ? this.visualWeekdays : [1]);
    this.emitVisual({
      kind,
      hour: rule.hour,
      minute: rule.minute,
      weekdays: days,
      dayOfMonth: rule.dayOfMonth
    });
  }

  private switchMode(nextMode: CronEditorMode): void {
    if (nextMode === this.mode) return;
    Haptics.selection();
    this.mode = nextMode;
    if (nextMode === 'visual') {
      // Populate visual controls only when the current expression parses losslessly;
      // custom expressions stay untouched until the user explicitly interacts with visual controls.
      const parsed = parseVisualCron(this.cron);
      if (parsed) {
        this.visualKind = parsed.kind;
        this.visualHour = parsed.hour;
        this.visualMinute = parsed.minute;
        this.visualWeekdays = parsed.weekdays.slice();
        this.visualDom = parsed.dayOfMonth;
      }
    }
  }

  private freqLabel(kind: VisualCronKind): string {
    if (kind === 'daily') return tr('cron_freq_daily');
    if (kind === 'weekdays') return tr('cron_freq_weekdays');
    if (kind === 'weekly') return tr('cron_freq_weekly');
    return tr('cron_freq_monthly');
  }

  private errorDisplayText(): string {
    if (!this.previewError) return '';
    const translated = tr(this.previewError);
    return translated !== this.previewError ? translated : this.previewError;
  }

  @Builder modeToggle() {
    Row({ space: Tokens.spaceXxs }) {
      ForEach(['visual', 'raw'], (m: CronEditorMode) => {
        Button({ type: ButtonType.Normal }) {
          Text(tr(m === 'visual' ? 'cron_mode_visual' : 'cron_mode_raw'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(this.mode === m ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.mode === m ? Colors.ink : Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar })
        .backgroundColor(this.mode === m ? Colors.surface : Color.Transparent)
        .borderRadius(Tokens.radiusControl)
        .accessibilitySelected(this.mode === m)
        .onClick(() => this.switchMode(m))
        .id('cron.editor.mode.' + m)
      }, (m: CronEditorMode) => m)
    }
    .width('100%')
    .padding(3)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusControl + 2)
  }

  @Builder visualBuilder() {
    Column({ space: Tokens.spaceM }) {
      if (isComplexCronExpression(this.cron)) {
        Text(tr('cron_complex_preserved'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.working)
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.workingWash)
          .borderRadius(Tokens.radiusControl)
          .id('cron.editor.complex_notice')
      }

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
        ForEach(VISUAL_FREQUENCIES, (kind: VisualCronKind) => {
          Button(this.freqLabel(kind), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(this.visualKind === kind ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.visualKind === kind ? Colors.onAction : Colors.ink)
            .backgroundColor(this.visualKind === kind ? Colors.action : Colors.control)
            .onClick(() => this.chooseFrequency(kind))
            .id('cron.editor.freq.' + kind)
        }, (kind: VisualCronKind) => kind)
      }
      .width('100%')

      // Hour & Minute 24h steppers (wrap into vertical stack at scaled compact slab widths)
      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceM), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        Column({ space: Tokens.spaceXs }) {
          Text(tr('cron_hour_label'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
          Row({ space: Tokens.spaceXs }) {
            Button('-', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_decrease_hour'))
              .onClick(() => this.stepHour(-1))
              .id('cron.editor.hour.minus')
            Text(String(this.visualHour).padStart(2, '0'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .fontFeature(Tokens.tabularNumerals)
              .constraintSize({ minWidth: 36 })
              .textAlign(TextAlign.Center)
            Button('+', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_increase_hour'))
              .onClick(() => this.stepHour(1))
              .id('cron.editor.hour.plus')
          }
          .alignItems(VerticalAlign.Center)
        }
        .flexBasis(140)
        .constraintSize({ minWidth: 140 })
        .flexGrow(1)
        .alignItems(HorizontalAlign.Start)

        Column({ space: Tokens.spaceXs }) {
          Text(tr('cron_minute_label'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
          Row({ space: Tokens.spaceXs }) {
            Button('-', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_decrease_minute'))
              .onClick(() => this.stepMinute(-5))
              .id('cron.editor.minute.minus')
            Text(String(this.visualMinute).padStart(2, '0'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .fontFeature(Tokens.tabularNumerals)
              .constraintSize({ minWidth: 36 })
              .textAlign(TextAlign.Center)
            Button('+', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_increase_minute'))
              .onClick(() => this.stepMinute(5))
              .id('cron.editor.minute.plus')
          }
          .alignItems(VerticalAlign.Center)
        }
        .flexBasis(140)
        .constraintSize({ minWidth: 140 })
        .flexGrow(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        ForEach(QUICK_MINUTES, (m: number) => {
          Button({ type: ButtonType.Capsule }) {
            Text(':' + String(m).padStart(2, '0'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(this.visualMinute === m ? Colors.link : Colors.secondary)
          }
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.visualMinute === m ? Colors.selection : Colors.control)
            .onClick(() => {
              Haptics.selection();
              const rule = this.currentRule();
              this.emitVisual({ kind: rule.kind, hour: rule.hour, minute: m, weekdays: rule.weekdays, dayOfMonth: rule.dayOfMonth });
            })
            .id('cron.editor.qmin.' + String(m))
        }, (m: number) => String(m))
      }
      .width('100%')

      if (this.visualKind === 'weekly') {
        Column({ space: Tokens.spaceXs }) {
          Text(tr('cron_weekdays_label'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            ForEach(WEEKDAY_ITEMS, (entry: [number, string]) => {
              Button(tr(entry[1]), { type: ButtonType.Circle })
                .width(Tokens.controlBar)
                .height(Tokens.controlBar)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(this.visualWeekdays.includes(entry[0]) ? FontWeight.Bold : FontWeight.Medium)
                .fontColor(this.visualWeekdays.includes(entry[0]) ? Colors.onAction : Colors.ink)
                .backgroundColor(this.visualWeekdays.includes(entry[0]) ? Colors.action : Colors.control)
                .onClick(() => this.toggleWeekday(entry[0]))
                .id('cron.editor.dow.' + String(entry[0]))
            }, (entry: [number, string]) => String(entry[0]) + ':' + (this.visualWeekdays.includes(entry[0]) ? '1' : '0'))
          }
          .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }

      if (this.visualKind === 'monthly') {
        Flex({
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.SpaceBetween,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          Text(tr('cron_dom_label'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .flexGrow(1)
          Row({ space: Tokens.spaceXs }) {
            Button('-', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_decrease_day_of_month'))
              .onClick(() => this.stepDom(-1))
              .id('cron.editor.dom.minus')
            Text(String(this.visualDom))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .fontFeature(Tokens.tabularNumerals)
              .constraintSize({ minWidth: 36 })
              .textAlign(TextAlign.Center)
            Button('+', { type: ButtonType.Circle })
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .accessibilityText(tr('a11y_increase_day_of_month'))
              .onClick(() => this.stepDom(1))
              .id('cron.editor.dom.plus')
          }
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')
      }
    }
    .width('100%')
  }

  @Builder rawBuilder() {
    Column({ space: Tokens.spaceS }) {
      Text(tr('cron_raw_label'))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .width('100%')
      TextInput({ text: this.cron, placeholder: '0 9 * * 1-5' })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontFamily('monospace')
        .fontFeature(Tokens.tabularNumerals)
        .constraintSize({ minHeight: Tokens.controlTouch })
        .onChange((value: string) => {
          this.onCronChange(value);
        })
        .id('cron.editor.raw.input')
      Text(tr('cron_raw_hint'))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .width('100%')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder presetsStrip() {
    Column({ space: Tokens.spaceXs }) {
      Text(tr('cron_presets_label'))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .width('100%')
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        ForEach(CRON_PRESETS as CronPreset[], (preset: CronPreset) => {
          Button(tr(preset.labelKey), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(this.cron.trim() === preset.cron ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.cron.trim() === preset.cron ? Colors.link : Colors.secondary)
            .backgroundColor(this.cron.trim() === preset.cron ? Colors.selection : Colors.control)
            .onClick(() => {
              Haptics.selection();
              this.onCronChange(preset.cron);
            })
            .id('cron.editor.preset.' + preset.id)
        }, (preset: CronPreset) => preset.id + ':' + (this.cron.trim() === preset.cron ? '1' : '0'))
      }
      .width('100%')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder previewBox() {
    Column({ space: Tokens.spaceXs }) {
      if (this.previewError) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
            .fontSize('15vp')
            .fontColor([Colors.danger])
          Text(this.errorDisplayText())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .layoutWeight(1)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .id('cron.editor.error')
      } else if (this.previewChecking) {
        Row({ space: Tokens.spaceS }) {
          LoadingProgress().width(16).height(16).color(Colors.link)
          Text(tr('cron_preview_checking'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      } else if (this.preview) {
        if (this.preview.text) {
          Text(this.preview.text)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
            .id('cron.editor.preview.text')
        }
        Text(
          tr(this.preview.fromServer ? 'cron_preview_next_runs' : 'cron_preview_local_fallback')
            .replace('{zone}', this.preview.timezone || 'UTC')
        )
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')
        ForEach(this.preview.nextRuns, (run: string, idx: number) => {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph(Symbols.waiting).fontSize('12vp').fontColor([Colors.tertiary])
            Text(formatCronRunTimestamp(run, this.preview?.timezone || ''))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .fontFeature(Tokens.tabularNumerals)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
          .id('cron.editor.run.' + String(idx))
        }, (run: string, idx: number) => String(idx) + ':' + run)
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.codeSurface)
    .borderRadius(Tokens.radiusControl)
    .alignItems(HorizontalAlign.Start)
    .id('cron.editor.preview')
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      this.modeToggle()
      if (this.mode === 'visual') this.visualBuilder()
      else this.rawBuilder()
      this.presetsStrip()
      this.previewBox()
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .id('cron.editor.root')
  }
}
