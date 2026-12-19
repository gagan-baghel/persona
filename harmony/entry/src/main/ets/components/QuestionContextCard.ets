import { decodeQuestionContext, questionContextMode, QuestionContextPresentation } from '../core/QuestionContextView';
import type { QuestionContextEvidence, QuestionContextMode } from '../core/QuestionContextView';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { questionPrompt } from '../models/QuestionWorkspace';
import { Decision } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ExtensionView } from './ExtensionView';

@ComponentV2
export struct QuestionContextCard {
  @Param evidence: Record<string, Object> | undefined = undefined;
  @Param identity: string = '';
  @Param active: boolean = true;
  @Param density: string = 'auto';
  @Local private expanded: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Monitor('density', 'identity') private resetDisclosure(): void { this.expanded = false; }

  @Computed get decoded(): QuestionContextEvidence { return decodeQuestionContext(this.evidence, this.density); }
  @Computed get mode(): QuestionContextMode { return questionContextMode(this.decoded, this.density, this.expanded); }
  @Computed get presentation(): QuestionContextPresentation | undefined {
    return this.decoded.view ? new QuestionContextPresentation(this.decoded.view) : undefined;
  }

  @Builder private preview() {
    Text(this.decoded.fallback)
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
      .fontColor(Colors.secondary)
      .width('100%').maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder private details() {
    if (this.presentation) ExtensionView({
      model: this.presentation,
      active: this.active,
      compact: true,
      unified: true
    })
  }

  @Builder private disclosure() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.fine }) {
        Text(tr('details'))
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.link).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        SymbolGlyph(this.expanded ? Symbols.up : Symbols.down)
          .fontSize(Tokens.symbolFont).fontColor([Colors.link]).accessibilityLevel('no')
      }
    }.padding(0).backgroundColor(Color.Transparent).constraintSize({ minHeight: Tokens.touch })
      .accessibilityText(tr('details')).accessibilityDescription(tr(this.expanded ? 'control_expanded' : 'control_collapsed'))
      .onClick(() => { Haptics.selection(); this.expanded = !this.expanded; })
      .id('interaction.context.disclosure')
  }

  build() {
    if (this.mode === 'text') {
      Text(this.decoded.fallback)
        .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyReading'))
        .maxFontScale(Tokens.typeMaxScale('bodyReading'))
        .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink).copyOption(CopyOptions.LocalDevice).width('100%')
        .id('interaction.context.fallback')
    } else if (this.mode === 'collapsed' || this.mode === 'compact') {
      Column({ space: Tokens.fine }) {
        if (!this.expanded) this.preview()
        this.disclosure()
        if (this.expanded) this.details()
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.inset)
        .backgroundColor(Colors.subtle).borderRadius(Tokens.radiusControl)
        .id('interaction.context.compact')
    } else if (this.mode === 'inline') {
      Column() { this.details() }.width('100%').alignItems(HorizontalAlign.Start)
        .id('interaction.context.inline')
    }
  }
}

@ComponentV2
export struct ConversationQuestionCard {
  @Require @Param request: Decision;
  @Param active: boolean = true;
  @Param canApprove: boolean = false;
  @Param density: string = 'auto';
  @Event onOpen: () => void = (): void => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get actionLabel(): string {
    if (this.request.status === 'open') return 'interaction_question_reopen';
    return this.request.status === 'unknown' ? 'result_unknown' : 'pending';
  }

  build() {
    Column({ space: Tokens.gap }) {
      Row({ space: Tokens.inset }) {
        Text(questionPrompt(this.request) || tr('question'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
          .maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
        Button({ type: ButtonType.Circle }) {
          if (IconActions.busy(this.actionLabel)) LoadingProgress().width(Tokens.symbol).height(Tokens.symbol).color(Colors.link)
          else SymbolGlyph(IconActions.symbol(this.actionLabel)).fontSize(Tokens.symbolFont)
            .fontColor([IconActions.color(this.actionLabel, false)])
        }.attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr(this.actionLabel)).bindTips(tr(this.actionLabel))
          .enabled(this.active && this.canApprove && this.request.status === 'open')
          .onClick(() => this.onOpen()).id('interaction.open.' + this.request.id)
      }.width('100%').alignItems(VerticalAlign.Center)
      if (this.request.contextView) {
        QuestionContextCard({
          evidence: this.request.contextView,
          identity: this.request.id,
          active: this.active,
          density: this.density
        })
      }
    }.width('100%').padding(Tokens.page).alignItems(HorizontalAlign.Start)
      .backgroundColor(Colors.question).borderRadius(Tokens.card)
  }
}
