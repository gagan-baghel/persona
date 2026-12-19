import { QuestionOptionPreview } from './QuestionOptionPreview';
import type {
  DelegateLine,
  DelegatedAnswer,
  DelegatedQuestion,
  DelegatedQuestionOption
} from '../core/DelegateDecisions';
import {
  changedReanswerForState,
  delegateContextDisplay,
  initialReanswerState,
  isDelegatingInteraction,
  latestDelegatedAnswers,
  recommendedLabelsForQuestions
} from '../core/DelegateDecisions';
import type { CardDeliverableLink } from '../core/CardLinks';
import { extractDelegateDeliverables } from '../core/CardLinks';
import { CardLinksView } from './CardLinksView';
import { Decision, Wire } from '../models/Wire';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Symbols } from '../design/Symbols';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function rawDecisionObject(request: Decision): Record<string, Object> {
  const top = Wire.parse(request.raw);
  const inner = Wire.object(top, 'interaction');
  return Object.keys(inner).length > 0 ? inner : top;
}

@ComponentV2
export struct AssistantPickTag {
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Text(tr('delegate_assistant_pick'))
      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('badge'))
      .maxFontScale(Tokens.typeMaxScale('badge'))
      .fontWeight(FontWeight.Medium)
      .fontColor(Colors.ai)
      .padding({ left: 8, right: 8, top: 2, bottom: 2 })
      .backgroundColor(Colors.aiWash)
      .borderRadius(Tokens.capsule)
      .maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
      .id('interaction.delegate.pick')
  }
}

@ComponentV2
export struct DelegateNotes {
  @Require @Param request: Decision;
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get delegating(): boolean {
    return isDelegatingInteraction(rawDecisionObject(this.request));
  }

  @Computed get contextLines(): DelegateLine[] {
    return delegateContextDisplay(rawDecisionObject(this.request)).lines;
  }

  @Computed get deliverableLinks(): CardDeliverableLink[] {
    return extractDelegateDeliverables(rawDecisionObject(this.request));
  }

  build() {
    if (this.delegating || this.contextLines.length > 0 || this.deliverableLinks.length > 0) {
      Column({ space: 8 }) {
        if (this.delegating) {
          Row({ space: 8 }) {
            SymbolGlyph($r('sys.symbol.wand_and_stars'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([Colors.ai])
              .accessibilityLevel('no')
            Column({ space: 2 }) {
              Text(tr('delegate_looking_title'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .width('100%')
              Text(tr('delegate_looking_body'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .width('100%')
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding(10)
          .alignItems(VerticalAlign.Top)
          .backgroundColor(Colors.aiWash)
          .borderRadius(10)
          .id('interaction.delegate.looking')
        }

        if (this.contextLines.length > 0) {
          Column({ space: 6 }) {
            Row({ space: 6 }) {
              SymbolGlyph($r('sys.symbol.wand_and_stars'))
                .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.ai])
                .accessibilityLevel('no')
              Text(tr('delegate_found_title'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }.width('100%').alignItems(VerticalAlign.Center)

            ForEach(this.contextLines, (line: DelegateLine) => {
              Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.Start, alignItems: ItemAlign.Baseline }) {
                Text(tr(line.labelKey) + ': ')
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.secondary)
                Text(line.text)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.ink)
              }.width('100%')
            }, (line: DelegateLine) => line.field + ':' + line.text)
          }
          .width('100%')
          .padding(10)
          .alignItems(HorizontalAlign.Start)
          .backgroundColor(Colors.subtle)
          .borderRadius(10)
          .id('interaction.delegate.found')
        }

        if (this.deliverableLinks.length > 0) {
          CardLinksView({
            links: this.deliverableLinks,
            idPrefix: 'interaction.delegate.link.' + this.request.id,
            compact: true,
            onLink: (address: string) => this.onLink(address)
          })
        }
      }.width('100%').alignItems(HorizontalAlign.Start)
    }
  }
}

@ComponentV2
export struct DelegatedCard {
  @Require @Param answer: DelegatedAnswer;
  @Param reanswered: Record<string, string> | undefined = undefined;
  @Param answeredBy: string = 'assistant';
  @Event onChangeAnswer: () => void = () => {};
  @Event onDismiss: () => void = () => {};
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Event onScopedLink?: (address: string, manager: string) => void;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private openCardDeliverable(address: string): void {
    const raw = this.answer.rawInteraction;
    const manager = Wire.text(Wire.object(raw, 'interaction'), 'manager') || Wire.text(raw, 'manager');
    if (this.onScopedLink) {
      this.onScopedLink(address, manager);
      return;
    }
    this.onLink(address);
  }

  @Computed get deliverableLinks(): CardDeliverableLink[] {
    return extractDelegateDeliverables(this.answer.rawInteraction);
  }

  private isChanged(): boolean {
    return !!this.reanswered && Object.keys(this.reanswered).length > 0;
  }

  private headerText(): string {
    if (this.isChanged()) return tr('delegate_changed');
    if (this.answeredBy === 'terminal') return tr('delegate_answered_by_terminal');
    if (this.answeredBy === 'default') return tr('delegate_answered_by_default');
    return tr('delegate_answered_title');
  }

  private joinedValues(source: Record<string, string>): string {
    const values = Object.keys(source).map((k: string) => source[k]).filter((v: string) => !!v.trim());
    return values.join(', ');
  }

  private currentSummaryText(): string {
    const merged = latestDelegatedAnswers(this.answer.answers, this.reanswered);
    const joined = this.joinedValues(merged);
    if (!joined) return tr('delegate_no_answer');
    return this.isChanged() ? joined : tr('delegate_was').replace('{answer}', joined);
  }

  private originalAttributionText(): string {
    if (!this.isChanged()) return '';
    const joined = this.joinedValues(this.answer.answers);
    return tr('delegate_was').replace('{answer}', joined || tr('delegate_no_answer'));
  }

  build() {
    Column({ space: 8 }) {
      Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.SpaceBetween, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Row({ space: 6 }) {
          SymbolGlyph($r('sys.symbol.wand_and_stars'))
            .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.ai])
            .accessibilityLevel('no')
          Text(this.headerText())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ai)
        }
        Row({ space: 4 }) {
          if (this.answer.reanswerable) {
            Button(tr('delegate_change_answer'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: 8, right: 4 })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .backgroundColor(Color.Transparent)
              .onClick(() => { Haptics.tap(); this.onChangeAnswer(); })
              .id('interaction.delegate.change.' + this.answer.interactionId)
          }
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.xmark'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([Colors.secondary])
          }
            .attributeModifier(ButtonStyles.icon)
            .accessibilityText(tr('close'))
            .bindTips(tr('close'))
            .onClick(() => { Haptics.tap(); this.onDismiss(); })
            .id('interaction.delegate.dismiss.' + this.answer.interactionId)
        }.alignItems(VerticalAlign.Center)
      }.width('100%')

      Text(this.currentSummaryText())
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.ink)
        .width('100%')

