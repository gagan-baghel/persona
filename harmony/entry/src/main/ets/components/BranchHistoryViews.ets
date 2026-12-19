import { i18n } from '@kit.LocalizationKit';
import type { BranchBannerState, BranchGroupMeta, BranchSwitcherState, BranchVersionEntry, TailBranchSummary } from '../core/RewindEdit';
import { formatWhen, isMeaningfulTime, parseTimeMs } from '../core/TimeRule';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { SessionRevision } from '../models/SessionRevision';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function formatBranchTimestamp(raw: string | undefined, nowMs: number = Date.now()): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  const ms = parseTimeMs(trimmed);
  if (!Number.isFinite(ms)) return trimmed;
  if (!isMeaningfulTime(ms, nowMs)) return '';
  return formatWhen(ms, nowMs, i18n.System.getSystemLanguage());
}

@ComponentV2
export struct BranchSwitcherPill {
  @Require @Param itemId: string;
  @Require @Param switcher: BranchSwitcherState;
  @Param loading: boolean = false;
  @Param showPicker: boolean = false;
  @Event onStep: (groupId: string, delta: -1 | 1) => void = () => {};
  @Event onOpenPicker: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal }) {
        SymbolGlyph(Symbols.collapse)
          .fontSize('12vp')
          .fontColor([this.switcher.can_prev && !this.loading ? Colors.ink : Colors.tertiary])
      }
      .padding({ left: Tokens.spaceS, right: Tokens.spaceXs })
      .constraintSize({ minHeight: Tokens.controlCompact, minWidth: 28 })
      .responseRegion({ x: -8, y: -4, width: Tokens.controlBar, height: Tokens.controlBar })
      .backgroundColor(Color.Transparent)
      .enabled(this.switcher.can_prev && !this.loading)
      .accessibilityText(tr('branch_prev_version'))
      .onClick(() => {
        Haptics.tap();
        this.onStep(this.switcher.group_id, -1);
      })
      .id('chat.branch.prev.' + this.itemId)

      Text(String(this.switcher.current_index) + '/' + String(this.switcher.total))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontFeature(Tokens.tabularNumerals)
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.secondary)
        .maxLines(1)
        .onClick(() => {
          if (this.showPicker && !this.loading) {
            Haptics.tap();
            this.onOpenPicker();
          }
        })
        .id('chat.branch.count.' + this.itemId)

      Button({ type: ButtonType.Normal }) {
        SymbolGlyph(Symbols.expand)
          .fontSize('12vp')
          .fontColor([this.switcher.can_next && !this.loading ? Colors.ink : Colors.tertiary])
      }
      .padding({ left: Tokens.spaceXs, right: Tokens.spaceS })
      .constraintSize({ minHeight: Tokens.controlCompact, minWidth: 28 })
      .responseRegion({ x: -8, y: -4, width: Tokens.controlBar, height: Tokens.controlBar })
      .backgroundColor(Color.Transparent)
      .enabled(this.switcher.can_next && !this.loading)
      .accessibilityText(tr('branch_next_version'))
      .onClick(() => {
        Haptics.tap();
        this.onStep(this.switcher.group_id, 1);
      })
      .id('chat.branch.next.' + this.itemId)
    }
    .alignItems(VerticalAlign.Center)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusCapsule)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.radiusCapsule })
    .accessibilityText(
      tr('branch_version_a11y')
        .replace('{current}', String(this.switcher.current_index))
        .replace('{total}', String(this.switcher.total)),
    )
    .id('chat.branch.switcher.' + this.itemId)
  }
}

