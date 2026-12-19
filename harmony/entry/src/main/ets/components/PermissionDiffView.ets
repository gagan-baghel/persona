import type { PermissionDiff, PermissionDiffLine, PermissionDiffLineKind } from '../core/PermissionDiff';
import { PERMISSION_DIFF_MAX_LINES, permissionDiffTotals } from '../core/PermissionDiff';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct PermissionDiffView {
  @Require @Param diff: PermissionDiff;
  @Param requestKey: string = '';
  @Local private expanded: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Monitor('requestKey')
  resetDiffState(): void {
    this.expanded = false;
  }

  private allLines(short: boolean): PermissionDiffLine[] {
    const out: PermissionDiffLine[] = [];
    for (let i = 0; i < this.diff.changes.length; i++) {
      const change = this.diff.changes[i];
      if (i > 0 && out.length > 0) {
        out.push({ kind: 'hunk', text: '---' });
      }
      const chunk = short ? change.content.short : change.content.lines;
      for (const line of chunk) {
        out.push(line);
      }
    }
    return out;
  }

  private totalFullLines(): number {
    let total = 0;
    for (let i = 0; i < this.diff.changes.length; i++) {
      if (i > 0) total++;
      total += this.diff.changes[i].content.lines.length;
    }
    return total;
  }

  private totalShortLines(): number {
    return this.allLines(true).length;
  }

  private visibleLines(): PermissionDiffLine[] {
    if (this.expanded) return this.allLines(false);
    const shortLines = this.allLines(true);
    if (shortLines.length <= PERMISSION_DIFF_MAX_LINES) return shortLines;
    return shortLines.slice(0, PERMISSION_DIFF_MAX_LINES);
  }

  private lineText(line: PermissionDiffLine): string {
    if (line.kind === 'hunk' && /^\d+$/.test(line.text)) {
      return tr('perm_diff_unchanged').replace('{count}', line.text);
    }
    if (line.kind === 'add') return '+ ' + line.text;
    if (line.kind === 'remove') return '- ' + line.text;
    if (line.kind === 'hunk' || line.kind === 'file') return line.text;
    return '  ' + line.text;
  }

  private lineFill(kind: PermissionDiffLineKind): ResourceColor {
    if (kind === 'add') return Colors.codeAddedFill;
    if (kind === 'remove') return Colors.codeRemovedFill;
    if (kind === 'hunk' || kind === 'file') return Colors.codeHunk;
    return Color.Transparent;
  }

  private lineInk(kind: PermissionDiffLineKind): ResourceColor {
    if (kind === 'add') return Colors.diffAdded;
    if (kind === 'remove') return Colors.diffRemoved;
    if (kind === 'hunk' || kind === 'file') return Colors.secondary;
    return Colors.ink;
  }

  build() {
    Column({ space: 6 }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center
      }) {
        if (this.diff.path) {
          Text(this.diff.path)
            .fontFamily('monospace')
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_ALL)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .id('interaction.permission.diff.path')
        }
        Row({ space: 6 }) {
          if (permissionDiffTotals(this.diff).adds > 0) {
            Text('+' + String(permissionDiffTotals(this.diff).adds))
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.diffAdded)
          }
          if (permissionDiffTotals(this.diff).dels > 0) {
            Text('-' + String(permissionDiffTotals(this.diff).dels))
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.diffRemoved)
          }
        }
      }.width('100%')

      Column() {
        ForEach(this.visibleLines(), (line: PermissionDiffLine, index: number) => {
          Row() {
            Text(this.lineText(line))
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('codeBlock'))
              .maxFontScale(Tokens.typeMaxScale('codeBlock'))
              .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(this.lineInk(line.kind))
              .width('100%')
              .padding({ left: 8, right: 8, top: 2, bottom: 2 })
          }
          .width('100%')
          .backgroundColor(this.lineFill(line.kind))
        }, (line: PermissionDiffLine, index: number) => String(index) + ':' + line.kind + ':' + line.text)

        if (!this.expanded && this.totalShortLines() > PERMISSION_DIFF_MAX_LINES) {
          Button(tr('perm_diff_show_all').replace('{count}', String(this.totalFullLines())), {
            type: ButtonType.Normal,
            buttonStyle: ButtonStyleMode.TEXTUAL
          })
            .width('100%')
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .backgroundColor(Color.Transparent)
            .onClick(() => { this.expanded = true; })
            .id('interaction.permission.diff.expand')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .backgroundColor(Colors.codeCanvas)
      .borderRadius(10)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: 10 })
      .clip(true)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('interaction.permission.diff')
  }
}
