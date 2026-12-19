import { pasteboard } from '@kit.BasicServicesKit';
import type { JsonObject } from '../core/Domain';
import { modelDisplayName } from '../core/ModelDisplay';
import type { ReplyLabel, ReplySource } from '../core/ReplyModels';
import { replyLabel } from '../core/ReplyModels';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { toastCenter } from '../models/ToastCenter';
import { nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ReplyModelLabel {
  @Require @Param source: ReplySource;
  @Require @Param identity: string;
  @Param session: JsonObject | undefined = undefined;
  @Local private open: boolean = false;

  @Monitor('identity', 'source')
  changed(): void { this.open = false; }

  aboutToDisappear(): void { this.open = false; }

  @Computed get label(): ReplyLabel { return replyLabel(this.source, this.session); }

  private caption(): string {
    const label = this.label, name = modelDisplayName(label.answered);
    if (label.mismatch) return tr('rm_reply_off').replace('{answered}', () => name)
      .replace('{picked}', () => modelDisplayName(label.picked));
    return label.switched ? tr('rm_reply_switched').replace('{model}', () => name) : name;
  }

  private async copy(id: string): Promise<void> {
    if (!this.open || (id !== this.label.answered && id !== this.label.picked)) return;
    try {
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, id));
      toastCenter.success(tr('copied'));
    } catch (_) { toastCenter.error(tr('failed')); }
  }

  @Builder modelRow(title: string, id: string, key: string) {
    Column({ space: Tokens.spaceXs }) {
      Text(title).fontSize(Tokens.caption)
        .minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
        .fontColor(Colors.secondary)
      Text(modelDisplayName(id)).fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink).fontWeight(FontWeight.Medium)
      Row({ space: Tokens.gap }) {
        Text(id).fontSize(Tokens.caption).fontFamily('monospace').fontColor(Colors.secondary)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
          .wordBreak(WordBreak.BREAK_ALL).layoutWeight(1).id('chat.model.id.' + key)
        Button(tr('copy'), { type: ButtonType.Capsule, buttonStyle: ButtonStyleMode.TEXTUAL })
          .fontSize(Tokens.caption).minFontScale(Tokens.typeMinScaleFor(Tokens.caption))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.caption)).fontColor(Colors.link)
          .constraintSize({ minHeight: Tokens.touch, minWidth: Tokens.touch })
          .accessibilityText(tr('rm_reply_model_copy') + ' · ' + title)
          .id('chat.model.copy.' + key).onClick(() => { void this.copy(id); })
      }.width('100%')
    }.alignItems(HorizontalAlign.Start).width('100%')
  }

  @Builder detail() {
    Scroll() {
      Column({ space: Tokens.gap }) {
        this.modelRow(tr('rm_reply_model_answered'), this.label.answered, 'answered')
        if (this.label.picked) {
          Divider().color(Colors.divider)
          this.modelRow(tr('rm_reply_model_picked'), this.label.picked, 'picked')
        }
        if (this.label.mismatch) {
          Text(tr('rm_reply_model_off_note')).fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary).width('100%').id('chat.model.explanation')
        }
      }.alignItems(HorizontalAlign.Start).width('100%').padding(Tokens.page)
    }.width('100%').id('chat.model.detail')
  }

  build() {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Row({ space: Tokens.fine }) {
        SymbolGlyph(this.label.mismatch ? $r('sys.symbol.exclamationmark_triangle') :
          this.label.switched ? $r('sys.symbol.arrow_left_arrow_right') : Symbols.persona)
          .fontSize(String(Tokens.caption) + 'vp').fontColor([this.label.mismatch ? Colors.working : Colors.secondary])
          .accessibilityLevel('no')
        Text(this.caption()).fontSize(Tokens.caption)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
          .fontColor(this.label.mismatch ? Colors.working : Colors.secondary).maxLines(this.label.mismatch ? 2 : 1)
          .textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(this.label.mismatch ? 1 : 0).flexShrink(1)
        if (this.label.mismatch) {
          Text(tr('rm_reply_model_details')).fontSize(Tokens.caption).fontWeight(FontWeight.Medium)
            .minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).fontColor(Colors.working)
        }
      }.width(this.label.mismatch ? '100%' : undefined).padding(this.label.mismatch ? Tokens.gap : 0)
    }.width(this.label.mismatch ? '100%' : undefined).padding(0).backgroundColor(this.label.mismatch ? Colors.workingWash : Color.Transparent)
      .borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.touch, maxWidth: '100%' })
      .accessibilityText(tr('rm_reply_model_aria').replace('{model}', () => this.caption()))
      .id('chat.reply.model.' + this.identity)
      .onClick(() => { this.open = true; })
      .bindSheet($$this.open, this.detail(), {
        title: { title: tr('rm_reply_model_title') }, height: SheetSize.FIT_CONTENT, showClose: true
      })
  }
}
