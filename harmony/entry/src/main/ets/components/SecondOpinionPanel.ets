import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  buildSecondOpinionRequestBody,
  classifySecondOpinionError,
  isSecondOpinionStale,
  parseSecondOpinionResult,
  resolveSecondOpinionContentHash,
  secondOpinionFindingTone,
  secondOpinionInitialUncoveredExpanded,
  secondOpinionOutcomeTone,
  secondOpinionTargetKey,
  supportsSecondOpinion
} from '../core/CrossModelReview';
import type {
  SecondOpinionDraftTask,
  SecondOpinionError,
  SecondOpinionFileReceipt,
  SecondOpinionFinding,
  SecondOpinionFindingSeverity,
  SecondOpinionKind,
  SecondOpinionRequest,
  SecondOpinionResult
} from '../core/CrossModelReview';
import { ClientModel } from '../models/ClientModel';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * One-click independent Second Opinion panel for open TaskPlan cards, live PlanEditTask drafts,
 * and owner decision cards (RFC #24087 PR 4-D).
 *
 * Enforces anti-rubber-stamp semantics:
 * - `blocking_found` uses danger tones; `no_blocking_found` uses neutral tones (never green/approve).
 * - `no_blocking_found` expands `uncovered_scope` by default so unverified assumptions stay visible.
 * - Live `content_hash` comparison surfaces an immediate caution stale banner when edits diverge.
 * - Fixed advisory-only footer reminds the owner that the review never auto-approves.
 */
@ComponentV2
export struct SecondOpinionPanel {
  @Require @Param model: ClientModel;
  @Require @Param kind: SecondOpinionKind;
  @Param planId: string = '';
  @Param planTasks: SecondOpinionDraftTask[] = [];
  @Param sendDraftTasks: boolean = false;
  @Param currentHash: string = '';
  @Param todoId: string = '';
  @Param decisionTitle: string = '';
  @Param decisionAsk: Record<string, Object> = {};
  @Param askedAt: string = '';
  @Param manager: string = '';
  @Param readOnly: boolean = false;
  @Param autoOpen: boolean = false;
  @Param idPrefix: string = 'second_opinion';

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private expanded: boolean = false;
  @Local private loading: boolean = false;
  @Local private opinion: SecondOpinionResult | undefined = undefined;
  @Local private error: SecondOpinionError | undefined = undefined;
  @Local private showUncovered: boolean = true;

  private mounted: boolean = false;
  private reqSeq: number = 0;
  private activeTargetKey: string = '';

  aboutToAppear(): void {
    this.mounted = true;
    this.activeTargetKey = this.resolvedTargetKey();
    if (this.autoOpen && this.isEnabled()) {
      this.expanded = true;
      void this.runReview(false);
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.reqSeq++;
  }

  private resolvedAskedAt(): string {
    return this.askedAt || Wire.text(this.decisionAsk, 'asked_at');
  }

  private resolvedTargetKey(): string {
    return secondOpinionTargetKey(this.kind, this.planId, this.todoId, this.resolvedAskedAt(), this.manager, this.model.scope());
  }

  @Monitor('kind', 'planId', 'todoId', 'askedAt', 'manager', 'model.profile', 'decisionAsk')
  targetChanged(): void {
    const nextKey = this.resolvedTargetKey();
    if (nextKey === this.activeTargetKey) return;
    this.activeTargetKey = nextKey;
    this.reqSeq++;
    this.expanded = this.autoOpen;
    this.loading = false;
    this.opinion = undefined;
    this.error = undefined;
    this.showUncovered = true;
    if (this.autoOpen && this.mounted && this.isEnabled()) {
      void this.runReview(false);
    }
  }

  private isEnabled(): boolean {
    if (this.readOnly) return false;
    if ((this.model.viewerRole || 'full').trim().toLowerCase() !== 'full') return false;
    if (!supportsSecondOpinion(this.model.features)) return false;
    if (!this.model.connected || this.model.demo) return false;
    if (this.kind === 'plan') return this.planId.trim().length > 0;
    return this.todoId.trim().length > 0;
  }

  private footerMetaText(opinion: SecondOpinionResult): string {
    const modelLabel = (opinion.model || opinion.provider || '').trim();
    const quotaLabel = tr('second_opinion_quota_line')
      .replace('{used}', String(opinion.quota.used))
      .replace('{limit}', String(opinion.quota.limit));
    return modelLabel ? modelLabel + ' · ' + quotaLabel : quotaLabel;
  }

  private effectiveContentHash(): string {
    return resolveSecondOpinionContentHash(
      this.kind,
      this.currentHash,
      this.planId,
      this.planTasks,
      this.todoId,
      this.decisionTitle,
      this.decisionAsk,
      this.askedAt
    );
  }

  private isStale(): boolean {
    return isSecondOpinionStale(this.opinion, this.effectiveContentHash());
  }

  private formatError(err: SecondOpinionError): string {
    if (err.kind === 'not_configured') return tr('second_opinion_not_configured');
    if (err.kind === 'quota_exceeded') {
      return tr('second_opinion_quota_exceeded')
        .replace('{used}', String(err.used ?? 0))
        .replace('{limit}', String(err.limit ?? 10));
    }
    if (err.kind === 'invalid_request') {
      return tr('second_opinion_invalid_request').replace('{error}', err.message || err.code || tr('failed'));
    }
    if (err.kind === 'target_not_found') return tr('second_opinion_target_not_found');
    if (err.kind === 'reviewer_unavailable') return tr('second_opinion_reviewer_unavailable');
    if (err.kind === 'timeout') return tr('second_opinion_timeout');
    if (err.kind === 'network') return tr('second_opinion_network_error');
    return tr('second_opinion_failed').replace('{error}', err.message || err.code || tr('failed'));
  }

  private severityLabel(severity: SecondOpinionFindingSeverity): string {
    if (severity === 'blocking') return tr('second_opinion_severity_blocking');
    if (severity === 'concern') return tr('second_opinion_severity_concern');
    return tr('second_opinion_severity_note');
  }

  private severityInk(severity: SecondOpinionFindingSeverity): ResourceColor {
    const tone = secondOpinionFindingTone(severity);
    if (tone === 'danger') return Colors.danger;
    if (tone === 'caution') return Colors.working;
    return Colors.secondary;
  }

  private severityFill(severity: SecondOpinionFindingSeverity): ResourceColor {
    const tone = secondOpinionFindingTone(severity);
    if (tone === 'danger') return Colors.dangerWash;
    if (tone === 'caution') return Colors.workingWash;
    return Colors.control;
  }

  private outcomeInk(opinion: SecondOpinionResult): ResourceColor {
    return secondOpinionOutcomeTone(opinion.outcome) === 'danger' ? Colors.danger : Colors.secondary;
  }

  private outcomeFill(opinion: SecondOpinionResult): ResourceColor {
    return secondOpinionOutcomeTone(opinion.outcome) === 'danger' ? Colors.dangerWash : Colors.control;
  }

  private buildRequest(forceRefresh: boolean): SecondOpinionRequest | undefined {
    if (this.kind === 'plan' && this.planId.trim()) {
      return {
        kind: 'plan',
        plan_id: this.planId.trim(),
        draft_tasks: this.sendDraftTasks ? this.planTasks : undefined,
        force_refresh: forceRefresh
      };
    }
    if (this.kind === 'decision' && this.todoId.trim()) {
      return {
        kind: 'decision',
        todo_id: this.todoId.trim(),
        force_refresh: forceRefresh
      };
    }
    return undefined;
  }

  private async runReview(forceRefresh: boolean): Promise<void> {
    if (this.loading || !this.mounted || !this.isEnabled()) return;
    const req = this.buildRequest(forceRefresh);
    if (!req) return;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    const targetKey = this.resolvedTargetKey();
    const seq = ++this.reqSeq;
    this.loading = true;
    this.error = undefined;
    try {
      const payload = buildSecondOpinionRequestBody(req);
      const raw = await owner.repo().requestSecondOpinion(
        payload,
        this.manager,
        (): boolean => this.mounted && seq === this.reqSeq && targetKey === this.resolvedTargetKey() && owner.owns(generation, scope)
      );
      if (!this.mounted || seq !== this.reqSeq || targetKey !== this.resolvedTargetKey() || !owner.owns(generation, scope)) {
        return;
      }
      const parsed = parseSecondOpinionResult(raw);
      if (!parsed) {
        const invalidErr: SecondOpinionError = { kind: 'other', code: 'response_invalid', message: tr('failed') };
        this.error = invalidErr;
        return;
      }
      this.opinion = parsed;
      this.showUncovered = secondOpinionInitialUncoveredExpanded(parsed.outcome);
    } catch (err) {
      if (!this.mounted || seq !== this.reqSeq || targetKey !== this.resolvedTargetKey() || !owner.owns(generation, scope)) {
        return;
      }
      if (err instanceof HttpFailure) {
        if (err.status === 401) {
          owner.reportError(err);
        }
        this.error = classifySecondOpinionError(err.status, err.code, err.userMessage, err.rawBody);
      } else {
        const message = err instanceof Error ? err.message : String(err);
        this.error = classifySecondOpinionError(0, message, '', '');
      }
    } finally {
      if (this.mounted && seq === this.reqSeq) {
        this.loading = false;
      }
    }
  }

  private openAndRun(): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.expanded = true;
    });
    if (!this.opinion && !this.loading) {
      void this.runReview(false);
    }
  }

  private collapsePanel(): void {
    Haptics.tap();
    this.reqSeq++;
    this.loading = false;
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.expanded = false;
    });
  }

  @Builder findingRow(finding: SecondOpinionFinding, idx: number) {
    Column({ space: Tokens.spaceXs }) {
      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
      }) {
        Text(this.severityLabel(finding.severity))
          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('badge'))
          .maxFontScale(Tokens.typeMaxScale('badge'))
          .fontWeight(FontWeight.Medium)
          .fontColor(this.severityInk(finding.severity))
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
          .backgroundColor(this.severityFill(finding.severity))
          .borderRadius(Tokens.radiusCapsule)
        Text(finding.title)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .flexShrink(1)
      }
      .width('100%')

      if (finding.detail.trim()) {
        Text(finding.detail.trim())
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }
      if (finding.evidence_ref.trim()) {
        Text(tr('second_opinion_evidence_label').replace('{ref}', finding.evidence_ref.trim()))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.tertiary)
          .width('100%')
      }
      if (finding.what_would_change_decision.trim()) {
        Text(tr('second_opinion_change_decision_label').replace('{text}', finding.what_would_change_decision.trim()))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusControl)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusControl
    })
    .id(this.idPrefix + '.finding.' + String(idx))
  }

  build() {
    if (this.isEnabled()) {
      if (!this.expanded) {
        Button({ type: ButtonType.Capsule, buttonStyle: ButtonStyleMode.NORMAL }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.checkmark_shield'))
              .fontSize('14vp')
              .fontColor([Colors.link])
              .accessibilityLevel('no')
            Text(tr('second_opinion_trigger'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .maxLines(1)
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .backgroundColor(Colors.control)
        .padding(0)
        .accessibilityText(tr('second_opinion_trigger'))
        .onClick(() => this.openAndRun())
        .id(this.idPrefix + '.trigger')
      } else {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceXs }) {
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
            }) {
              Text(tr(this.kind === 'plan' ? 'second_opinion_kind_plan' : 'second_opinion_kind_decision'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(600)
                .fontColor(Colors.ink)
              if (this.opinion) {
                Text(tr(this.opinion.outcome === 'blocking_found'
                  ? 'second_opinion_outcome_blocking'
                  : 'second_opinion_outcome_no_blocking'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.outcomeInk(this.opinion))
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                  .backgroundColor(this.outcomeFill(this.opinion))
                  .borderRadius(Tokens.radiusCapsule)
                  .id(this.idPrefix + '.outcome')
              }
              if (this.opinion && this.opinion.cached) {
                Text(tr('second_opinion_cached_tag'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.tertiary)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
                  .id(this.idPrefix + '.cached')
              }
            }
            .layoutWeight(1)

            Row({ space: Tokens.spaceXs }) {
              Button(tr('second_opinion_re_evaluate'), { type: ButtonType.Normal })
                .buttonStyle(ButtonStyleMode.TEXTUAL)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
                .constraintSize({ minHeight: Tokens.controlCompact })
                .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
                .backgroundColor(Color.Transparent)
                .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
                .enabled(!this.loading)
                .onClick(() => {
                  Haptics.tap();
                  void this.runReview(true);
                })
                .id(this.idPrefix + '.re_evaluate')
              Button(tr('second_opinion_close'), { type: ButtonType.Normal })
                .buttonStyle(ButtonStyleMode.TEXTUAL)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .constraintSize({ minHeight: Tokens.controlCompact })
                .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
                .backgroundColor(Color.Transparent)
                .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
                .onClick(() => this.collapsePanel())
                .id(this.idPrefix + '.close')
            }
            .flexShrink(0)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (this.isStale()) {
            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.SpaceBetween,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
            }) {
              Text(tr('second_opinion_stale_badge'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.working)
                .flexGrow(1)
                .flexShrink(1)
              Button(tr('second_opinion_re_evaluate'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.working)
                .backgroundColor(Colors.surface)
                .constraintSize({ minHeight: Tokens.controlCompact })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .enabled(!this.loading)
                .onClick(() => {
                  Haptics.tap();
                  void this.runReview(true);
                })
                .id(this.idPrefix + '.stale.re_evaluate')
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
            .backgroundColor(Colors.workingWash)
            .borderRadius(Tokens.radiusControl)
            .id(this.idPrefix + '.stale')
          }

          if (this.loading) {
            Row({ space: Tokens.spaceS }) {
              LoadingProgress().width(16).height(16).color(Colors.secondary)
              Text(tr('second_opinion_loading'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
            }
            .width('100%')
            .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .id(this.idPrefix + '.loading')
          }

          if (this.error) {
            Text(this.formatError(this.error))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.danger)
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusControl)
              .id(this.idPrefix + '.error')
          }

          if (this.opinion && !this.loading) {
            if (this.opinion.summary.trim()) {
              Text(this.opinion.summary.trim())
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .width('100%')
                .id(this.idPrefix + '.summary')
            }

            if (this.opinion.findings.length > 0) {
              Column({ space: Tokens.spaceXs }) {
                ForEach(this.opinion.findings, (finding: SecondOpinionFinding, idx: number) => {
                  this.findingRow(finding, idx)
                }, (finding: SecondOpinionFinding, idx: number) => String(idx) + '|' + finding.severity + '|' + finding.title)
              }
              .width('100%')
              .id(this.idPrefix + '.findings')
            }

            if (this.opinion.uncovered_scope.length > 0) {
              Column({ space: Tokens.spaceXs }) {
                Button({ type: ButtonType.Normal }) {
                  Row({ space: Tokens.spaceXs }) {
                    Text(tr('second_opinion_uncovered_toggle').replace('{count}', String(this.opinion.uncovered_scope.length)))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontFeature(Tokens.tabularNumerals)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.secondary)
                      .layoutWeight(1)
                      .textAlign(TextAlign.Start)
                    SymbolGlyph(this.showUncovered ? Symbols.up : Symbols.down)
                      .fontSize('12vp')
                      .fontColor([Colors.secondary])
                      .accessibilityLevel('no')
                  }
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.controlCompact })
                }
                .width('100%')
                .padding(0)
                .backgroundColor(Color.Transparent)
                .onClick(() => {
                  Haptics.selection();
                  Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
                    this.showUncovered = !this.showUncovered;
                  });
                })
                .id(this.idPrefix + '.uncovered.toggle')

                if (this.showUncovered) {
                  Column({ space: Tokens.spaceXxs }) {
                    ForEach(this.opinion.uncovered_scope, (scopeItem: string, idx: number) => {
                      Text('• ' + scopeItem)
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                        .fontColor(Colors.secondary)
                        .width('100%')
                    }, (scopeItem: string, idx: number) => String(idx) + '|' + scopeItem)
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                  .padding(Tokens.spaceM)
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusControl)
                  .id(this.idPrefix + '.uncovered.list')
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
            }

            if (this.opinion.context_files && this.opinion.context_files.length > 0) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('second_opinion_files_read_heading').replace('{count}', String(this.opinion.context_files.length)))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.tertiary)
                  .width('100%')
                ForEach(this.opinion.context_files, (file: SecondOpinionFileReceipt) => {
                  Text(file.path + (file.sha256 ? ' (' + file.sha256.slice(0, 12) + ')' : ''))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.tertiary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .width('100%')
                }, (file: SecondOpinionFileReceipt) => file.path + '|' + file.sha256)
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .id(this.idPrefix + '.files')
            }

            Divider().strokeWidth(Tokens.divider).color(Colors.divider)

            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.SpaceBetween,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXxs) }
            }) {
              Text(tr('second_opinion_advisory_only'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.tertiary)
                .id(this.idPrefix + '.advisory')
              Text(this.footerMetaText(this.opinion))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.tertiary)
                .id(this.idPrefix + '.quota')
            }
            .width('100%')
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.subtle)
        .borderRadius(Tokens.radiusControl)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: Tokens.radiusControl
        })
        .id(this.idPrefix + '.panel')
      }
    }
  }
}