@ComponentV2
export struct HistoryBranchBanner {
  @Require @Param viewingHistory: boolean;
  @Param banner: BranchBannerState | null = null;
  @Param branchLoading: boolean = false;
  @Param branchError: string = '';
  @Param branchPartial: boolean = false;
  @Param archivedNoticeCurrent: number = 0;
  @Param archivedNoticeTotal: number = 0;
  @Param bannerId: string = 'chat.branch.banner';
  @Param returnId: string = 'chat.branch.return';
  @Event onRetry: () => void = () => {};
  @Event onReturn: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    if (this.viewingHistory || this.branchLoading || !!this.branchError) {
      Column({ space: Tokens.spaceXs }) {
        if (this.branchLoading) {
          Row({ space: Tokens.spaceS }) {
            LoadingProgress().width(16).height(16).color(Colors.secondary)
            Text(tr('branch_loading_history'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .layoutWeight(1)
              .maxLines(2)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
          .id('chat.branch.loading')
        }
        if (this.branchError && !this.viewingHistory) {
          Row({ space: Tokens.spaceS }) {
            Text(trError(this.branchError))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
              .maxLines(3)
              .id('chat.branch.error')
            Button(tr('retry'), { type: ButtonType.Capsule })
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.link)
              .backgroundColor(Colors.surface)
              .constraintSize({ minHeight: Tokens.controlCompact })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .labelStyle({
                maxLines: 1,
                minFontSize: 10,
                maxFontSize: Tokens.typeSize('label', this.env.isCompactSlab),
                overflow: TextOverflow.Ellipsis,
              })
              .onClick(() => {
                Haptics.tap();
                this.onRetry();
              })
              .id('chat.branch.retry')
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
        } else if (this.viewingHistory) {
          Row({ space: Tokens.spaceS }) {
            Text(
              this.banner !== null
                ? tr('branch_viewing_banner')
                    .replace('{current}', String(this.banner.version_index))
                    .replace('{total}', String(this.banner.total))
                : tr('branch_viewing_readonly_uncounted'),
            )
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(2)
              .layoutWeight(1)
              .id('chat.branch.banner.text')
            Button(
              this.banner !== null
                ? tr('branch_return_current')
                    .replace('{current}', String(this.banner.return_version_index))
                    .replace('{total}', String(this.banner.total))
                : tr('branch_return_current_short'),
              { type: ButtonType.Capsule },
            )
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.onAction)
              .backgroundColor(Colors.action)
              .constraintSize({ minHeight: Tokens.controlCompact })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .labelStyle({
                maxLines: 1,
                minFontSize: 10,
                maxFontSize: Tokens.typeSize('label', this.env.isCompactSlab),
                overflow: TextOverflow.Ellipsis,
              })
              .onClick(() => {
                Haptics.tap();
                this.onReturn();
              })
              .id(this.returnId)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
          if (this.archivedNoticeCurrent > 0 && this.archivedNoticeTotal > 1) {
            Text(
              tr('branch_archived_notice')
                .replace('{current}', String(this.archivedNoticeCurrent))
                .replace('{total}', String(this.archivedNoticeTotal)),
            )
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .width('100%')
              .id('chat.branch.archived_notice')
          }
          if (this.branchPartial) {
            Text(tr('branch_partial_notice'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .width('100%')
          }
        }
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .backgroundColor(Colors.control)
      .border({ width: { bottom: PhoneStyle.surfaceEdgeWidth(0.5) }, color: Colors.divider })
      .id(this.bannerId)
    }
  }
}

@ComponentV2
export struct HistoryReadOnlyComposer {
  @Require @Param surfaceFill: ResourceColor;
  @Require @Param rimColor: ResourceColor;
  @Event onReturn: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row({ space: Tokens.spaceM }) {
      Text(tr('branch_composer_readonly'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
        .maxLines(2)
        .layoutWeight(1)
        .id('chat.branch.composer_readonly.text')
      Button(tr('branch_return_current_short'), { type: ButtonType.Capsule })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .constraintSize({ minHeight: Tokens.controlCompact })
        .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
        .labelStyle({
          maxLines: 1,
          minFontSize: 11,
          maxFontSize: Tokens.typeSize('buttonSecondary', this.env.isCompactSlab),
          overflow: TextOverflow.Ellipsis,
        })
        .onClick(() => {
          Haptics.tap();
          this.onReturn();
        })
        .id('chat.branch.composer_return')
    }
    .width('100%')
    .alignItems(VerticalAlign.Center)
    .padding({ left: Tokens.spaceL, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(this.surfaceFill)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.rimColor, radius: Tokens.radiusPanel })
    .borderRadius(Tokens.radiusPanel)
    .id('chat.branch.composer_readonly')
  }
}

@ComponentV2
export struct RewoundTailRow {
  @Require @Param count: number;
  @Param enabledState: boolean = true;
  @Param rowId: string = 'chat.branch.tail_disclosure';
  @Event onOpen: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row() {
      Button({ type: ButtonType.Capsule }) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph(IconActions.symbol('back'))
            .fontSize('13vp')
            .fontColor([Colors.secondary])
          Text(tr('branch_rewound_tail').replace('{count}', String(this.count)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .alignItems(VerticalAlign.Center)
      }
      .constraintSize({ minHeight: Tokens.controlCompact })
      .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .backgroundColor(Colors.control)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.radiusCapsule })
      .enabled(this.enabledState)
      .onClick(() => {
        Haptics.tap();
        this.onOpen();
      })
      .id(this.rowId)
    }
    .width('100%')
    .justifyContent(FlexAlign.Center)
    .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
  }
}

@ComponentV2
export struct BranchHistorySheet {
  @Require @Param revisions: SessionRevision;
  @Param group: BranchGroupMeta | undefined = undefined;
  @Param tailBranches: readonly TailBranchSummary[] = [];
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private pickVersion(entry: BranchVersionEntry): void {
    Haptics.tap();
    this.onClose();
    if (entry.current) {
      this.revisions.returnToCurrentBranch();
    } else if (entry.branch_id && this.group) {
      void this.revisions.openArchivedItem(this.group.group_id, entry.branch_id, entry.version_index, this.group.total);
    }
  }

  private pickTail(tail: TailBranchSummary): void {
    Haptics.tap();
    this.onClose();
    void this.revisions.openTailBranch(tail.branch_id);
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('branch_history_picker_title'),
        closeIdentity: 'chat.branch.sheet.close',
        showDivider: true,
        onClose: () => this.onClose(),
      })

      List({ space: Tokens.spaceS }) {
        if (this.group && this.group.versions.length > 1) {
          ForEach(this.group.versions.slice(), (entry: BranchVersionEntry, index: number) => {
            ListItem() {
              Row({ space: Tokens.spaceM }) {
                Text(String(entry.version_index) + '/' + String(this.group!.total))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontWeight(600)
                  .fontColor(entry.current ? Colors.link : Colors.secondary)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                  .backgroundColor(entry.current ? Colors.selection : Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
                Column({ space: Tokens.spaceXxs }) {
                  Text(entry.preview || tr('branch_history_picker_title'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  if (formatBranchTimestamp(entry.created_at)) {
                    Text(formatBranchTimestamp(entry.created_at))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .maxLines(1)
                  }
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
                SymbolGlyph(entry.current ? Symbols.check : Symbols.expand)
                  .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor([entry.current ? Colors.link : Colors.tertiary])
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .onClick(() => this.pickVersion(entry))
              .id('chat.branch.sheet.version.' + String(index))
            }
          }, (entry: BranchVersionEntry, index: number) => (entry.branch_id || 'current') + ':' + String(entry.version_index) + ':' + String(index))
        }

        if (this.tailBranches.length > 0 && !(this.group && this.group.versions.length > 1)) {
          ForEach(this.tailBranches.slice(), (tail: TailBranchSummary, index: number) => {
            ListItem() {
              Row({ space: Tokens.spaceM }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(tail.preview || tr('branch_history_picker_title'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  if (formatBranchTimestamp(tail.created_at)) {
                    Text(formatBranchTimestamp(tail.created_at))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .maxLines(1)
                  }
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
                SymbolGlyph(Symbols.expand)
                  .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor([Colors.tertiary])
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .onClick(() => this.pickTail(tail))
              .id('chat.branch.sheet.tail.' + String(index))
            }
          }, (tail: TailBranchSummary, index: number) => tail.branch_id + ':' + String(index))
        }
      }
      .width('100%')
      .layoutWeight(1)
      .cachedCount(5)
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('chat.branch.sheet')
  }
}
