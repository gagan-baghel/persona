import { pasteboard } from '@kit.BasicServicesKit';
import {
  appendTableRows,
  createTableSheet,
  DelimitedTableParser,
  detectTableDelimiter,
  estimateColumnWidths,
  filterTableRows,
  isNumericCell,
  sortTableRowIndices,
  spreadsheetColumnName,
  TableSheetModel,
  TableSortDirection
} from '../core/TableFile';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface SelectedTableCell {
  row: number;
  column: number;
  header: string;
  value: string;
}

/** Native delimited table viewer (CSV/TSV) with sticky sortable header, frozen row numbers, search, and cell inspection. */
@ComponentV2
export struct TableFileView {
  @Require @Param text: string;
  @Param fileName: string = 'table.csv';
  @Param hasMore: boolean = false;
  @Param loadingMore: boolean = false;
  @Event onLoadMore: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private sheet: TableSheetModel = createTableSheet('table');
  @Local private columnWidths: number[] = [];
  @Local private searchQuery: string = '';
  @Local private sortColumn: number = -1;
  @Local private sortDirection: TableSortDirection = 'asc';
  @Local private visibleIndices: number[] = [];
  @Local private selectedCell: SelectedTableCell | undefined = undefined;
  @Local private scrollX: number = 0;

  private hScroller: Scroller = new Scroller();
  private lastParsedSignature: string = '';

  aboutToAppear(): void {
    this.rebuildSheet();
  }

  @Monitor('text', 'fileName')
  sourceChanged(): void {
    this.rebuildSheet();
  }

  private rebuildSheet(): void {
    const sig = this.fileName + '\u0000' + String(this.text.length) + '\u0000' + this.text.slice(0, 128);
    if (sig === this.lastParsedSignature && this.text.length > 0) return;
    this.lastParsedSignature = sig;

    const firstBreak = this.text.indexOf('\n');
    const firstLine = firstBreak >= 0 ? this.text.slice(0, firstBreak) : this.text.slice(0, 4096);
    const delimiter = detectTableDelimiter(this.fileName, firstLine);
    const parser = new DelimitedTableParser(delimiter);
    const parsedRows = parser.feed(this.text, !this.hasMore);
    const nextSheet = createTableSheet(this.fileName);
    appendTableRows(nextSheet, parsedRows);
    this.sheet = nextSheet;
    this.columnWidths = estimateColumnWidths(nextSheet);
    this.selectedCell = undefined;
    this.recomputeVisibleRows();
  }

  private recomputeVisibleRows(): void {
    const filtered = filterTableRows(this.sheet.rows, this.searchQuery);
    this.visibleIndices = this.sortColumn >= 0
      ? sortTableRowIndices(this.sheet.rows, filtered, this.sortColumn, this.sortDirection)
      : filtered;
  }

  private toggleSort(column: number): void {
    if (this.sortColumn !== column) {
      this.sortColumn = column;
      this.sortDirection = 'asc';
    } else if (this.sortDirection === 'asc') {
      this.sortDirection = 'desc';
    } else {
      this.sortColumn = -1;
      this.sortDirection = 'asc';
    }
    this.recomputeVisibleRows();
  }

  private columnHeaderLabel(column: number): string {
    if (this.sheet.rows.length > 0 && column < this.sheet.rows[0].length) {
      const text = this.sheet.rows[0][column].trim();
      if (text) return text;
    }
    return spreadsheetColumnName(column);
  }

  private cellValue(row: number, column: number): string {
    if (row < 0 || row >= this.sheet.rows.length) return '';
    const cells = this.sheet.rows[row];
    return column >= 0 && column < cells.length ? cells[column] : '';
  }

  private rowNumberWidth(): number {
    const digits = String(Math.max(10, this.sheet.rows.length)).length;
    return Math.max(46, digits * 10 + 18);
  }

  private totalContentWidth(): number {
    let total = this.rowNumberWidth();
    for (let i = 0; i < this.columnWidths.length; i++) {
      total += this.columnWidths[i];
    }
    return Math.max(total, 300);
  }

  private columnIndexes(): number[] {
    const indexes: number[] = [];
    for (let i = 0; i < this.sheet.columns; i++) indexes.push(i);
    return indexes;
  }

