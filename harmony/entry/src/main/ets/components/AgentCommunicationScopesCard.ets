import { LengthMetrics } from '@kit.ArkUI';
import {
  AGENT_COMM_POLL_INTERVAL_MS,
  AGENT_COMM_POLL_TIMEOUT_MS,
  type AgentCommunicationGrant,
  type AgentCommunicationScopeFilter,
  agentCommunicationGrantsPath,
  agentCommunicationHeaders,
  buildToggleAgentCommunicationPayload,
  classifyOutboundError,
  classifyRevokeAgentCommunicationError,
  extractAgentCommunicationGrants,
  filterAgentCommunicationGrants,
  formatGrantDeadlineDisplay,
  outboundMessagesPath,
  type OutboundMessagesState,
  parseOutboundApprovalPollResponse,
  parseOutboundMessagesResponse,
  parseOutboundTogglePostResponse,
  removeRevokedAgentCommunicationGrant,
  revokeAgentCommunicationGrantPath
} from '../core/AgentCommunication';
import { interfaceIntlLocale, supportedInterfaceLocale } from '../core/ClientLocale';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaStatusPill, type PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface ParsedCommError {
  status: number;
  code: string;
  rawBody: string;
}

function httpErrorCode(err: Object): ParsedCommError {
  if (err instanceof HttpFailure) {
    return { status: err.status, code: err.code || '', rawBody: err.rawBody || '' };
  }
  return { status: 0, code: '', rawBody: '' };
}

@ComponentV2
export struct AgentCommunicationScopesCard {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;
  @Param showSwitch: boolean = true;
  @Param collapsible: boolean = false;
  @Local private expanded: boolean = false;
  @Param todoId: string = '';
  @Param machineId: string = '';
  @Param sessionId: string = '';
  @Param managerOverride: string = '';

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private outbound: OutboundMessagesState = {
    identity: 'bot',
    privacy: '',
    agentCommunication: false,
    approvalId: ''
  };
  @Local private grants: AgentCommunicationGrant[] = [];
  @Local private loading: boolean = false;
  @Local private loadError: string = '';
  @Local private toggleSubmitting: boolean = false;
  @Local private pendingApprovalId: string = '';
  @Local private toggleNotice: string = '';
  @Local private toggleError: string = '';
  @Local private revokingId: string = '';
  @Local private revokeError: string = '';

