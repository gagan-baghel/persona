import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  buildLnModePayload,
  formatInterceptTime,
  groupPushIntercepts,
  parseLnModeResponse,
  parsePushInterceptsResponse,
  PushInterceptDestination,
  PushInterceptGroups,
  PushInterceptItem,
  pushInterceptReasonKey,
  pushInterceptsPath,
  pushLnModePath,
  resolvePushInterceptDestination
} from '../core/PushIntercepts';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { HttpFailure } from '../platform/HubTransport';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const REFRESH_INTERVAL_MS = 30000;

@ComponentV2
export struct PushInterceptsSheet {
  @Require @Param model: ClientModel;
  @Event onOpenSession: (row: ResourceRow) => void = () => {};
  @Event onOpenTodo: (todoId: string) => void = () => {};
  @Event onOpenLink: (url: string) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private supported: boolean = true;
  @Local private lnModeLoaded: boolean = false;
  @Local private lnModeEnabled: boolean = false;
  @Local private togglingMode: boolean = false;
  @Local private loading: boolean = false;
  @Local private refreshing: boolean = false;
  @Local private pressedItemId: string = '';
  @Local private failed: boolean = false;
  @Local private failureMessage: string = '';
  @Local private groups: PushInterceptGroups = { p1: [], p2: [], total: 0 };
  @Local private p2Open: boolean = false;

  private mounted: boolean = false;
  private revision: number = 0;
  private toggleSeq: number = 0;
  private lastScope: string = '';
  private timer: number = -1;

  aboutToAppear(): void {
    this.mounted = true;
    this.togglingMode = false;
    this.lnModeLoaded = false;
    this.lastScope = this.model.scope();
    void this.refreshAll();
    this.scheduleAutoRefresh();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.revision++;
    this.toggleSeq++;
    this.clearTimer();
  }

  @Monitor('model', 'model.connected', 'model.profile')
  onModelChanged(): void {
    const scope = this.model.scope();
    this.toggleSeq++;
    this.togglingMode = false;
    if (scope !== this.lastScope) {
      this.lastScope = scope;
      this.lnModeLoaded = false;
      this.groups = { p1: [], p2: [], total: 0 };
      this.failed = false;
      this.failureMessage = '';
    }
    void this.refreshAll();
  }

  private clearTimer(): void {
    if (this.timer !== -1) {
      clearInterval(this.timer);
      this.timer = -1;
    }
  }

  private scheduleAutoRefresh(): void {
    this.clearTimer();
    this.timer = setInterval(() => {
      if (this.mounted && (this.model.connected || this.model.demo) && !this.loading) {
        void this.refreshAll();
      }
    }, REFRESH_INTERVAL_MS);
  }

