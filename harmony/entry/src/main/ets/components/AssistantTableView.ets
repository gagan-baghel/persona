import type { ExtensionPresentation } from '../core/ExtensionPresentation';
import type { ExtensionViewRecord } from '../core/ExtensionViewTree';
import {
  activeViewTableSort, cycleViewTableSort, resolveViewTable, UNSORTED_VIEW_TABLE, viewTableRowOrder
} from '../core/ViewTableRender';
import type { ViewTableBadge, ViewTablePresentation, ViewTableSort, ViewTableSortDirection } from '../core/ViewTableRender';
import { Colors } from '../design/Colors';
import { IconActions } from '../design/IconActions';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';

function toneInk(tone: string): ResourceColor {
  if (tone === 'positive') return Colors.positive;
  if (tone === 'caution') return Colors.working;
  if (tone === 'danger') return Colors.danger;
  if (tone === 'accent') return Colors.link;
  return Colors.ink;
}

function badgeTone(badge: ViewTableBadge | undefined): string {
  if (!badge) return '';
  if (badge.tone) return badge.tone;
  if (['green', 'teal', 'cyan'].includes(badge.color)) return 'positive';
  if (['yellow', 'orange', 'amber'].includes(badge.color)) return 'caution';
  if (['red', 'pink'].includes(badge.color)) return 'danger';
  if (['blue', 'purple', 'indigo'].includes(badge.color)) return 'accent';
  return 'neutral';
}

@ComponentV2
export struct AssistantTableView {
  @Require @Param model: ExtensionPresentation;
  @Require @Param item: ExtensionViewRecord;
  @Param contentRevision: number = 0;
  @Param compact: boolean = false;
  @Param unified: boolean = false;
  @Local private sort: ViewTableSort = UNSORTED_VIEW_TABLE;

  @Computed get display(): ViewTablePresentation {
    const _revision = this.contentRevision;
    const _dataRevision = this.model.dataModelRevision;
    return resolveViewTable(this.item, this.model.dataModel || {});
  }

  @Computed get rowOrder(): number[] { return viewTableRowOrder(this.display, this.sort); }

  @Computed get columnIndexes(): number[] {
    return this.display.table.columns.map((_column, index: number): number => index);
  }

  @Monitor('contentRevision', 'item')
  tableChanged(): void {
    if (activeViewTableSort(this.display, this.sort) === UNSORTED_VIEW_TABLE) this.sort = UNSORTED_VIEW_TABLE;
  }

  private columnTitle(index: number): string { return this.display.table.columns[index]?.title || ''; }

  private alignEnd(column: number): boolean { return this.display.table.columns[column]?.align === 'end'; }

  private sortDirection(column: number): ViewTableSortDirection {
    const current = activeViewTableSort(this.display, this.sort);
    return current.column === column ? current.direction : 'none';
  }

  private sortDescription(column: number): string {
    const direction = this.sortDirection(column);
    if (direction === 'asc') return tr('extension_ui_table_sort_ascending');
    if (direction === 'desc') return tr('extension_ui_table_sort_descending');
    return tr('extension_ui_table_sort_none');
  }

  private toggleSort(column: number): void {
    if (!this.display.table.sortable || column >= this.display.table.columns.length) return;
    this.sort = cycleViewTableSort(this.display, this.sort, column);
    Haptics.selection();
  }

  private cellInk(row: number, column: number): ResourceColor {
    return toneInk(this.display.stylesByRow.get(row)?.get(column)?.tone || '');
  }

  private badge(row: number, column: number): ViewTableBadge | undefined {
    return this.display.stylesByRow.get(row)?.get(column)?.badge;
  }

  private badgeWash(badge: ViewTableBadge | undefined): ResourceColor {
    const tone = badgeTone(badge);
    if (tone === 'positive') return this.unified ? Colors.v35TealFormulaWash : Colors.unreadWash;
    if (tone === 'caution') return this.unified ? Colors.v35OchreWash : Colors.workingWash;
    if (tone === 'danger') return this.unified ? Colors.v35TerracottaWash : Colors.dangerWash;
    if (!badge?.tone && (badge?.color === 'purple' || badge?.color === 'indigo')) return Colors.v35IrisWash;
    if (tone === 'accent') return Colors.v35SlateTileWash;
    return this.unified ? Colors.v35Wash : Colors.control;
  }