  private mounted: boolean = false;
  private scopeEpoch: number = 0;
  private loadSeq: number = 0;
  private pollTimer: number = -1;
  private pollStartedMs: number = 0;
  private pollSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    void this.reloadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.resetScope();
  }

  @Monitor('model', 'model.connected', 'model.profile', 'model.rosterDefaultId', 'model.demo', 'showSwitch', 'collapsible', 'managerOverride', 'todoId', 'machineId', 'sessionId')
  onScopeChanged(): void {
    this.resetScope();
    void this.reloadAll();
  }

  private resetScope(): void {
    this.scopeEpoch++;
    this.loadSeq++;
    this.stopPolling();
    this.expanded = false;
    this.grants = [];
    this.outbound = { identity: 'bot', privacy: '', agentCommunication: false, approvalId: '' };
    this.loading = false;
    this.loadError = '';
    this.toggleSubmitting = false;
    this.revokingId = '';
    this.pendingApprovalId = '';
    this.toggleNotice = '';
    this.toggleError = '';
    this.revokeError = '';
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

  private stopPolling(): void {
    this.pollSeq++;
    if (this.pollTimer >= 0) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private hasScope(): boolean {
    return this.showSwitch || !!this.todoId.trim() || (!!this.machineId.trim() && !!this.sessionId.trim());
  }

  private scopeGuard(): () => boolean {
    const epoch = this.scopeEpoch;
    const model = this.model;
    const manager = this.activeManager();
    const todo = this.todoId, machine = this.machineId, session = this.sessionId;
    const generation = model.connectionGeneration(), scope = model.scope();
    return (): boolean => this.mounted && this.hasScope() && this.scopeEpoch === epoch &&
      model === this.model && model.connected && !model.demo && model.owns(generation, scope) &&
      manager === this.activeManager() && todo === this.todoId && machine === this.machineId && session === this.sessionId;
  }

  @Computed get visibleGrants(): AgentCommunicationGrant[] {
    if (!this.hasScope()) return [];
    const filter: AgentCommunicationScopeFilter = {
      todoId: this.todoId,
      machineId: this.machineId,
      sessionId: this.sessionId,
      includeExpired: true,
      nowMs: Date.now()
    };
    return filterAgentCommunicationGrants(this.grants, filter);
  }

  private errorKeyForKind(kind: string): string {
    switch (kind) {
      case 'forbidden': return 'agent_comm_error_forbidden';
      case 'conflict': return 'agent_comm_error_conflict';
      case 'bad_request': return 'agent_comm_error_bad_request';
      case 'unavailable': return 'agent_comm_error_unavailable';
      case 'already_removed': return 'agent_comm_already_removed';
      default: return 'failed';
    }
  }

  private async reloadAll(): Promise<void> {
    if (!this.mounted || (!this.expanded && this.collapsible) || !this.hasScope() || !this.model.connected || this.model.demo) {
      this.loading = false;
      return;
    }
    const owner = this.model;
    const manager = this.activeManager();
    const headers = agentCommunicationHeaders(manager);
    const seq = ++this.loadSeq;
    const current = this.scopeGuard();
    const valid = (): boolean => seq === this.loadSeq && current();

    this.loading = true;
    this.loadError = '';
    try {
      const repo = owner.repo();
      const emptyOutbound: Record<string, Object> = {};
      const outboundPromise: Promise<Record<string, Object>> = this.showSwitch
        ? repo.call(outboundMessagesPath(), 'GET', undefined, '', valid, false, undefined, false, undefined, headers)
        : Promise.resolve(emptyOutbound);
      const grantsPromise: Promise<Record<string, Object>> = repo.call(
        agentCommunicationGrantsPath(),
        'GET',
        undefined,
        '',
        valid,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      const results: Record<string, Object>[] = await Promise.all([outboundPromise, grantsPromise]);
      if (!valid()) return;
      if (this.showSwitch) {
        const parsedOutbound = parseOutboundMessagesResponse(results[0]);
        this.outbound = parsedOutbound;
        if (parsedOutbound.approvalId && !this.pendingApprovalId) {
          this.pendingApprovalId = parsedOutbound.approvalId;
          this.startPolling(parsedOutbound.approvalId);
        }
      }
      this.grants = extractAgentCommunicationGrants(results[1]).grants;
    } catch (err) {
      if (!valid()) return;
      const info = httpErrorCode(err as Object);
      const kind = classifyOutboundError(info.status, info.code, info.rawBody);
      this.loadError = kind !== 'failed'
        ? tr(this.errorKeyForKind(kind))
        : (info.code ? trError(info.code) : tr('failed'));
    } finally {
      if (valid()) {
        this.loading = false;
      }
    }
  }

  private startPolling(approvalId: string): void {
    const clean = (approvalId || '').trim();
    if (!clean || !this.mounted) return;
    this.stopPolling();
    const mySeq = this.pollSeq;
    this.pollStartedMs = Date.now();
    this.scheduleNextPoll(clean, mySeq);
  }

  private scheduleNextPoll(approvalId: string, mySeq: number): void {
    if (!this.mounted || mySeq !== this.pollSeq) return;
    if (Date.now() - this.pollStartedMs > AGENT_COMM_POLL_TIMEOUT_MS) {
      this.pendingApprovalId = '';
      this.toggleNotice = tr('agent_comm_declined_notice');
      return;
    }
    this.pollTimer = setTimeout(() => {
      this.pollTimer = -1;
      void this.pollApprovalOnce(approvalId, mySeq);
    }, AGENT_COMM_POLL_INTERVAL_MS);
  }

  private async pollApprovalOnce(approvalId: string, mySeq: number): Promise<void> {
    if (!this.mounted || mySeq !== this.pollSeq || !this.model.connected || this.model.demo) return;
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const headers = agentCommunicationHeaders(this.activeManager());
    try {
      const res = await owner.repo().call(
        outboundMessagesPath(approvalId),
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
      if (!this.mounted || mySeq !== this.pollSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      const status = parseOutboundApprovalPollResponse(res);
      if (status === 'pending') {
        this.scheduleNextPoll(approvalId, mySeq);
        return;
      }
      this.stopPolling();
      this.pendingApprovalId = '';
      if (status === 'approved') {
        this.toggleNotice = '';
        this.toggleError = '';
        Haptics.success();
        toastCenter.success(tr('agent_comm_approved_toast'));
      } else {
        this.toggleNotice = tr('agent_comm_declined_notice');
      }
      await this.reloadAll();
    } catch (err) {
      if (!this.mounted || mySeq !== this.pollSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      const info = httpErrorCode(err as Object);
      if (info.status === 404 || info.status === 403 || info.status === 401) {
        this.stopPolling();
        this.pendingApprovalId = '';
        if (info.status === 404) {
          this.toggleNotice = tr('agent_comm_declined_notice');
        } else {
          const kind = classifyOutboundError(info.status, info.code, info.rawBody);
          this.toggleError = tr(this.errorKeyForKind(kind));
        }
        await this.reloadAll();
        return;
      }
      this.scheduleNextPoll(approvalId, mySeq);
    }
  }

  private async requestToggle(nextEnabled: boolean): Promise<void> {
    if (
      this.toggleSubmitting ||
      this.pendingApprovalId !== '' ||
      !this.model.connected ||
      this.model.demo
    ) {
      return;
    }
    const owner = this.model;
    const current = this.scopeGuard();
    const headers = agentCommunicationHeaders(this.activeManager());
    this.toggleSubmitting = true;
    this.toggleError = '';
    this.toggleNotice = '';
    try {
      const res = await owner.repo().call(
        outboundMessagesPath(),
        'POST',
        buildToggleAgentCommunicationPayload(nextEnabled),
        '',
        current,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      if (!current()) return;
      const parsed = parseOutboundTogglePostResponse(res);
      if (parsed.status === 'pending' && parsed.approvalId) {
        Haptics.tap();
        this.pendingApprovalId = parsed.approvalId;
        this.toggleNotice = tr('agent_comm_pending_notice');
        this.startPolling(parsed.approvalId);
      } else if (parsed.status === 'unchanged') {
        await this.reloadAll();
      }
    } catch (err) {
      if (!current()) return;
      Haptics.error();
      const info = httpErrorCode(err as Object);
      const kind = classifyOutboundError(info.status, info.code, info.rawBody);
      this.toggleError = kind !== 'failed'
        ? tr(this.errorKeyForKind(kind))
        : (info.code ? trError(info.code) : tr('failed'));
    } finally {
      if (current()) {
        this.toggleSubmitting = false;
      }
    }
  }

  private confirmRevokeGrant(grant: AgentCommunicationGrant): void {
    if (this.revokingId || !this.model.connected || this.model.demo) return;
    const current = this.scopeGuard();
    const targetId = grant.id;
    const confirmedKey = this.grantKey(grant);
    const d = grant.delegation;
    const summaryLine = [d.topic, grant.channel, grant.target, grant.scenario, grant.actions.join(', '),
      tr(grant.identity === 'user' ? 'agent_comm_identity_user' : 'agent_comm_identity_bot'),
      d.recipients.join(', '), [d.machineId, d.sessionId].filter((part: string) => !!part).join(' / '), d.todoId,
      this.deadlineText(grant), d.allowGroups ? tr('agent_comm_allow_groups') : '',
      d.allowEveryone ? tr('agent_comm_allow_everyone') : '', tr('agent_comm_revoke_confirm_body')]
      .filter((part: string) => !!part).join('\n');

    this.getUIContext().showAlertDialog({
      title: tr('agent_comm_revoke_confirm_title'),
      message: summaryLine,
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: tr('cancel'),
        action: () => {}
      },
      secondaryButton: {
        value: tr('agent_comm_revoke'),
        fontColor: Colors.danger,
        action: () => {
          if (!current() || !this.visibleGrants.some((item: AgentCommunicationGrant) => this.grantKey(item) === confirmedKey)) return;
          void this.performRevokeGrant(targetId);
        }
      }
    });
  }

  private async performRevokeGrant(grantId: string): Promise<void> {
    if (!grantId || this.revokingId || !this.model.connected || this.model.demo) return;
    const owner = this.model;
    const current = this.scopeGuard();
    const headers = agentCommunicationHeaders(this.activeManager());
    this.revokingId = grantId;
    this.revokeError = '';
    try {
      const reply = await owner.repo().call(
        revokeAgentCommunicationGrantPath(grantId),
        'DELETE',
        undefined,
        '',
        current,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      if (!current()) return;
      if (reply['ok'] !== true) throw new Error('failed');
      this.grants = removeRevokedAgentCommunicationGrant(this.grants, grantId);
      Haptics.success();
      toastCenter.success(tr('agent_comm_revoked_toast'));
      void this.reloadAll();
    } catch (err) {
      if (!current()) return;
      const info = httpErrorCode(err as Object);
      const kind = classifyRevokeAgentCommunicationError(info.status, info.code, info.rawBody);
      if (kind === 'already_removed') {
        this.grants = removeRevokedAgentCommunicationGrant(this.grants, grantId);
        toastCenter.info(tr('agent_comm_already_removed'));
        void this.reloadAll();
      } else if (kind === 'conflict') {
        this.revokeError = tr('agent_comm_error_conflict');
        void this.reloadAll();
      } else {
        Haptics.error();
        this.revokeError = kind !== 'failed'
          ? tr(this.errorKeyForKind(kind))
          : (info.code ? trError(info.code) : tr('failed'));
      }
    } finally {
      if (current()) {
        this.revokingId = '';
      }
    }
  }

  private deadlineTone(status: string): PersonaStatusTone {
    if (status === 'expired') return 'danger';
    if (status === 'active') return 'unread';
    return 'neutral';
  }

  private deadlineText(grant: AgentCommunicationGrant): string {
    const info = formatGrantDeadlineDisplay(grant.delegation.expiresAt, Date.now(), this.activeLocale());
    if (info.status === 'none' || !info.exactTime) return '';
    if (info.status === 'expired') {
      return tr('agent_comm_expires_expired').replace('{when}', info.exactTime);
    }
    const label = info.aheadText ? `${info.exactTime} · ${info.aheadText}` : info.exactTime;
    return tr('agent_comm_expires_active').replace('{when}', label);
  }

  private grantKey(grant: AgentCommunicationGrant): string {
    const d = grant.delegation;
    return [grant.id, grant.identity, grant.channel, grant.target, grant.scenario, d.machineId, d.sessionId,
      d.todoId, d.topic, d.expiresAt, String(d.allowGroups), String(d.allowEveryone),
      String(grant.actions.length), ...grant.actions, ...d.recipients].map((part: string) => encodeURIComponent(part)).join('|');
  }

  @Builder grantCard(grant: AgentCommunicationGrant) {
    Column({ space: Tokens.spaceS }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        PersonaStatusPill({
          tone: grant.identity === 'user' ? 'needs' : 'neutral',
          label: grant.identity === 'user' ? tr('agent_comm_identity_user') : tr('agent_comm_identity_bot'),
          showDot: true
        })

        if (grant.delegation.todoId) {
          PersonaStatusPill({
            tone: 'working',
            label: tr('agent_comm_task_badge').replace('{task}', grant.delegation.todoId)
          })
        }

        if (this.deadlineText(grant)) {
          PersonaStatusPill({
            tone: this.deadlineTone(formatGrantDeadlineDisplay(grant.delegation.expiresAt, Date.now(), this.activeLocale()).status),
            label: this.deadlineText(grant)
          })
        }
      }
      .width('100%')

      if (grant.channel || grant.target || grant.scenario || grant.actions.length) {
        Text([grant.channel, grant.target, grant.scenario, grant.actions.join(', ')].filter((part: string) => !!part).join(' · '))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink).width('100%')
      }

      if (grant.delegation.topic) {
        Column({ space: 2 }) {
          Text(tr('agent_comm_topic_label'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
          Text(grant.delegation.topic)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }

      if (grant.delegation.recipients.length > 0) {
        Column({ space: Tokens.spaceXxs }) {
          Text(tr('agent_comm_recipients_label'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
          Flex({
            wrap: FlexWrap.Wrap,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
          }) {
            ForEach(grant.delegation.recipients, (recipient: string, ix: number) => {
              PersonaStatusPill({
                tone: 'neutral',
                label: recipient
              })
            }, (recipient: string, ix: number) => grant.id + ':rcpt:' + recipient + ':' + String(ix))
          }
          .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }

      if (grant.delegation.machineId || grant.delegation.sessionId) {
        Text(
          tr('agent_comm_agent_label') + ': ' +
          [grant.delegation.machineId, grant.delegation.sessionId].filter((s: string) => !!s).join(' / ')
        )
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
      }

      Column({ space: Tokens.spaceXs }) {
        if (grant.delegation.todoId || grant.delegation.allowGroups || grant.delegation.allowEveryone) {
          Flex({
            wrap: FlexWrap.Wrap,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
          }) {
            if (grant.delegation.todoId) {
              Text(tr('agent_comm_until_task_done'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
            if (grant.delegation.allowGroups) {
              PersonaStatusPill({ tone: 'neutral', label: tr('agent_comm_allow_groups') })
            }
            if (grant.delegation.allowEveryone) {
              PersonaStatusPill({ tone: 'needs', label: tr('agent_comm_allow_everyone') })
            }
          }
          .width('100%')
        }

        Flex({
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.End,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center
        }) {
          Button(this.revokingId === grant.id ? tr('loading') : tr('agent_comm_revoke'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.danger)
            .backgroundColor(Colors.dangerWash)
            .accessibilityText(tr('agent_comm_revoke'))
            .enabled(!this.revokingId && this.model.connected && !this.model.demo)
            .onClick(() => {
              Haptics.tap();
              this.confirmRevokeGrant(grant);
            })
            .id('agent_comm.revoke.' + grant.id)
        }
        .width('100%')
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.subtle)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .id('agent_comm.grant.' + grant.id)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      if (this.collapsible) {
        Button(tr('agent_comm_scopes_title'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({ minHeight: Tokens.touch }).accessibilityText(tr('agent_comm_scopes_title'))
          .onClick(() => {
            if (this.expanded) this.resetScope();
            else { this.expanded = true; void this.reloadAll(); }
          })
      }
      if (!this.collapsible || this.expanded) this.panel()
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder panel() {
    Column({ space: Tokens.spaceM }) {
      if (this.showSwitch) PersonaSectionLabel({ text: tr('agent_comm_title') })

      if (this.showSwitch) {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceM }) {
            Column({ space: 2 }) {
              Text(tr('agent_comm_switch_title'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .width('100%')
              Text(tr('agent_comm_switch_desc'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            if (this.toggleSubmitting) {
              LoadingProgress().width(20).height(20)
            } else {
              Toggle({ type: ToggleType.Switch, isOn: this.outbound.agentCommunication })
                .selectedColor(Colors.action)
                .enabled(
                  this.model.connected &&
                  !this.model.demo &&
                  !this.toggleSubmitting && !this.loading && !this.loadError &&
                  this.pendingApprovalId === ''
                )
                .accessibilityText(tr('agent_comm_switch_title'))
                .onChange((checked: boolean) => {
                  if (checked !== this.outbound.agentCommunication) {
                    void this.requestToggle(checked);
                  }
                })
                .id('agent_comm.switch')
            }
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })

          if (this.pendingApprovalId) {
            Row({ space: Tokens.spaceS }) {
              Text(this.toggleNotice || tr('agent_comm_pending_notice'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.needsMark)
                .layoutWeight(1)
              Button(tr('agent_comm_pending_retry'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                .constraintSize({ minHeight: Tokens.touch })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .accessibilityText(tr('agent_comm_pending_retry'))
                .onClick(() => {
                  Haptics.tap();
                  if (this.pendingApprovalId) {
                    void this.pollApprovalOnce(this.pendingApprovalId, this.pollSeq);
                  } else {
                    void this.reloadAll();
                  }
                })
                .id('agent_comm.pending.retry')
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
            .padding(Tokens.spaceS)
            .backgroundColor(Colors.needsWash)
            .borderRadius(Tokens.radiusControl)
          } else if (this.toggleNotice) {
            Text(this.toggleNotice)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
          }

          if (this.toggleError) {
            Text(this.toggleError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
          }
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.card(this.elevated))
        .borderRadius(PhoneStyle.cardRadius)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: PhoneStyle.cardRadius
        })
      }

      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('agent_comm_scopes_title'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
          if (this.loading) {
            LoadingProgress().width(18).height(18)
          }
        }
        .width('100%')

        if (this.loadError) {
          Row({ space: Tokens.spaceS }) {
            Text(this.loadError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
              .constraintSize({ minHeight: Tokens.touch })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
              .accessibilityText(tr('retry'))
              .onClick(() => { void this.reloadAll(); })
              .id('agent_comm.reload')
          }
          .width('100%')
        } else if (this.revokeError) {
          Text(this.revokeError)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
        }

        if (this.visibleGrants.length === 0 && !this.loading && !this.loadError) {
          Text(tr('agent_comm_empty'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
            .id('agent_comm.empty')
        } else {
          Column({ space: Tokens.spaceS }) {
            ForEach(
              this.visibleGrants,
              (grant: AgentCommunicationGrant) => {
                this.grantCard(grant);
              },
              (grant: AgentCommunicationGrant) => this.grantKey(grant)
            )
          }
          .width('100%')
        }

        Text(tr('agent_comm_scopes_footer'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.card(this.elevated))
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('settings.agent_comm.card')
  }
}