  private async refreshAll(): Promise<void> {
    const owner = this.model;
    const rev = ++this.revision;
    if (!owner.connected && !owner.demo) {
      this.loading = false;
      this.refreshing = false;
      this.lnModeLoaded = false;
      this.failed = true;
      this.failureMessage = tr('offline');
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const current = (): boolean => this.mounted && rev === this.revision && owner === this.model && owner.owns(generation, scope);
    this.loading = true;
    this.failed = false;
    this.failureMessage = '';
    let modeRead = false;
    try {
      const modeRes = await owner.repo().call(pushLnModePath());
      if (!current()) return;
      this.supported = true;
      const enabled = parseLnModeResponse(modeRes);
      this.lnModeEnabled = enabled;
      this.lnModeLoaded = true;
      modeRead = true;
      if (!enabled) {
        this.groups = { p1: [], p2: [], total: 0 };
        return;
      }
      const interceptsRes = await owner.repo().call(pushInterceptsPath());
      if (!current()) return;
      const parsed = parsePushInterceptsResponse(interceptsRes);
      this.groups = groupPushIntercepts(parsed, Date.now());
    } catch (err) {
      if (!current()) return;
      if (!modeRead) {
        this.lnModeLoaded = false;
      }
      const status = err instanceof HttpFailure ? err.status : 0;
      if (!modeRead && (status === 404 || status === 405)) {
        this.supported = false;
        this.lnModeEnabled = false;
        this.groups = { p1: [], p2: [], total: 0 };
        return;
      }
      this.failed = true;
      this.failureMessage = trError((err as Error).message || 'failed');
    } finally {
      if (current()) {
        this.loading = false;
        this.refreshing = false;
      }
    }
  }

  private async toggleLnMode(nextEnabled: boolean): Promise<void> {
    const owner = this.model;
    if (!this.lnModeLoaded || this.togglingMode || nextEnabled === this.lnModeEnabled) return;
    if (!owner.connected && !owner.demo) {
      toastCenter.error(tr('offline'));
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const seq = ++this.toggleSeq;
    const admit = (): boolean => this.mounted && seq === this.toggleSeq && owner === this.model && owner.owns(generation, scope);
    const previous = this.lnModeEnabled;
    this.togglingMode = true;
    this.lnModeEnabled = nextEnabled;
    try {
      const res = await owner.repo().call(
        pushLnModePath(),
        'PUT',
        buildLnModePayload(nextEnabled),
        '',
        admit
      );
      if (!admit()) return;
      const confirmed = parseLnModeResponse(res);
      this.lnModeEnabled = confirmed;
      Haptics.success();
      if (confirmed) {
        void this.refreshAll();
      } else {
        this.groups = { p1: [], p2: [], total: 0 };
      }
    } catch (err) {
      if (!admit()) return;
      this.lnModeEnabled = previous;
      Haptics.error();
      toastCenter.error(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted && seq === this.toggleSeq) {
        this.togglingMode = false;
      }
    }
  }

  private destinationFor(item: PushInterceptItem): PushInterceptDestination | null {
    const knownTodoIds = this.model.todos.map((row: ResourceRow) => row.id);
    return resolvePushInterceptDestination(item.record, knownTodoIds);
  }

  private openDestination(dest: PushInterceptDestination): void {
    Haptics.selection();
    if (dest.kind === 'todo' && dest.todoId) {
      this.onClose();
      this.onOpenTodo(dest.todoId);
      return;
    }
    if (dest.kind === 'session' && dest.machineId && dest.sessionId) {
      const pool = this.model.directorySessions.concat(this.model.sessions).concat(this.model.conversations);
      const existing = pool.find((r: ResourceRow) =>
        r.machine === dest.machineId && (r.session || r.id) === dest.sessionId
      );
      if (existing) {
        this.onClose();
        this.onOpenSession(existing);
        return;
      }
      const row = ResourceRow.from(
        Wire.payload(['id', 'session_id', 'machine_id', 'manager', 'title'],
          [dest.sessionId, dest.sessionId, dest.machineId, this.model.profile.manager, tr('agent_untitled')]),
        'session'
      );
      row.group = dest.group || this.model.profile.id;
      row.manager = this.model.profile.manager;
      row.machine = dest.machineId;
      row.session = dest.sessionId;
      this.onClose();
      this.onOpenSession(row);
      return;
    }
    if (dest.kind === 'url' && dest.url) {
      this.onClose();
      this.onOpenLink(dest.url);
    }
  }

  private cardRim(): ResourceColor {
    return this.env.dark ? (Colors.styleEdge || Colors.hairlineGlass) : PhoneStyle.cardBorder(this.env.dark);
  }

  @Builder interceptRow(item: PushInterceptItem, isP1: boolean = true) {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceS }) {
        Circle()
          .width(7)
          .height(7)
          .fill(isP1 ? Colors.needsMark : Colors.secondary)
          .margin({ top: 7 })
          .flexShrink(0)
          .accessibilityLevel('no')

        Column({ space: Tokens.spaceXxs }) {
          Text(item.summaries[0] || tr('push_intercepts_no_summary'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(3)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          ForEach(item.summaries.slice(1), (extra: string) => {
            Text(extra)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }, (extra: string, idx: number) => item.id + ':extra:' + String(idx))
          Text(
            [tr(pushInterceptReasonKey(item.record.reason)), item.record.manager.trim()]
              .filter((part: string) => !!part)
              .join(' · ')
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .maxLines(2)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Text(formatInterceptTime(item.timestampMs))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .maxLines(1)
          .flexShrink(0)
        if (this.destinationFor(item)) {
          SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary]).margin({ top: 3 }).flexShrink(0)
        }
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlBar })
      .alignItems(VerticalAlign.Top)
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(this.pressedItemId === item.id ? Colors.pressOverlay : Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.cardRim(),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .onTouch((event: TouchEvent) => {
      if (event.type === TouchType.Down) this.pressedItemId = item.id;
      else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
        if (this.pressedItemId === item.id) this.pressedItemId = '';
      }
    })
    .onClick(() => {
      const dest = this.destinationFor(item);
      if (dest) this.openDestination(dest);
    })
    .id('push.intercepts.row.' + item.id)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('push_intercepts_title'),
        subtitle: this.groups.total > 0 ? tr('push_intercepts_count_held').replace('{count}', String(this.groups.total)) : '',
        closeIdentity: 'push.intercepts.close',
        trailingLabel: this.supported ? tr('refresh') : '',
        trailingIdentity: 'push.intercepts.refresh',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => { void this.refreshAll(); }
      })

