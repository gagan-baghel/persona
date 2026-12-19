import { LengthMetrics } from '@kit.ArkUI';
import {
  countHighlightCategories,
  HighlightCategoryCounts,
  HighlightFilter,
  HighlightMark,
  highlightMarkLabelKey,
  highlightOriginLabelKey,
  HighlightShape,
  HIGHLIGHT_TIER_STYLE,
  HighlightTurnItem,
  normalizeHighlightMarks,
  turnMatchesHighlightFilter
} from '../core/TimelineHighlights';
import { Colors } from '../design/Colors';
import { PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface FilterChipOption {
  readonly id: HighlightFilter;
  readonly labelKey: string;
  readonly mark?: HighlightMark;
}

const SHEET_FILTER_OPTIONS: readonly FilterChipOption[] = [
  { id: 'important', labelKey: 'important_turns_filter_important' },
  { id: 'all', labelKey: 'important_turns_filter_all' },
  { id: 'needs_you', labelKey: 'timeline_mark_needs_you', mark: 'needs_you' },
  { id: 'starred', labelKey: 'timeline_mark_starred', mark: 'starred' },
  { id: 'decision', labelKey: 'timeline_mark_decision', mark: 'decision' },
  { id: 'conclusion', labelKey: 'timeline_mark_conclusion', mark: 'conclusion' }
];

@ComponentV2
export struct ImportantTurnsSheet {
  @Require @Param turns: HighlightTurnItem[];
  @Param pending: boolean = false;
  @Param jumpingTurnId: string = '';
  @Event onSelectTurn: (turn: HighlightTurnItem) => void = () => {};
  @Event onRequestPreview: (turn: HighlightTurnItem) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private filter: HighlightFilter = 'important';
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    this.requestTopPreviews();
  }

  @Monitor('turns', 'filter')
  onTurnsOrFilterChanged(): void {
    this.requestTopPreviews();
  }

  private requestTopPreviews(): void {
    const visible = this.filteredTurns;
    const limit = Math.min(12, visible.length);
    for (let i = 0; i < limit; i++) {
      if (visible[i].loadPreview) {
        this.onRequestPreview(visible[i]);
      }
    }
  }

  @Computed get counts(): HighlightCategoryCounts {
    return countHighlightCategories(this.turns);
  }

  @Computed get filteredTurns(): HighlightTurnItem[] {
    return this.turns.filter((turn: HighlightTurnItem) => turnMatchesHighlightFilter(turn, this.filter));
  }

  private countForFilter(id: HighlightFilter): number {
    const c = this.counts;
    if (id === 'all') return c.all;
    if (id === 'important') return c.important;
    if (id === 'needs_you') return c.needs_you;
    if (id === 'starred') return c.starred;
    if (id === 'decision') return c.decision;
    return c.conclusion;
  }

  private visibleFilterOptions(): FilterChipOption[] {
    return SHEET_FILTER_OPTIONS.filter((opt: FilterChipOption) => {
      if (opt.id === 'important' || opt.id === 'all') return true;
      return this.countForFilter(opt.id) > 0 || this.filter === opt.id;
    });
  }

  private pillToneForMark(mark: HighlightMark): PersonaStatusTone {
    if (mark === 'needs_you') return 'working';
    if (mark === 'starred') return 'working';
    if (mark === 'decision') return 'needs';
    return 'unread';
  }

  private colorForMark(mark: HighlightMark): ResourceColor {
    if (mark === 'needs_you') return Colors.workingMark;
    if (mark === 'starred') return Colors.working;
    if (mark === 'decision') return Colors.link;
    return Colors.unreadMark;
  }

  private turnTitle(turn: HighlightTurnItem): string {
    if (turn.preview && turn.preview.trim()) return turn.preview.trim();
    if (typeof turn.attachments === 'number' && turn.attachments > 0) {
      return tr('important_turns_attachments').replace('{count}', String(turn.attachments));
    }
    return tr('important_turns_turn').replace('{index}', String(turn.ordinal));
  }

  private turnAccessibilityLabel(turn: HighlightTurnItem): string {
    const parts: string[] = [tr('important_turns_turn').replace('{index}', String(turn.ordinal))];
    const originKey = highlightOriginLabelKey(turn.origin);
    if (originKey) parts.push(tr(originKey));
    for (const mark of normalizeHighlightMarks(turn.marks)) {
      parts.push(tr(highlightMarkLabelKey(mark)));
    }
    if (typeof turn.changedFiles === 'number' && turn.changedFiles > 0) {
      parts.push(tr('important_turns_changed_files').replace('{count}', String(turn.changedFiles)));
    }
    parts.push(this.turnTitle(turn));
    if (turn.answer) parts.push(turn.answer);
    return parts.join(', ');
  }

  @Builder microShapeGlyph(shape: HighlightShape, tint: ResourceColor) {
    if (shape === 'diamond') {
      Rect()
        .width(6)
        .height(6)
        .fill(tint)
        .rotate({ angle: 45 })
    } else if (shape === 'diamond-open') {
      Rect()
        .width(6)
        .height(6)
        .fill(Color.Transparent)
        .stroke(tint)
        .strokeWidth(1.5)
        .rotate({ angle: 45 })
    } else if (shape === 'star') {
      SymbolGlyph($r('sys.symbol.star_fill'))
        .fontSize('10vp')
        .fontColor([tint])
        .accessibilityLevel('no')
    } else {
      Rect()
        .width(6)
        .height(6)
        .radius(1)
        .fill(tint)
    }
  }

  @Builder filterChip(opt: FilterChipOption, selected: boolean, count: number, label: string) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceXs }) {
        if (opt.mark) {
          this.microShapeGlyph(
            HIGHLIGHT_TIER_STYLE[opt.mark].shape,
            selected ? Colors.selectedFilterInk : this.colorForMark(opt.mark)
          )
        }
        Text(label)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(selected ? FontWeight.Medium : FontWeight.Normal)
          .fontColor(selected ? Colors.selectedFilterInk : Colors.ink)
          .maxLines(1)
        Text(String(count))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(selected ? Colors.selectedFilterInk : Colors.secondary)
          .maxLines(1)
      }
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .alignItems(VerticalAlign.Center)
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .backgroundColor(selected ? Colors.selectedFilterFill : Colors.control)
    .borderRadius(Tokens.radiusCapsule)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: selected ? Colors.selectedFilterInk : PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCapsule
    })
    .accessibilityText(label + ' ' + String(count))
    .onClick(() => {
      Haptics.selection();
      this.filter = opt.id;
    })
    .id('important.turns.filter.' + opt.id)
  }

  @Builder turnCard(
    turn: HighlightTurnItem,
    normalizedMarks: HighlightMark[],
    originKey: string | null,
    changedFiles: number,
    isJumping: boolean
  ) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: Tokens.spaceS }) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          Text('#' + String(turn.ordinal))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(600)
            .fontColor(Colors.secondary)
            .margin({ right: Tokens.spaceXs })

          if (originKey) {
            PersonaStatusPill({
              tone: 'teal',
              label: tr(originKey)
            })
          }

          ForEach(normalizedMarks, (mark: HighlightMark) => {
            PersonaStatusPill({
              tone: this.pillToneForMark(mark),
              label: tr(highlightMarkLabelKey(mark)),
              symbol: mark === 'starred' ? $r('sys.symbol.star_fill') : undefined,
              showDot: mark !== 'starred'
            })
          }, (mark: HighlightMark) => turn.id + ':' + mark)

          if (changedFiles > 0) {
            PersonaStatusPill({
              tone: 'neutral',
              label: tr('important_turns_changed_files').replace('{count}', String(changedFiles))
            })
          }
        }
        .width('100%')

        Text(this.turnTitle(turn))
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .textAlign(TextAlign.Start)
          .width('100%')

        if (turn.answer) {
          Text(turn.answer)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .textAlign(TextAlign.Start)
            .width('100%')
        }

        if (isJumping) {
          Row({ space: Tokens.spaceXs }) {
            LoadingProgress().width(14).height(14)
            Text(tr('important_turns_loading_history'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
          }
          .width('100%')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(Tokens.spaceL)
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding(0)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .accessibilityText(this.turnAccessibilityLabel(turn))
    .onClick(() => {
      Haptics.tap();
      this.onSelectTurn(turn);
    })
    .id('important.turns.row.' + turn.id)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('important_turns_title'),
        closeIdentity: 'important.turns.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        ForEach(this.visibleFilterOptions(), (opt: FilterChipOption) => {
          this.filterChip(opt, this.filter === opt.id, this.countForFilter(opt.id), tr(opt.labelKey))
        }, (opt: FilterChipOption) => opt.id + ':' + String(this.countForFilter(opt.id)) + ':' + String(this.filter === opt.id))
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceS })

      if (this.pending) {
        Row({ space: Tokens.spaceS }) {
          LoadingProgress().width(16).height(16)
          Text(tr('important_turns_pending'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceS })
        .id('important.turns.pending')
      }

      if (this.filteredTurns.length === 0) {
        Column({ space: Tokens.spaceM }) {
          Text(this.counts.important === 0 ? tr('important_turns_empty') : tr('important_turns_filter_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)

          if (this.counts.important > 0 && this.filter !== 'important') {
            Button(tr('important_turns_show_all'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .onClick(() => {
                Haptics.selection();
                this.filter = 'important';
              })
              .id('important.turns.show_all')
          }
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .padding(Tokens.spaceXl)
        .id('important.turns.empty')
      } else {
        List({ space: Tokens.spaceM }) {
          ForEach(this.filteredTurns, (turn: HighlightTurnItem) => {
            ListItem() {
              this.turnCard(
                turn,
                normalizeHighlightMarks(turn.marks),
                highlightOriginLabelKey(turn.origin),
                typeof turn.changedFiles === 'number' && turn.changedFiles > 0 ? turn.changedFiles : 0,
                this.jumpingTurnId === turn.id
              )
            }
          }, (turn: HighlightTurnItem) => turn.id + ':' + String(turn.seq) + ':' + (turn.marks ? turn.marks.join(',') : '') + ':' + (turn.origin || '') + ':' + String(turn.changedFiles || 0) + ':' + String(turn.attachments || 0) + ':' + (this.jumpingTurnId === turn.id ? '1' : '0') + ':' + (turn.preview || '') + ':' + (turn.answer || ''))
        }
        .cachedCount(5)
        .width('100%')
        .layoutWeight(1)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceXl })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('important.turns.sheet')
  }
}
