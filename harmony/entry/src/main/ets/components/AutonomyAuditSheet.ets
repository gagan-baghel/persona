import { LengthMetrics } from '@kit.ArkUI';
import {
  actionKindLabelKey,
  AUTONOMOUS_ACTION_KINDS,
  type AutonomousAuditEntry,
  type AutonomousAuditFilter,
  type AutonomousRollbackState,
  autonomyAuditErrorKey,
  autonomyAuditHeaders,
  autonomyAuditListPath,
  autonomyAuditRollbackPath,
  callerRoleLabelKey,
  classifyAutonomyAuditError,
  formatAutonomyAuditTimestamps,
  parseAutonomyAuditListResponse,
  parseAutonomyRollbackResponse,
  replaceRolledBackEntry,
  rollbackStateLabelKey
} from '../core/AutonomyAudit';
import { interfaceIntlLocale, supportedInterfaceLocale } from '../core/ClientLocale';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSheetHeader, PersonaStatusPill, type PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface AuditHttpErrorInfo {
  status: number;
  code: string;
  rawBody: string;
}

function auditHttpError(err: Object): AuditHttpErrorInfo {
  if (err instanceof HttpFailure) {
    return { status: err.status, code: err.code || '', rawBody: err.rawBody || '' };
  }
  return { status: 0, code: '', rawBody: '' };
}

@ComponentV2
export struct AutonomyAuditSheet {
  @Require @Param model: ClientModel;
  @Param managerOverride: string = '';
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private entries: AutonomousAuditEntry[] = [];
  @Local private loading: boolean = false;
  @Local private loadError: string = '';
  @Local private rollbackError: string = '';
  @Local private rollingBackId: string = '';
  @Local private filterReversible: 'all' | 'true' = 'all';
  @Local private filterKind: string = 'all';

