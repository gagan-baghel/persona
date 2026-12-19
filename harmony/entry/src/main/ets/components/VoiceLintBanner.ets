import type {
  VoiceAutoFixCode,
  VoiceLintHardBlock,
  VoiceLintReport,
  VoiceLintSoftHint
} from '../models/VoiceLintWire';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Disclosure } from './Disclosure';

/**
 * Deterministic outbound voice-gate diagnostics banner for permission approval cards.
 *
 * Renders high-severity `hard_blocks` prominently at the top in a red alert box with
 * source-vs-draft clause comparison and an explicit acknowledgement checkbox, plus a
 * collapsed `Disclosure` section for non-blocking `soft_hints` and pre-card `auto_fixes`.
 */
@ComponentV2
export struct VoiceLintBanner {
  @Param report: VoiceLintReport | undefined = undefined;
  @Param acked: boolean = false;
  @Param edited: boolean = false;
  @Param disabled: boolean = false;
  @Param occurrenceKey: string = '';
  @Param identityPrefix: string = 'interaction.permission.voice_lint';
  @Event onAckChange: (next: boolean) => void = (_next: boolean) => {};
  @Local private softOpen: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Monitor('occurrenceKey')
  private onOccurrenceChanged(): void {
    this.softOpen = false;
  }

  private hardBlocks(): VoiceLintHardBlock[] {
    return this.report?.hard_blocks ? this.report.hard_blocks.slice() : [];
  }

  private softHints(): VoiceLintSoftHint[] {
    return this.report?.soft_hints ? this.report.soft_hints.slice() : [];
  }

  private autoFixes(): VoiceAutoFixCode[] {
    return this.report?.auto_fixes ? this.report.auto_fixes.slice() : [];
  }

  private hasAnyDiagnostics(): boolean {
    return this.hardBlocks().length > 0 || this.softHints().length > 0 || this.autoFixes().length > 0;
  }

  private autoFixLabel(code: VoiceAutoFixCode): string {
    if (code === 'cjk_latin_space') return tr('voice_lint_auto_fix_cjk_latin_space');
    if (code === 'trailing_period') return tr('voice_lint_auto_fix_trailing_period');
    return String(code);
  }

  private softHeaderLabel(): string {
    const count = this.softHints().length;
    if (count > 0) {
      return tr('voice_lint_soft_hints_title').replace('{count}', String(count));
    }
    return tr('voice_lint_auto_fixes_title');
  }