  private async copySelectedCell(): Promise<void> {
    const cell = this.selectedCell;
    if (!cell) return;
    try {
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, cell.value)
      );
      this.getUIContext().getPromptAction().showToast({ message: tr('rich_media_table_copied') });
    } catch (_) {}
  }

  build() {
    Column({ space: Tokens.gap }) {
      Search({ value: this.searchQuery, placeholder: tr('rich_media_table_search') })
        .textFont({ size: Tokens.typeSize('bodyUi', this.env.isCompactSlab) })
        .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .constraintSize({ minHeight: Tokens.touch })
        .onChange((value: string): void => {
          this.searchQuery = value;
          this.recomputeVisibleRows();
        })
        .id('file.table.search')

      if (this.sheet.rows.length === 0) {
        Text(tr('rich_media_table_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.page)
          .layoutWeight(1)
      } else {
        Scroll(this.hScroller) {
          Column() {
            Row() {
              Text('#')
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
                .textAlign(TextAlign.End)
                .padding({ left: 6, right: 8 })
                .width(this.rowNumberWidth())
                .constraintSize({ minHeight: 38 })
                .backgroundColor(Colors.grouped)
                .border({ width: { right: 0.5, bottom: 1 }, color: Colors.divider })
                .translate({ x: this.scrollX })
                .zIndex(2)

              ForEach(this.columnIndexes(), (col: number) => {
                Row({ space: 4 }) {
                  Text(this.columnHeaderLabel(col))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .layoutWeight(1)
                  if (this.sortColumn === col) {
                    Text(this.sortDirection === 'asc' ? '↑' : '↓')
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.link)
                  }
                }
                .padding({ left: 10, right: 10 })
                .width(col < this.columnWidths.length ? this.columnWidths[col] : 120)
                .constraintSize({ minHeight: 38 })
                .backgroundColor(Colors.grouped)
                .border({ width: { right: 0.5, bottom: 1 }, color: Colors.divider })
                .onClick((): void => {
                  this.toggleSort(col);
                })
              }, (col: number) => 'hdr:' + String(col))
            }
            .width(this.totalContentWidth())
            .id('file.table.header')

            List() {
              ForEach(this.visibleIndices, (rowIndex: number) => {
                ListItem() {
                  Row() {
                    Text(String(rowIndex + 1))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontFeature(Tokens.tabularNumerals)
                      .fontColor(Colors.secondary)
                      .textAlign(TextAlign.End)
                      .padding({ left: 6, right: 8 })
                      .width(this.rowNumberWidth())
                      .constraintSize({ minHeight: 36 })
                      .backgroundColor(Colors.surface)
                      .border({ width: { right: 0.5, bottom: 0.5 }, color: Colors.divider })
                      .translate({ x: this.scrollX })
                      .zIndex(2)

                    ForEach(this.columnIndexes(), (col: number) => {
                      Text(this.cellValue(rowIndex, col))
                        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('secondary'))
                        .maxFontScale(Tokens.typeMaxScale('secondary'))
                        .fontFeature(Tokens.tabularNumerals)
                        .fontColor(Colors.ink)
                        .textAlign(isNumericCell(this.cellValue(rowIndex, col)) ? TextAlign.End : TextAlign.Start)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .padding({ left: 10, right: 10 })
                        .width(col < this.columnWidths.length ? this.columnWidths[col] : 120)
                        .constraintSize({ minHeight: 36 })
                        .backgroundColor(
                          this.selectedCell && this.selectedCell.row === rowIndex && this.selectedCell.column === col
                            ? Colors.control
                            : Colors.surface
                        )
                        .border({ width: { right: 0.5, bottom: 0.5 }, color: Colors.divider })
                        .onClick((): void => {
                          this.selectedCell = {
                            row: rowIndex,
                            column: col,
                            header: this.columnHeaderLabel(col),
                            value: this.cellValue(rowIndex, col)
                          };
                        })
                    }, (col: number) => String(rowIndex) + ':' + String(col))
                  }
                  .width(this.totalContentWidth())
                }
              }, (rowIndex: number) => String(rowIndex))
            }
            .width(this.totalContentWidth())
            .layoutWeight(1)
            .onReachEnd((): void => {
              if (this.hasMore && !this.loadingMore) {
                this.onLoadMore();
              }
            })
          }
          .width(this.totalContentWidth())
          .height('100%')
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Auto)
        .onDidScroll((): void => {
          const offset = this.hScroller.currentOffset();
          if (offset) {
            const x = Math.max(0, offset.xOffset);
            if (Math.abs(x - this.scrollX) > 0.5) {
              this.scrollX = x;
            }
          }
        })
        .width('100%')
        .layoutWeight(1)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusControl)
        .border({ width: 0.5, color: Colors.divider, radius: Tokens.radiusControl })
        .clip(true)
      }

      if (this.selectedCell) {
        Row({ space: Tokens.gap }) {
          Column({ space: 2 }) {
            Text(this.selectedCell.header + ' · #' + String(this.selectedCell.row + 1))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .maxLines(1)
            Text(this.selectedCell.value)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .copyOption(CopyOptions.LocalDevice)
              .maxLines(3)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(IconActions.symbol('copy')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('copy', false)])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('rich_media_table_copy_cell'))
          .bindTips(tr('rich_media_table_copy_cell'))
          .onClick((): void => {
            void this.copySelectedCell();
          })
          .id('file.table.copy_cell')
        }
        .width('100%')
        .padding(Tokens.inset)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
      }

      Row({ space: Tokens.gap }) {
        Text(
          tr('rich_media_table_summary')
            .replace('{1}', String(this.visibleIndices.length))
            .replace('{2}', String(this.sheet.columns)) +
          (this.sheet.capped ? ' · ' + tr('rich_media_table_capped').replace('{1}', String(this.sheet.rows.length)) : '')
        )
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .layoutWeight(1)

        if (this.hasMore) {
          Button(tr('rich_media_table_load_more'), { buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .enabled(!this.loadingMore)
            .onClick((): void => {
              this.onLoadMore();
            })
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
      .id('file.table.footer')
    }
    .width('100%')
    .height('100%')
    .id('file.table.root')
  }
}