  private mounted: boolean = false;
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadAudit();
  }

  aboutToDisappear(): void {
    this.mounted = false;
  }

  @Monitor('model', 'model.connected', 'model.profile', 'managerOverride')
  onScopeChanged(): void {
    void this.loadAudit();
  }

  private activeManager(): string {
    return (this.managerOverride || this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private activeLocale(): string {
    const lang = (this.model.language || '').trim();
    if (lang && lang !== 'default') {
      return supportedInterfaceLocale(lang);
    }
    return interfaceIntlLocale();
  }

  private async loadAudit(): Promise<void> {
    if (!this.mounted || !this.model.connected || this.model.demo) {
      this.loading = false;
      this.entries = [];
      return;
    }
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const headers = autonomyAuditHeaders(this.activeManager());
    const filter: AutonomousAuditFilter = {
      limit: 50,
      actionKind: this.filterKind,
      reversible: this.filterReversible
    };
    const seq = ++this.loadSeq;
    const valid = (): boolean =>
      this.mounted && seq === this.loadSeq && owner === this.model && owner.owns(generation, scope);

    this.loading = true;
    this.loadError = '';
    try {
      const res = await owner.repo().call(
        autonomyAuditListPath(filter),
        'GET',
        undefined,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      if (!valid()) return;
      const parsed = parseAutonomyAuditListResponse(res);
      this.entries = parsed.entries;
    } catch (err) {
      if (!valid()) return;
      const info = auditHttpError(err as Object);
      const kind = classifyAutonomyAuditError(info.status, info.code, info.rawBody);
      this.loadError = tr(autonomyAuditErrorKey(kind) || 'autonomy_error_failed');
    } finally {
      if (valid()) {
        this.loading = false;
      }
    }
  }

  private confirmRollback(entry: AutonomousAuditEntry): void {
    if (this.rollingBackId || entry.rollbackState !== 'available' || !this.model.connected || this.model.demo) {
      return;
    }
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const targetId = entry.id;
    const msg = (entry.summary ? entry.summary + '\n\n' : '') + tr('autonomy_rollback_confirm_body');
    this.getUIContext().showAlertDialog({
      title: tr('autonomy_rollback_confirm_title'),
      message: msg,
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: tr('cancel'),
        action: () => {}
      },
      secondaryButton: {
        value: tr('autonomy_rollback_btn'),
        fontColor: Colors.action,
        action: () => {
          if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
          void this.performRollback(targetId);
        }
      }
    });
  }

  private async performRollback(entryId: string): Promise<void> {
    if (!entryId || this.rollingBackId || !this.model.connected || this.model.demo) return;
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const headers = autonomyAuditHeaders(this.activeManager());
    this.rollingBackId = entryId;
    this.rollbackError = '';
    try {
      const res = await owner.repo().call(
        autonomyAuditRollbackPath(entryId),
        'POST',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      const parsed = parseAutonomyRollbackResponse(res);
      this.entries = replaceRolledBackEntry(
        this.entries,
        parsed.entry,
        entryId,
        new Date().toISOString()
      );
      Haptics.success();
      toastCenter.success(parsed.summary || tr('autonomy_rollback_success'));
      owner.refreshAssistantSettings().catch(() => undefined);
    } catch (err) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      const info = auditHttpError(err as Object);
      const kind = classifyAutonomyAuditError(info.status, info.code, info.rawBody);
      const errKey = autonomyAuditErrorKey(kind);
      if (kind === 'already_rolled_back') {
        this.entries = replaceRolledBackEntry(this.entries, undefined, entryId, '');
        toastCenter.info(tr(errKey));
        void this.loadAudit();
      } else if (kind === 'rollback_conflict') {
        Haptics.error();
        this.rollbackError = tr(errKey);
        void this.loadAudit();
      } else {
        Haptics.error();
        if (kind !== 'failed' && errKey) {
          this.rollbackError = tr(errKey);
        } else {
          const translated = info.code ? trError(info.code) : '';
          this.rollbackError = translated && translated !== tr('failed')
            ? translated
            : tr('autonomy_error_failed');
        }
      }
    } finally {
      if (this.mounted) {
        this.rollingBackId = '';
      }
    }
  }

  private stateTone(state: AutonomousRollbackState): PersonaStatusTone {
    if (state === 'available') return 'unread';
    if (state === 'rolled_back') return 'working';
    return 'neutral';
  }

  private kindMenuItems(): MenuElement[] {
    const items: MenuElement[] = [
      {
        value: tr('autonomy_filter_all'),
        action: () => {
          this.filterKind = 'all';
          void this.loadAudit();
        }
      }
    ];
    for (const kind of AUTONOMOUS_ACTION_KINDS) {
      items.push({
        value: tr(actionKindLabelKey(kind)),
        action: () => {
          this.filterKind = kind;
          void this.loadAudit();
        }
      });
    }
    return items;
  }

  @Builder entryCard(entry: AutonomousAuditEntry) {
    Column({ space: Tokens.spaceS }) {
      Column({ space: Tokens.spaceXs }) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
        }) {
          PersonaStatusPill({
            tone: 'neutral',
            label: tr(actionKindLabelKey(entry.actionKind))
          })
          PersonaStatusPill({
            tone: 'neutral',
            label: tr(callerRoleLabelKey(entry.callerRole))
          })
          PersonaStatusPill({
            tone: this.stateTone(entry.rollbackState),
            label: tr(rollbackStateLabelKey(entry.rollbackState)),
            showDot: true
          })
          if (formatAutonomyAuditTimestamps(entry, Date.now(), this.activeLocale()).recordedShort) {
            Text(formatAutonomyAuditTimestamps(entry, Date.now(), this.activeLocale()).recordedShort)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
          }
        }
        .width('100%')
      }
      .width('100%')

      Text(entry.summary || entry.toolName || entry.actionKind)
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .wordBreak(WordBreak.BREAK_WORD)
        .width('100%')

      if (entry.target) {
        Text(tr('autonomy_target_label') + ': ' + entry.target)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
      }

      if (entry.beforeSummary || entry.afterSummary) {
        Column({ space: Tokens.spaceXxs }) {
          if (entry.beforeSummary) {
            Text(tr('autonomy_before_label') + ': ' + entry.beforeSummary)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
          }
          if (entry.afterSummary) {
            Text(tr('autonomy_after_label') + ': ' + entry.afterSummary)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
          }
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.subtle)
        .borderRadius(Tokens.radiusControl)
        .alignItems(HorizontalAlign.Start)
      }

      if (entry.rollbackState === 'rolled_back' &&
        formatAutonomyAuditTimestamps(entry, Date.now(), this.activeLocale()).rolledBackShort) {
        Text(
          tr('autonomy_rolled_back_at').replace(
            '{when}',
            formatAutonomyAuditTimestamps(entry, Date.now(), this.activeLocale()).rolledBackShort
          )
        )
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (entry.rollbackNote) {
        Text(entry.rollbackNote)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
      }

      if (entry.rollbackState === 'available') {
        Flex({
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.End,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center
        }) {
          Button(
            this.rollingBackId === entry.id ? tr('loading') : tr('autonomy_rollback_btn'),
            { type: ButtonType.Capsule }
          )
            .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .accessibilityText(tr('autonomy_rollback_btn'))
            .enabled(!this.rollingBackId && this.model.connected && !this.model.demo)
            .onClick(() => {
              Haptics.tap();
              this.confirmRollback(entry);
            })
            .id('autonomy.audit.rollback.' + entry.id)
        }
        .width('100%')
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .id('autonomy.audit.entry.' + entry.id)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('autonomy_audit_title'),
        subtitle: tr('autonomy_audit_subtitle'),
        closeIdentity: 'autonomy.audit.close',
        closeLabel: tr('close'),
        showDivider: true,
        onClose: () => { this.onClose(); }
      })

      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.Start,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Button(tr('autonomy_filter_all'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.filterReversible === 'all' ? Colors.action : Colors.control)
          .fontColor(this.filterReversible === 'all' ? Colors.onAction : Colors.ink)
          .accessibilityText(tr('autonomy_filter_all'))
          .onClick(() => {
            this.filterReversible = 'all';
            void this.loadAudit();
          })
          .id('autonomy.audit.filter.all')

        Button(tr('autonomy_filter_reversible'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.filterReversible === 'true' ? Colors.action : Colors.control)
          .fontColor(this.filterReversible === 'true' ? Colors.onAction : Colors.ink)
          .accessibilityText(tr('autonomy_filter_reversible'))
          .onClick(() => {
            this.filterReversible = 'true';
            void this.loadAudit();
          })
          .id('autonomy.audit.filter.reversible')

        Button(
          this.filterKind === 'all'
            ? tr('autonomy_filter_kind_label') + ': ' + tr('autonomy_filter_all')
            : tr(actionKindLabelKey(this.filterKind)),
          { type: ButtonType.Capsule }
        )
          .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .accessibilityText(tr('autonomy_filter_kind_label'))
          .bindMenu(this.kindMenuItems())
          .id('autonomy.audit.filter.kind')

        Button(tr('retry'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.link)
          .accessibilityText(tr('retry'))
          .enabled(!this.loading)
          .onClick(() => { void this.loadAudit(); })
          .id('autonomy.audit.refresh')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceS })

      if (this.rollbackError) {
        Text(this.rollbackError)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceS })
          .width('100%')
      }

      if (this.loading && this.entries.length === 0) {
        Column({ space: Tokens.spaceM }) {
          LoadingProgress().width(28).height(28)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (this.loadError) {
        Column({ space: Tokens.spaceM }) {
          Text(this.loadError)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
            .textAlign(TextAlign.Center)
          Button(tr('retry'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .accessibilityText(tr('retry'))
            .onClick(() => { void this.loadAudit(); })
            .id('autonomy.audit.error.retry')
        }
        .width('100%')
        .layoutWeight(1)
        .padding(Tokens.page)
        .justifyContent(FlexAlign.Center)
      } else if (this.entries.length === 0) {
        Column({ space: Tokens.spaceS }) {
          Text(tr('autonomy_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .padding(Tokens.page)
        .justifyContent(FlexAlign.Center)
        .id('autonomy.audit.empty')
      } else {
        List({ space: Tokens.spaceM }) {
          ForEach(
            this.entries,
            (entry: AutonomousAuditEntry) => {
              ListItem() {
                this.entryCard(entry);
              }
            },
            (entry: AutonomousAuditEntry, ix: number) =>
              entry.id + ':' + entry.rollbackState + ':' + entry.rolledBackAt + ':' + String(ix)
          )
        }
        .cachedCount(6)
        .width('100%')
        .layoutWeight(1)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceXl })
        .scrollBar(BarState.Auto)
        .id('autonomy.audit.list')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('autonomy.audit.sheet')
  }
}