      if (this.originalAttributionText()) {
        Text(this.originalAttributionText())
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.answer.reason) {
        Text(tr('delegate_why').replace('{reason}', this.answer.reason))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.deliverableLinks.length > 0) {
        CardLinksView({
          links: this.deliverableLinks,
          idPrefix: 'interaction.delegated.link.' + this.answer.interactionId,
          compact: true,
          useSurfaceFill: true,
          onLink: (address: string) => this.openCardDeliverable(address)
        })
      }
    }
    .width('100%')
    .padding(12)
    .alignItems(HorizontalAlign.Start)
    .backgroundColor(Colors.aiWash)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('interaction.delegate.card.' + this.answer.interactionId)
  }
}

@ComponentV2
export struct ReanswerSheet {
  @Require @Param answer: DelegatedAnswer;
  @Param reanswered: Record<string, string> | undefined = undefined;
  @Param busy: boolean = false;
  @Param errorKey: string = '';
  @Event onSubmit: (changed: Record<string, string>) => void = (_changed: Record<string, string>) => {};
  @Event onCancel: () => void = () => {};
  @Local private answerVersion: number = 0;
  @Local private picked: string[][] = [];
  @Local private custom: string[] = [];
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    this.syncInitialState();
  }

  @Monitor('answer')
  answerChanged(): void {
    this.answerVersion++;
    this.syncInitialState();
  }

  private syncInitialState(): void {
    const state = initialReanswerState(this.answer, this.reanswered);
    this.picked = state.picked;
    this.custom = state.custom;
  }

  private picksForQuestion(questionIndex: number): string[] {
    const delegateObj = Wire.object(this.answer.rawInteraction, 'delegate');
    const recommend = Wire.text(delegateObj, 'recommend');
    const allPicks = recommendedLabelsForQuestions(this.answer.questions, recommend);
    return allPicks[questionIndex] || [];
  }

  private isOptionPicked(questionIndex: number, label: string): boolean {
    const list = this.picked[questionIndex];
    return !!list && list.includes(label);
  }

  private selectOption(questionIndex: number, q: DelegatedQuestion, label: string): void {
    const nextPicked: string[][] = this.picked.map((arr: string[]) => arr.slice());
    const nextCustom: string[] = this.custom.slice();
    if (q.multiSelect) {
      const current = nextPicked[questionIndex] ? nextPicked[questionIndex].slice() : [];
      const idx = current.indexOf(label);
      if (idx >= 0) current.splice(idx, 1);
      else current.push(label);
      nextPicked[questionIndex] = q.options.map((opt: DelegatedQuestionOption) => opt.label).filter((l: string) => current.includes(l));
      nextCustom[questionIndex] = '';
    } else {
      nextPicked[questionIndex] = [label];
      nextCustom[questionIndex] = '';
    }
    this.picked = nextPicked;
    this.custom = nextCustom;
  }

  private setCustomText(questionIndex: number, value: string): void {
    const nextCustom: string[] = this.custom.slice();
    nextCustom[questionIndex] = value;
    this.custom = nextCustom;
    if (value.trim()) {
      const nextPicked: string[][] = this.picked.map((arr: string[]) => arr.slice());
      nextPicked[questionIndex] = [];
      this.picked = nextPicked;
    }
  }

  private changedAnswers(): Record<string, string> {
    return changedReanswerForState(this.answer, this.reanswered, this.picked, this.custom);
  }

  private canConfirm(): boolean {
    return !this.busy && Object.keys(this.changedAnswers()).length > 0;
  }

  build() {
    Column() {
      Scroll() {
        Column({ space: 16 }) {
          ForEach(this.answer.questions.slice(), (q: DelegatedQuestion, qIndex: number) => {
            Column({ space: 8 }) {
              if (q.header) {
                Text(q.header)
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
              Text(q.question)
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .width('100%')

              Column() {
                ForEach(q.options.slice(), (opt: DelegatedQuestionOption, oIndex: number) => {
                  Column() {
                    Row({ space: 10 }) {
                      Column({ space: 2 }) {
                        Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.Start, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                          Text(opt.label)
                            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                            .minFontScale(Tokens.typeMinScale('bodyUi'))
                            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                            .fontWeight(FontWeight.Medium)
                            .fontColor(Colors.ink)
                            .margin({ right: 6 })
                          if (this.picksForQuestion(qIndex).includes(opt.label)) {
                            AssistantPickTag()
                          }
                        }.width('100%')
                        if (opt.description) {
                          Text(opt.description)
                            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                            .minFontScale(Tokens.typeMinScale('caption'))
                            .maxFontScale(Tokens.typeMaxScale('caption'))
                            .fontColor(Colors.secondary)
                            .width('100%')
                        }
                      }.layoutWeight(1).alignItems(HorizontalAlign.Start)

                      if (this.isOptionPicked(qIndex, opt.label)) {
                        SymbolGlyph(Symbols.check)
                          .fontSize('18vp')
                          .fontColor([Colors.link])
                      }
                    }
                    .width('100%')
                    .constraintSize({ minHeight: Tokens.touch })
                    .padding(12)
                    .enabled(!this.busy)
                    .accessibilitySelected(this.isOptionPicked(qIndex, opt.label))
                    .onClick(() => {
                      Haptics.selection();
                      this.selectOption(qIndex, q, opt.label);
                    })
                    .id('delegate.reanswer.opt.' + String(qIndex) + '.' + String(oIndex))
                    if (opt.preview) {
                      QuestionOptionPreview({
                        preview: opt.preview, label: opt.label,
                        identity: 'delegate.reanswer.preview.' + String(qIndex) + '.' + String(oIndex)
                      })
                    }

                    Divider().color(Colors.divider).strokeWidth(0.5)
                  }.width('100%')
                }, (opt: DelegatedQuestionOption, oIndex: number) => String(oIndex) + ':' + opt.label)

                TextInput({ text: this.custom[qIndex] || '', placeholder: tr('delegate_other_answer') })
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.touch })
                  .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyReading'))
                  .maxFontScale(Tokens.typeMaxScale('bodyReading'))
                  .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
                  .fontColor(Colors.ink)
                  .placeholderColor(Colors.secondary)
                  .enabled(!this.busy)
                  .onChange((value: string) => this.setCustomText(qIndex, value))
                  .id('delegate.reanswer.other.' + String(qIndex))
              }
              .width('100%')
              .backgroundColor(Colors.subtle)
              .borderRadius(12)
              .clip(true)
            }.width('100%').alignItems(HorizontalAlign.Start)
          }, (q: DelegatedQuestion, qIndex: number) => String(this.answerVersion) + ':' + String(qIndex) + ':' + q.question)

          Text(tr('delegate_change_hint'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')

          if (this.errorKey) {
            Text(trError(this.errorKey))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
              .id('delegate.reanswer.error')
          }
        }.width('100%').alignItems(HorizontalAlign.Start).padding(16)
      }.width('100%').layoutWeight(1).align(Alignment.TopStart)

      Row({ space: 10 }) {
        Button(tr('cancel'), { type: ButtonType.Capsule })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .backgroundColor(Colors.control)
          .fontColor(Colors.ink)
          .enabled(!this.busy)
          .onClick(() => { Haptics.tap(); this.onCancel(); })
          .id('delegate.reanswer.cancel')

        Button(tr('confirm'), { type: ButtonType.Capsule })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .backgroundColor(Colors.action)
          .fontColor(Colors.onAction)
          .enabled(this.canConfirm())
          .onClick(() => {
            const changed = this.changedAnswers();
            if (Object.keys(changed).length > 0) {
              Haptics.impactMedium();
              this.onSubmit(changed);
            }
          })
          .id('delegate.reanswer.submit')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 8, bottom: 16 })
      .border({ width: { top: 0.5 }, color: Colors.divider })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.surface)
    .id('delegate.reanswer.sheet')
  }
}