  @Builder hardBlockItem(hb: VoiceLintHardBlock, idx: number) {
    Column({ space: Tokens.spaceXs }) {
      Text(hb.msg || String(hb.code))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink)
        .wordBreak(WordBreak.BREAK_WORD)
        .width('100%')
        .id(this.identityPrefix + '.hard_block.' + String(idx))

      if (hb.source_clause || hb.out_clause) {
        Column({ space: Tokens.spaceXs }) {
          if (hb.source_clause) {
            Column({ space: Tokens.spaceXxs }) {
              Text(tr('voice_lint_source_label'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .width('100%')
              Text(hb.source_clause)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .width('100%')
            }
            .width('100%')
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusBadge)
            .alignItems(HorizontalAlign.Start)
            .id(this.identityPrefix + '.source_clause.' + String(idx))
          }
          if (hb.out_clause) {
            Column({ space: Tokens.spaceXxs }) {
              Text(tr('voice_lint_draft_label'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.danger)
                .width('100%')
              Text(hb.out_clause)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .width('100%')
            }
            .width('100%')
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusBadge)
            .alignItems(HorizontalAlign.Start)
            .id(this.identityPrefix + '.out_clause.' + String(idx))
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  build() {
    if (this.hasAnyDiagnostics()) {
      Column({ space: Tokens.spaceS }) {
        if (this.hardBlocks().length > 0) {
          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
                .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.danger])
                .accessibilityLevel('no')
              Text(tr('voice_lint_hard_block_title').replace('{count}', String(this.hardBlocks().length)))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.danger)
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)

            Column({ space: Tokens.spaceS }) {
              ForEach(
                this.hardBlocks().slice(),
                (hb: VoiceLintHardBlock, idx: number) => this.hardBlockItem(hb, idx),
                (hb: VoiceLintHardBlock, idx: number) =>
                  String(idx) + ':' + String(hb.code) + ':' + hb.msg + ':' + (hb.source_clause || '') + ':' + (hb.out_clause || '')
              )
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)

            Row({ space: Tokens.spaceS }) {
              Checkbox({ name: this.identityPrefix + '.ack_box' })
                .select(this.acked)
                .selectedColor(Colors.danger)
                .unselectedColor(Colors.secondary)
                .hitTestBehavior(HitTestMode.None)
                .accessibilityLevel('no')
              Text(tr('voice_lint_ack_checkbox'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusBadge)
            .alignItems(VerticalAlign.Center)
            .opacity(this.disabled ? 0.58 : 1)
            .enabled(!this.disabled)
            .accessibilityGroup(true)
            .accessibilitySelected(this.acked)
            .accessibilityText(tr('voice_lint_ack_checkbox'))
            .onClick(() => {
              if (this.disabled) return;
              Haptics.selection();
              this.onAckChange(!this.acked);
            })
            .id(this.identityPrefix + '.ack')

            if (this.edited) {
              Text(tr('voice_lint_edit_unlocks_note'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
                .width('100%')
                .id(this.identityPrefix + '.edit_note')
            }
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: Colors.danger,
            radius: Tokens.radiusControl
          })
          .alignItems(HorizontalAlign.Start)
          .id(this.identityPrefix + '.hard_blocks')
        }

        if (this.softHints().length > 0 || this.autoFixes().length > 0) {
          Column({ space: Tokens.spaceXs }) {
            Disclosure({
              open: this.softOpen,
              kind: 'full',
              label: this.softHeaderLabel(),
              tint: Colors.secondary,
              fullWidth: true,
              viewId: this.identityPrefix + '.soft_toggle',
              onToggle: () => {
                this.softOpen = !this.softOpen;
              }
            }) {
              Column({ space: Tokens.spaceXs }) {
                if (this.softHints().length > 0) {
                  Column({ space: Tokens.spaceXxs }) {
                    ForEach(
                      this.softHints().slice(),
                      (hint: VoiceLintSoftHint, idx: number) => {
                        Text('• ' + (hint.msg || String(hint.code)))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                          .wordBreak(WordBreak.BREAK_WORD)
                          .width('100%')
                          .id(this.identityPrefix + '.soft_hint.' + String(idx))
                      },
                      (hint: VoiceLintSoftHint, idx: number) =>
                        String(idx) + ':' + String(hint.code) + ':' + hint.msg
                    )
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                }

                if (this.autoFixes().length > 0) {
                  Column({ space: Tokens.spaceXxs }) {
                    if (this.softHints().length > 0) {
                      Text(tr('voice_lint_auto_fixes_title'))
                        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('label'))
                        .maxFontScale(Tokens.typeMaxScale('label'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.secondary)
                        .width('100%')
                    }
                    ForEach(
                      this.autoFixes().slice(),
                      (fix: VoiceAutoFixCode, idx: number) => {
                        Text('• ' + this.autoFixLabel(fix))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                          .wordBreak(WordBreak.BREAK_WORD)
                          .width('100%')
                          .id(this.identityPrefix + '.auto_fix.' + String(idx))
                      },
                      (fix: VoiceAutoFixCode, idx: number) => String(idx) + ':' + String(fix)
                    )
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                  .id(this.identityPrefix + '.auto_fixes')
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, bottom: Tokens.spaceXs })
            }
          }
          .width('100%')
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.subtle)
          .borderRadius(Tokens.radiusControl)
          .alignItems(HorizontalAlign.Start)
          .id(this.identityPrefix + '.soft_section')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id(this.identityPrefix)
    }
  }
}