  @Builder private heading(column: number) {
    Text(this.columnTitle(column))
      .fontSize(Tokens.typeSize('secondary', this.compact))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .lineHeight(Tokens.typeLineHeightVp('secondary', nativeEnvironment.fontScale, this.compact))
      .fontWeight(FontWeight.Bold)
      .maxLines(this.display.table.sortable ? 1 : undefined)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
      .textAlign(this.alignEnd(column) ? TextAlign.End : TextAlign.Start)
      .fontColor(Colors.ink)
      .width('100%')
  }

  @Builder private header(column: number) {
    if (this.display.table.sortable) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.fine }) {
          Row() { this.heading(column) }.layoutWeight(1)
          SymbolGlyph(IconActions.symbol('extension_ui_table_sort_ascending'))
            .fontSize(Tokens.cappedFontVp('caption', nativeEnvironment.fontScale, this.compact))
            .fontColor([this.sortDirection(column) === 'asc' ? Colors.link : Colors.secondary])
            .visibility(this.sortDirection(column) === 'desc' ? Visibility.Hidden : Visibility.Visible)
          SymbolGlyph(IconActions.symbol('extension_ui_table_sort_descending'))
            .fontSize(Tokens.cappedFontVp('caption', nativeEnvironment.fontScale, this.compact))
            .fontColor([this.sortDirection(column) === 'desc' ? Colors.link : Colors.secondary])
            .visibility(this.sortDirection(column) === 'asc' ? Visibility.Hidden : Visibility.Visible)
        }.width('100%')
      }
      .width(Tokens.markdownTableCell)
      .constraintSize({ minHeight: Tokens.touch })
      .padding(Tokens.gap)
      .accessibilityText(this.columnTitle(column))
      .accessibilityDescription(this.sortDescription(column))
      .onClick(() => this.toggleSort(column))
    } else {
      Column() { this.heading(column) }.width(Tokens.markdownTableCell).padding(Tokens.gap)
    }
  }

  @Builder private cell(row: number, column: number) {
    Column({ space: Tokens.fine }) {
      Text(this.display.table.rows[row]?.[column] || '')
        .fontSize(Tokens.typeSize('secondary', this.compact))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', nativeEnvironment.fontScale, this.compact))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(this.cellInk(row, column))
        .textAlign(this.alignEnd(column) ? TextAlign.End : TextAlign.Start)
        .width('100%')
      if (this.badge(row, column)?.text) {
        Text(this.badge(row, column)?.text || '')
          .fontSize(Tokens.typeSize('badge', this.compact))
          .minFontScale(Tokens.typeMinScale('badge'))
          .maxFontScale(Tokens.typeMaxScale('badge'))
          .fontWeight(FontWeight.Medium)
          .fontColor(toneInk(badgeTone(this.badge(row, column))))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .padding({ left: Tokens.gap, right: Tokens.gap, top: Tokens.fine, bottom: Tokens.fine })
          .backgroundColor(this.badgeWash(this.badge(row, column)))
          .borderRadius(Tokens.radiusCapsule)
      }
    }
    .alignItems(this.alignEnd(column) ? HorizontalAlign.End : HorizontalAlign.Start)
    .width(Tokens.markdownTableCell)
    .padding(Tokens.gap)
    .border({ width: Tokens.divider, color: Colors.divider })
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.display.table.caption) {
        Text(this.display.table.caption || '')
          .fontSize(Tokens.typeSize('caption', this.compact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', nativeEnvironment.fontScale, this.compact))
          .fontColor(Colors.secondary)
      }
      Scroll() {
        Column() {
          Row() {
            ForEach(this.columnIndexes, (column: number) => this.header(column), (column: number) => String(column))
          }
          ForEach(this.rowOrder, (row: number) => {
            Row() {
              ForEach(this.columnIndexes, (column: number) => this.cell(row, column), (column: number) => String(column))
            }.alignItems(VerticalAlign.Top)
          }, (row: number) => String(row))
        }
      }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Auto).width('100%')
    }.width('100%')
  }
}
