import { util } from '@kit.ArkTS';
import { approvalQuestionLength, approvalQuestionReady, APPROVAL_QUESTION_MAX } from '../core/ApprovalQuestion';
import { Colors } from '../design/Colors';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { Decision } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * "Have a question" on an assistant-owned approval card (`can_clarify`; web views/chat/ApprovalQuestion.tsx): a quiet
 * action that opens a box for a question to the conversation that asked. Sending it neither allows nor denies; the
 * card stays pending, and Allow and Deny stay live. A failure keeps every character, and a retry of the same words
 * keeps the same message id so it never asks twice.
 */
@ComponentV2
export struct ApprovalQuestion {
  @Require @Param model: ClientModel;
  @Require @Param request: Decision;
  @Param busy: boolean = false;
  @Local private open: boolean = false;
  @Local private text: string = '';
  @Local private sending: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;
  private attemptText: string = '';
  private attemptId: string = '';

  @Monitor('request.id')
  requestChanged(): void {
    this.open = false;
    this.text = '';
    this.attemptText = '';
    this.attemptId = '';
  }

  private async ask(): Promise<void> {
    if (this.sending || this.busy || !approvalQuestionReady(this.text)) return;
    const question = this.text;
    if (this.attemptText !== question || !this.attemptId) {
      this.attemptText = question;
      this.attemptId = util.generateRandomUUID().toLowerCase();
    }
    const owner = this.model, id = this.request.id;
    this.sending = true;
    try {
      await owner.askAboutApproval(this.request, question, this.attemptId);
      if (this.request.id !== id) return;
      this.text = '';
      this.attemptText = '';
      this.attemptId = '';
      this.open = false;
      this.toast(tr('approval_question_sent'));
    } catch (e) {
      if (this.request.id !== id) return;
      const reason = e instanceof Error ? trError(e.message) : tr('failed');
      this.toast(tr('approval_question_failed').replace('{error}', reason));
    } finally {
      this.sending = false;
    }
  }

  private toast(message: string): void {
    try {
      this.getUIContext().getPromptAction().showToast({ message: message });
    } catch (_) {
      // The card may be gone; the words stay in the box after a failure either way.
    }
  }

  private tooLong(): boolean {
    return approvalQuestionLength(this.text) > APPROVAL_QUESTION_MAX;
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      if (!this.open) {
        Button(tr('approval_have_question'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .backgroundColor(Color.Transparent)
          .enabled(!this.busy)
          .onClick(() => { Haptics.tap(); this.open = true; })
          .id('interaction.approval.question')
      } else {
        TextArea({ text: this.text, placeholder: tr('approval_question_placeholder') })
          .width('100%')
          .constraintSize({ minHeight: Tokens.inputExpanded })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .enabled(!this.busy && !this.sending)
          .defaultFocus(true)
          .onChange((value: string) => { this.text = value; })
          .id('interaction.approval.question.text')
        Text(tr(this.tooLong() ? 'approval_question_too_long' : 'approval_question_pending_note'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(this.tooLong() ? Colors.needs : Colors.secondary)
          .width('100%')
        Row({ space: Tokens.spaceS }) {
          Button(tr('cancel'), { type: ButtonType.Capsule }).layoutWeight(1).constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.control).fontColor(Colors.ink)
            .enabled(!this.sending)
            .onClick(() => { this.open = false; })
            .id('interaction.approval.question.cancel')
          Button(tr('approval_question_send'), { type: ButtonType.Capsule }).layoutWeight(1).constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.action).fontColor(Colors.onAction)
            .enabled(!this.busy && !this.sending && approvalQuestionReady(this.text))
            .onClick(() => { Haptics.tap(); void this.ask(); })
            .id('interaction.approval.question.send')
        }.width('100%')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
