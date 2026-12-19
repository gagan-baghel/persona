import { common } from '@kit.AbilityKit';
import type {
  AgentCardModel,
  AgentCardSessionRow,
  InlineConfirmStep,
  QuestionConfirmStep,
  WatchToggleState,
  XiaoYiCardDiffLine,
  XiaoYiCardPlanStep,
  XiaoYiCardQuestionOption
} from '../core/AgentCardPayload';
import {
  buildInlineCardResolution,
  buildQuestionResolutionPayload,
  nextInlineConfirmStep,
  nextQuestionConfirmStep,
  nextWatchToggleState,
  parseAgentCardPayload
} from '../core/AgentCardPayload';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Wire } from '../models/Wire';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { HeadlessHubService } from '../xiaoyi/HeadlessHubService';
import { XiaoYiRuntimeContext } from '../xiaoyi/XiaoYiRuntimeContext';

function formatCardSessionState(raw: string): string {
  const key = (raw || '').trim().toLowerCase();
  if (key === 'working' || key === 'needs_you' || key === 'idle' || key === 'waiting' || key === 'done' || key === 'running') {
    const localized = tr(key);
    if (localized !== key) return localized;
  }
  return (raw || '').replace(/_/g, ' ');
}

/**
 * Embedded ArkUI card component displayed directly inside XiaoYi's conversation stream via AgentUIExtensionAbility.
 * Strictly avoids sub-windows and dialogs, using inline two-step confirmation for eligible approvals,
 * quick-choice question pills, and watch pause/resume toggles.
 */
@ComponentV2
export struct AgentCardView {
  @Require @Param card: AgentCardModel;
  @Local confirmStep: InlineConfirmStep = 'idle';
  @Local questionStep: QuestionConfirmStep = 'idle';
  @Local selectedOption: XiaoYiCardQuestionOption | undefined = undefined;
  @Local watchState: WatchToggleState = { step: 'idle', status: 'watching', pendingAction: '' };
  @Local feedbackMessage: string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;
  private syncedWatchId: string = '';

  aboutToAppear(): void {
    this.syncWatchStateIfNeeded();
  }

  private syncWatchStateIfNeeded(): void {
    const key = this.card.watchId + ':' + this.card.watchStatus;
    if (this.syncedWatchId !== key) {
      this.syncedWatchId = key;
      this.watchState = { step: 'idle', status: this.card.watchStatus, pendingAction: '' };
    }
  }

  private openInPersona(): void {
    const host = this.getUIContext().getHostContext() as common.UIExtensionContext | undefined;
    if (!host) return;
    const bundleName: string = host.applicationInfo ? host.applicationInfo.name : '';
    host.startAbility({
      bundleName: bundleName || undefined,
      abilityName: 'EntryAbility',
      action: 'ohos.want.action.viewData',
      uri: this.card.deepLinkUri
    }).catch(() => {
      this.feedbackMessage = tr('xiaoyi_card_open_failed');
    });
  }