      if (!this.supported) {
        Column({ space: Tokens.spaceS }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph($r('sys.symbol.bell_slash')).fontSize('26vp').fontColor([Colors.secondary])
          }
          .width(56)
          .height(56)
          .borderRadius(Tokens.radiusPanel)
          .backgroundColor(Colors.control)

          Text(tr('push_intercepts_unsupported_title'))
            .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('navTitle'))
            .maxFontScale(Tokens.typeMaxScale('navTitle'))
            .lineHeight(Tokens.typeLineHeightVp('navTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(600)
            .fontColor(Colors.ink)
            .textAlign(TextAlign.Center)

          Text(tr('push_intercepts_unsupported_message'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
            .constraintSize({ maxWidth: 320 })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(Tokens.spaceXl)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('push.intercepts.unsupported')
      } else {
        Refresh({ refreshing: $$this.refreshing }) {
          Scroll() {
            Column({ space: Tokens.spaceM }) {
              // Low-Distraction Mode switch card
              Column({ space: Tokens.spaceXs }) {
                Row({ space: Tokens.spaceM }) {
                  Column({ space: Tokens.spaceXxs }) {
                    Text(tr('push_ln_mode_title'))
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                    Text(tr('push_ln_mode_subtitle'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                      .fontColor(Colors.secondary)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  if (this.lnModeLoaded) {
                    Toggle({ type: ToggleType.Switch, isOn: this.lnModeEnabled })
                      .selectedColor(Colors.action)
                      .enabled(!this.togglingMode)
                      .accessibilityText(tr('push_ln_mode_title'))
                      .onChange((val: boolean) => { Haptics.selection(); void this.toggleLnMode(val); })
                      .id('push.ln_mode.toggle')
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding(Tokens.spaceL)
              }
              .width('100%')
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .border({
                width: PhoneStyle.surfaceEdgeWidth(0.5),
                color: this.cardRim(),
                radius: PhoneStyle.cardRadius
              })
              .shadow(PhoneStyle.cardElevation(this.env.dark))

              if (this.failed) {
                Flex({
                  wrap: FlexWrap.Wrap,
                  alignItems: ItemAlign.Center,
                  alignContent: FlexAlign.Center,
                  space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
                }) {
                  Text(this.failureMessage || tr('push_intercepts_failed'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.danger)
                    .flexGrow(1)
                    .flexShrink(1)
                  Button(tr('retry'), { type: ButtonType.Normal })
                    .buttonStyle(ButtonStyleMode.TEXTUAL)
                    .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.link)
                    .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlBar))
                    .onClick(() => { Haptics.tap(); void this.refreshAll(); })
                    .id('push.intercepts.retry')
                }
                .width('100%')
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.dangerWash)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.danger, radius: PhoneStyle.cardRadius })
                .id('push.intercepts.error')
              }

              if (this.lnModeLoaded && !this.lnModeEnabled) {
                Row({ space: Tokens.spaceM }) {
                  SymbolGlyph($r('sys.symbol.bell'))
                    .fontSize('18vp')
                    .fontColor([Colors.secondary])
                    .flexShrink(0)
                  Text(tr('push_ln_mode_off_note'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                }
                .width('100%')
                .padding(Tokens.spaceL)
                .alignItems(VerticalAlign.Top)
                .backgroundColor(Colors.sheetCard)
                .borderRadius(PhoneStyle.cardRadius)
                .border({
                  width: PhoneStyle.surfaceEdgeWidth(0.5),
                  color: this.cardRim(),
                  radius: PhoneStyle.cardRadius
                })
                .shadow(PhoneStyle.cardElevation(this.env.dark))
                .id('push.intercepts.disabled')
              } else if (this.loading && this.groups.total === 0) {
                Row() {
                  LoadingProgress().width(28).height(28).color(Colors.link)
                }
                .width('100%')
                .padding(Tokens.spaceXl)
                .justifyContent(FlexAlign.Center)
                .id('push.intercepts.loading')
              } else if (this.groups.total === 0) {
                Column({ space: Tokens.spaceS }) {
                  SymbolGlyph($r('sys.symbol.bell_slash')).fontSize('26vp').fontColor([Colors.secondary])
                  Text(tr('push_intercepts_empty'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.secondary)
                    .textAlign(TextAlign.Center)
                }
                .width('100%')
                .padding(Tokens.spaceXl)
                .alignItems(HorizontalAlign.Center)
                .id('push.intercepts.empty')
              } else {
                if (this.groups.p1.length > 0) {
                  Column({ space: Tokens.spaceS }) {
                    Row({ space: Tokens.spaceS }) {
                      PersonaSectionLabel({
                        text: tr('push_intercepts_p1_header')
                      }).layoutWeight(1)
                      PersonaStatusPill({
                        tone: 'needs',
                        label: 'P1 · ' + String(this.groups.p1.length),
                        showDot: true
                      })
                    }
                    .width('100%')
                    .alignItems(VerticalAlign.Center)
                    ForEach(this.groups.p1, (item: PushInterceptItem) => {
                      this.interceptRow(item, true)
                    }, (item: PushInterceptItem) => item.id)
                  }
                  .width('100%')
                }

                if (this.groups.p2.length > 0) {
                  Column({ space: Tokens.spaceS }) {
                    Button({ type: ButtonType.Normal }) {
                      Row({ space: Tokens.spaceS }) {
                        PersonaSectionLabel({
                          text: tr('push_intercepts_p2_header')
                        }).layoutWeight(1)
                        PersonaStatusPill({
                          tone: 'neutral',
                          label: 'P2 · ' + String(this.groups.p2.length),
                          showDot: true
                        })
                        SymbolGlyph(this.p2Open ? Symbols.down : Symbols.expand)
                          .fontSize('12vp')
                          .fontColor([Colors.secondary])
                      }
                      .width('100%')
                      .constraintSize({ minHeight: Tokens.controlBar })
                    }
                    .width('100%')
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding(0)
                    .backgroundColor(Color.Transparent)
                    .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlBar))
                    .onClick(() => {
                      Haptics.selection();
                      this.p2Open = !this.p2Open;
                    })
                    .id('push.intercepts.p2.toggle')

                    if (this.p2Open) {
                      ForEach(this.groups.p2, (item: PushInterceptItem) => {
                        this.interceptRow(item, false)
                      }, (item: PushInterceptItem) => item.id)
                    }
                  }
                  .width('100%')
                }
              }
            }
            .width('100%')
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
          }
          .width('100%')
          .height('100%')
          .align(Alignment.TopStart)
        }
        .layoutWeight(1)
        .onRefreshing(() => {
          this.refreshing = true;
          void this.refreshAll();
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('push.intercepts.sheet')
  }
}