  private async submitInlineApproval(): Promise<void> {
    if (this.confirmStep !== 'confirming' || !this.card.canApproveInline) return;
    const payload = buildInlineCardResolution(this.card.decisionKind);
    if (!payload) {
      this.openInPersona();
      return;
    }
    const host = this.getUIContext().getHostContext() as common.Context | undefined;
    if (!host) {
      this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'error');
      this.feedbackMessage = tr('xiaoyi_failed');
      return;
    }
    this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'confirm');
    this.feedbackMessage = '';
    const hub = new HeadlessHubService(host);
    try {
      await hub.resolveDecision(
        this.card.decisionId,
        payload,
        undefined,
        this.card.profileId,
        this.card.managerId || undefined
      );
      this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'ok');
      this.feedbackMessage = tr('xiaoyi_card_approved_done');
    } catch (error) {
      this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'error');
      this.feedbackMessage = XiaoYiRuntimeContext.formatError(error as Error);
    } finally {
      await hub.close();
    }
  }

  private async submitQuestionChoice(): Promise<void> {
    if (this.questionStep !== 'confirming' || !this.selectedOption || !this.card.decisionId) return;
    const payload = buildQuestionResolutionPayload(this.card.questionKey, this.selectedOption);
    if (!payload) {
      this.openInPersona();
      return;
    }
    const host = this.getUIContext().getHostContext() as common.Context | undefined;
    if (!host) {
      this.questionStep = nextQuestionConfirmStep(this.questionStep, 'error');
      this.feedbackMessage = tr('xiaoyi_failed');
      return;
    }
    this.questionStep = nextQuestionConfirmStep(this.questionStep, 'confirm');
    this.feedbackMessage = '';
    const hub = new HeadlessHubService(host);
    try {
      await hub.resolveDecision(
        this.card.decisionId,
        payload,
        undefined,
        this.card.profileId,
        this.card.managerId || undefined
      );
      this.questionStep = nextQuestionConfirmStep(this.questionStep, 'ok');
      this.feedbackMessage = tr('xy2_card_question_answered');
    } catch (error) {
      this.questionStep = nextQuestionConfirmStep(this.questionStep, 'error');
      this.feedbackMessage = XiaoYiRuntimeContext.formatError(error as Error);
    } finally {
      await hub.close();
    }
  }

  private async submitWatchToggle(): Promise<void> {
    this.syncWatchStateIfNeeded();
    if (this.watchState.step !== 'confirming' || !this.watchState.pendingAction) return;
    const target = this.card.watchId || this.card.watchName;
    if (!target) {
      this.openInPersona();
      return;
    }
    const host = this.getUIContext().getHostContext() as common.Context | undefined;
    if (!host) {
      this.watchState = nextWatchToggleState(this.watchState, 'error');
      this.feedbackMessage = tr('xiaoyi_failed');
      return;
    }
    const action = this.watchState.pendingAction;
    this.watchState = nextWatchToggleState(this.watchState, 'confirm');
    this.feedbackMessage = '';
    const hub = new HeadlessHubService(host);
    try {
      const outcome = await hub.toggleWatch(
        target,
        action,
        undefined,
        this.card.profileId,
        this.card.managerId || undefined
      );
      this.watchState = nextWatchToggleState(this.watchState, 'ok');
      const key = outcome.status === 'paused' ? 'xy2_watch_paused_receipt' : 'xy2_watch_resumed_receipt';
      this.feedbackMessage = tr(key).replace('{name}', outcome.title);
    } catch (error) {
      this.watchState = nextWatchToggleState(this.watchState, 'error');
      this.feedbackMessage = XiaoYiRuntimeContext.formatError(error as Error);
    } finally {
      await hub.close();
    }
  }

  private riskBadgeText(): string {
    if (this.card.riskTag) return this.card.riskTag;
    if (this.card.riskLevel === 'critical') return tr('xy2_risk_critical');
    if (this.card.riskLevel === 'high') return tr('xy2_risk_high');
    if (this.card.riskLevel === 'low') return tr('xy2_risk_low');
    return tr('xy2_risk_medium');
  }

  private riskBadgeTint(): ResourceColor {
    if (this.card.riskLevel === 'critical' || this.card.riskLevel === 'high') return Colors.danger;
    if (this.card.riskLevel === 'low') return Colors.positive;
    return Colors.working;
  }

  private riskBadgeWash(): ResourceColor {
    if (this.card.riskLevel === 'critical' || this.card.riskLevel === 'high') return Colors.dangerWash;
    if (this.card.riskLevel === 'low') return Colors.unreadWash;
    return Colors.workingWash;
  }

  private safetyNoticeText(): string {
    switch (this.card.safetyReason) {
      case 'bypass_permissions': return tr('xy2_card_safety_bypass');
      case 'root_escalation': return tr('xy2_card_safety_root');
      case 'secret_handoff':
      case 'secret_token': return tr('xy2_card_safety_secret');
      case 'owner_approval_phrase': return tr('xy2_card_safety_owner_phrase');
      default: return tr('xy2_card_safety_review');
    }
  }

  private primaryOpenLabel(): string {
    if (this.card.variant === 'plan') return tr('xy2_card_plan_clarify');
    if (this.card.variant === 'answer') return tr('xiaoyi_card_continue');
    return tr('xiaoyi_card_open_persona');
  }

  @Builder headerBadge(label: string, tint: ResourceColor, bg: ResourceColor = Colors.control) {
    Text(label)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontFeature(Tokens.tabularNumerals)
      .fontWeight(FontWeight.Medium)
      .fontColor(tint)
      .maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
      .padding({ left: Tokens.gap, right: Tokens.gap, top: Tokens.fine, bottom: Tokens.fine })
      .backgroundColor(bg)
      .borderRadius(Tokens.inset)
  }

  @Builder inlineConfirmControls(approveLabel: string) {
    if (this.card.canApproveInline && this.confirmStep !== 'approved') {
      if (this.confirmStep === 'confirming') {
        Text(tr('xiaoyi_card_confirm_prompt'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
        Row({ space: Tokens.gap }) {
          Button(tr('cancel'), { type: ButtonType.Capsule })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .onClick(() => {
              this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'cancel');
            })
            .id('xiaoyi.card.cancel')
          Button(tr('confirm'), { type: ButtonType.Capsule })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .onClick(() => {
              this.submitInlineApproval();
            })
            .id('xiaoyi.card.confirm')
        }.width('100%')
      } else {
        Button(this.confirmStep === 'submitting' ? tr('xiaoyi_card_submitting') : approveLabel, { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .backgroundColor(Colors.action)
          .fontColor(Colors.onAction)
          .enabled(this.confirmStep !== 'submitting')
          .onClick(() => {
            this.confirmStep = nextInlineConfirmStep(this.confirmStep, 'request');
          })
          .id('xiaoyi.card.approve')
      }
    }
  }

  @Builder statusBody() {
    Column({ space: Tokens.gap }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.headerBadge(tr('xiaoyi_card_working').replace('{count}', String(this.card.workingCount)), Colors.working, Colors.workingWash)
        }.margin({ right: Tokens.gap, bottom: Tokens.fine })
        Column() {
          this.headerBadge(tr('xiaoyi_card_needs_you').replace('{count}', String(this.card.pendingCount)), Colors.needs, Colors.needsWash)
        }.margin({ bottom: Tokens.fine })
      }.width('100%')

      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
          .maxLines(3)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }

      ForEach(this.card.sessions, (row: AgentCardSessionRow) => {
        Row({ space: Tokens.gap }) {
          Text(row.title)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(formatCardSessionState(row.state))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
        }
        .width('100%')
        .padding({ top: Tokens.fine, bottom: Tokens.fine })
      }, (row: AgentCardSessionRow) => row.title + ':' + row.machine)
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder approvalBody() {
    Column({ space: Tokens.inset }) {
      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .width('100%')
      }

      if (this.feedbackMessage) {
        Text(this.feedbackMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.confirmStep === 'approved' ? Colors.positive : Colors.secondary)
          .width('100%')
      }

      this.inlineConfirmControls(tr('xiaoyi_card_approve'))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder permissionDiffBody() {
    Column({ space: Tokens.inset }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.headerBadge(this.riskBadgeText(), this.riskBadgeTint(), this.riskBadgeWash())
        }.margin({ right: Tokens.gap, bottom: Tokens.fine })
        if (this.card.filePath) {
          Column() {
            this.headerBadge(this.card.filePath, Colors.secondary, Colors.control)
          }.margin({ bottom: Tokens.fine })
        }
      }.width('100%')

      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (this.card.commandPreview || this.card.diffLines.length > 0) {
        Column({ space: Tokens.fine }) {
          if (this.card.commandPreview) {
            Text(this.card.commandPreview)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.inlineCodeInk)
              .width('100%')
          }
          ForEach(this.card.diffLines, (line: XiaoYiCardDiffLine, index: number) => {
            Text(line.text)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(line.kind === 'add' ? Colors.diffAdded : line.kind === 'remove' ? Colors.diffRemoved : Colors.secondary)
              .backgroundColor(line.kind === 'add' ? Colors.codeAddedFill : line.kind === 'remove' ? Colors.codeRemovedFill : Colors.codeSurface)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
              .borderRadius(Tokens.radiusBadge)
              .width('100%')
          }, (line: XiaoYiCardDiffLine, index: number) => String(index) + ':' + line.kind + ':' + line.text)
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.codeSurface)
        .borderRadius(Tokens.radiusControl)
        .alignItems(HorizontalAlign.Start)
      }

      if (!this.card.canApproveInline && this.card.requiresAppHandoff) {
        Text(this.safetyNoticeText())
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.danger)
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .width('100%')
          .id('xiaoyi.card.safety_notice')
      }

      if (this.feedbackMessage) {
        Text(this.feedbackMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.confirmStep === 'approved' ? Colors.positive : Colors.secondary)
          .width('100%')
      }

      this.inlineConfirmControls(tr('xiaoyi_card_approve'))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder planBody() {
    Column({ space: Tokens.inset }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.headerBadge(this.card.planBadge || tr('xy2_card_plan_badge'), Colors.ai, Colors.aiWash)
        }.margin({ right: Tokens.gap, bottom: Tokens.fine })
        if (!this.card.canApproveInline && this.card.requiresAppHandoff) {
          Column() {
            this.headerBadge(this.riskBadgeText(), this.riskBadgeTint(), this.riskBadgeWash())
          }.margin({ bottom: Tokens.fine })
        }
      }.width('100%')

      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (this.card.planSteps.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          ForEach(this.card.planSteps, (step: XiaoYiCardPlanStep, idx: number) => {
            Row({ space: Tokens.spaceS }) {
              Text(String(idx + 1) + '.')
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(step.status === 'done' ? Colors.positive : Colors.ai)
              Text(step.title)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
          }, (step: XiaoYiCardPlanStep, idx: number) => String(idx) + ':' + step.title)
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.planSurface)
        .borderRadius(Tokens.radiusControl)
        .alignItems(HorizontalAlign.Start)
      }

      if (!this.card.canApproveInline && this.card.requiresAppHandoff) {
        Text(this.safetyNoticeText())
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.danger)
          .width('100%')
          .id('xiaoyi.card.safety_notice')
      }

      if (this.feedbackMessage) {
        Text(this.feedbackMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.confirmStep === 'approved' ? Colors.positive : Colors.secondary)
          .width('100%')
      }

      this.inlineConfirmControls(tr('xy2_card_plan_approve'))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder questionBody() {
    Column({ space: Tokens.inset }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.headerBadge(tr('xy2_card_question_badge'), Colors.question, Colors.needsWash)
        }.margin({ bottom: Tokens.fine })
      }.width('100%')

      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (this.card.questionOptions.length > 0 && this.questionStep !== 'answered') {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          ForEach(this.card.questionOptions, (option: XiaoYiCardQuestionOption) => {
            Button(option.label, { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .backgroundColor(
                this.selectedOption && this.selectedOption.id === option.id ? Colors.action : Colors.control
              )
              .fontColor(
                this.selectedOption && this.selectedOption.id === option.id ? Colors.onAction : Colors.ink
              )
              .enabled(this.questionStep !== 'submitting')
              .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
              .onClick(() => {
                this.selectedOption = option;
                this.feedbackMessage = '';
                this.questionStep = nextQuestionConfirmStep(this.questionStep, 'select');
              })
              .id('xiaoyi.card.choice.' + option.id)
          }, (option: XiaoYiCardQuestionOption) => option.id + ':' + option.label)
        }.width('100%')

        if (this.questionStep === 'confirming' && this.selectedOption) {
          Text(tr('xy2_card_question_confirm_prompt').replace('{choice}', this.selectedOption.label))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
          Row({ space: Tokens.gap }) {
            Button(tr('cancel'), { type: ButtonType.Capsule })
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.touch })
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .backgroundColor(Colors.control)
              .fontColor(Colors.ink)
              .onClick(() => {
                this.questionStep = nextQuestionConfirmStep(this.questionStep, 'cancel');
                this.selectedOption = undefined;
              })
              .id('xiaoyi.card.question.cancel')
            Button(tr('confirm'), { type: ButtonType.Capsule })
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.touch })
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .onClick(() => {
                this.submitQuestionChoice();
              })
              .id('xiaoyi.card.question.confirm')
          }.width('100%')
        }
      }

      if (this.card.allowFreeform || this.card.questionOptions.length === 0) {
        Text(tr('xy2_card_question_freeform_hint'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.feedbackMessage) {
        Text(this.feedbackMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.questionStep === 'answered' ? Colors.positive : Colors.secondary)
          .width('100%')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder watchBody() {
    Column({ space: Tokens.inset }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.headerBadge(
            this.watchState.status === 'paused' ? tr('xy2_watch_status_paused') : tr('xy2_watch_status_watching'),
            this.watchState.status === 'paused' ? Colors.secondary : Colors.teal,
            this.watchState.status === 'paused' ? Colors.control : Colors.tealWash
          )
        }.margin({ right: Tokens.gap, bottom: Tokens.fine })
        Column() {
          this.headerBadge(
            tr('xy2_watch_matches_count').replace('{count}', String(this.card.watchUnreadCount)),
            this.card.watchUnreadCount > 0 ? Colors.needs : Colors.secondary,
            this.card.watchUnreadCount > 0 ? Colors.needsWash : Colors.control
          )
        }.margin({ right: Tokens.gap, bottom: Tokens.fine })
        if (this.card.watchSourceLabel) {
          Column() {
            this.headerBadge(this.card.watchSourceLabel, Colors.secondary, Colors.control)
          }.margin({ bottom: Tokens.fine })
        }
      }.width('100%')

      if (this.card.watchName || this.card.body) {
        Text(this.card.watchName || this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (this.card.body && this.card.watchName && this.card.body !== this.card.watchName) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.feedbackMessage) {
        Text(this.feedbackMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.watchState.step === 'updated' ? Colors.positive : Colors.secondary)
          .width('100%')
      }

      if (this.watchState.step === 'confirming') {
        Text(this.watchState.pendingAction === 'pause' ? tr('xy2_watch_confirm_pause') : tr('xy2_watch_confirm_resume'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
        Row({ space: Tokens.gap }) {
          Button(tr('cancel'), { type: ButtonType.Capsule })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .onClick(() => {
              this.watchState = nextWatchToggleState(this.watchState, 'cancel');
            })
            .id('xiaoyi.card.watch.cancel')
          Button(tr('confirm'), { type: ButtonType.Capsule })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .onClick(() => {
              this.submitWatchToggle();
            })
            .id('xiaoyi.card.watch.confirm')
        }.width('100%')
      } else {
        Button(
          this.watchState.step === 'submitting'
            ? tr('xiaoyi_card_submitting')
            : this.watchState.status === 'watching'
              ? tr('xy2_watch_pause')
              : tr('xy2_watch_resume'),
          { type: ButtonType.Capsule }
        )
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .backgroundColor(Colors.action)
          .fontColor(Colors.onAction)
          .enabled(this.watchState.step !== 'submitting')
          .onClick(() => {
            this.syncWatchStateIfNeeded();
            this.watchState = nextWatchToggleState(this.watchState, 'request');
          })
          .id('xiaoyi.card.watch.toggle')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder textBody() {
    Column({ space: Tokens.gap }) {
      if (this.card.body) {
        Text(this.card.body)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .width('100%')
          .maxLines(8)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  build() {
    Scroll() {
      Column({ space: Tokens.inset }) {
        Row({ space: Tokens.gap }) {
          Text(this.card.title || tr('persona'))
            .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('pageTitle'))
            .maxFontScale(Tokens.typeMaxScale('pageTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }.width('100%')

        if (this.card.variant === 'status') {
          this.statusBody()
        } else if (this.card.variant === 'approval') {
          this.approvalBody()
        } else if (this.card.variant === 'permission_diff') {
          this.permissionDiffBody()
        } else if (this.card.variant === 'plan') {
          this.planBody()
        } else if (this.card.variant === 'question') {
          this.questionBody()
        } else if (this.card.variant === 'watch') {
          this.watchBody()
        } else {
          this.textBody()
        }

        Button(this.primaryOpenLabel(), {
          type: ButtonType.Capsule
        })
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .backgroundColor(Colors.control)
          .fontColor(Colors.link)
          .onClick(() => {
            this.openInPersona();
          })
          .id('xiaoyi.card.open')
      }
      .width('100%')
      .padding(Tokens.page)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.card)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .scrollBar(BarState.Off)
    .id('xiaoyi.card.root')
  }
}

@Entry
@ComponentV2
struct AgentCardPage {
  @Local card: AgentCardModel = parseAgentCardPayload();

  aboutToAppear(): void {
    const storage = this.getUIContext().getSharedLocalStorage();
    const raw = storage ? storage.get<string>('agentCardParamsJson') : '';
    if (raw) {
      try {
        this.card = parseAgentCardPayload(Wire.parse(raw));
      } catch (_) {
        this.card = parseAgentCardPayload();
      }
    }
  }

  build() {
    Column() {
      AgentCardView({ card: this.card })
    }.width('100%')
  }
}
