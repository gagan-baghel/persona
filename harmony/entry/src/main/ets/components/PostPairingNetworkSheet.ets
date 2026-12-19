import { pasteboard } from '@kit.BasicServicesKit';
import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { hubCredentialOrigin } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { HubAccess } from '../core/HubAccess';
import type { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Wire } from '../models/Wire';
import {
  AUTH_PAIR_CODES_PATH,
  buildHubAddressEntries,
  buildMeshViaAddressEntries,
  buildPairCodeRequestBody,
  findAddressIndex,
  formatHubCredentialOrigin,
  formatPairCodeCountdown,
  isLoopbackHubUrl,
  mergeHubAddressEntries,
  pairCodeSecondsLeft,
  parsePairCodeResponse,
  removeAddressMatching,
  reorderAddressList,
  selectConnectDeviceQrPayload,
  validateCloudflareAccessDraft,
  validateHubAddressInput
} from '../core/PostPairingNetwork';
import type {
  ConnectDevicePairCode,
  ConnectDeviceTarget,
  HubAddressEntry,
  HubAddressRouteKind,
  HubReachabilityStatus
} from '../core/PostPairingNetwork';

type NetworkTab = 'addresses' | 'cf_access' | 'connect_qr';

/**
 * Post-Pairing Network & Connection Management Sheet:
 *   1. Hub Addresses (direct/LAN/relay/Cloudflare): view, add, reorder, remove, test reachability
 *   2. Cloudflare Access Service Token: configure/clear encrypted CF-Access-Client-Id / Secret without leaking secrets
 *   3. Connect Another Device QR: HarmonyOS `QRCode(value)` + single-use pairing code/link with live countdown
 */
@ComponentV2
export struct PostPairingNetworkSheet {
  @Require @Param model: ClientModel;
  @Param initialTab: NetworkTab = 'addresses';
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private activeTab: NetworkTab = 'addresses';
  @Local private draftAddress: string = '';
  @Local private savingAddresses: boolean = false;
  @Local private reachabilityMap: Record<string, HubReachabilityStatus> = {};

  // Cloudflare Access state (never retains plaintext secret after save)
  @Local private cfConfigured: boolean = false;
  @Local private cfOrigin: string = '';
  @Local private cfClientId: string = '';
  @Local private cfClientSecret: string = '';
  @Local private cfSaving: boolean = false;
  @Local private cfError: string = '';

  // Connect Another Device QR state
  @Local private qrTarget: ConnectDeviceTarget = 'app';
  @Local private pairCode: ConnectDevicePairCode | undefined = undefined;
  @Local private qrLoading: boolean = false;
  @Local private qrError: string = '';
  @Local private nowMs: number = Date.now();
  private countdownTimer: number = -1;
  private mounted: boolean = false;
  private qrSerial: number = 0;
  private accessSerial: number = 0;
  private lastHubProfileKey: string = '';

  private hubProfileKey(): string {
    return (this.model.profile.id || '') + '|' + (this.model.profile.baseUrl || '') + '|' + (this.model.demo ? 'demo' : 'live');
  }

  private primaryCredentialOrigin(): string {
    const primary = this.primaryHubUrl();
    if (!primary) return '';
    try {
      return hubCredentialOrigin(primary);
    } catch (_) {
      return formatHubCredentialOrigin(primary);
    }
  }

  @Monitor('model', 'model.profile')
  onHubProfileChanged(): void {
    const nextKey = this.hubProfileKey();
    if (nextKey === this.lastHubProfileKey) return;
    this.lastHubProfileKey = nextKey;
    this.qrSerial++;
    this.accessSerial++;
    this.pairCode = undefined;
    this.qrLoading = false;
    this.qrError = '';
    this.reachabilityMap = {};
    this.draftAddress = '';
    this.cfConfigured = false;
    this.cfOrigin = this.primaryCredentialOrigin();
    this.cfClientId = '';
    this.cfClientSecret = '';
    this.cfError = '';
    if (this.mounted) {
      void this.loadAccessSummary();
      if (this.activeTab === 'connect_qr') {
        void this.generatePairCode();
      }
    }
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.activeTab = this.initialTab;
    this.lastHubProfileKey = this.hubProfileKey();
    this.nowMs = Date.now();
    this.countdownTimer = setInterval(() => {
      if (this.mounted && this.pairCode) this.nowMs = Date.now();
    }, 1000);
    void this.loadAccessSummary();
    if (this.initialTab === 'connect_qr') {
      void this.generatePairCode();
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.qrSerial++;
    this.accessSerial++;
    if (this.countdownTimer !== -1) {
      clearInterval(this.countdownTimer);
      this.countdownTimer = -1;
    }
    // Clear sensitive input buffer on dismiss
    this.cfClientSecret = '';
  }

  private primaryHubUrl(): string {
    return this.model.profile.baseUrl || (this.model.demo ? 'https://demo.hub.local' : '');
  }

  private candidateUrls(): string[] {
    return this.model.profile.addresses.slice();
  }

  private viaCandidateUrls(): string[] {
    return (this.model.profile.viaAddresses || []).slice();
  }

  private activeRouteUrl(): string {
    if (!this.model.connected) return '';
    return (typeof this.model.activeRouteUrl === 'function' ? this.model.activeRouteUrl() : '') || this.primaryHubUrl();
  }

  private addressEntries(): HubAddressEntry[] {
    const primary = this.primaryHubUrl();
    const directEntries = buildHubAddressEntries(primary, this.candidateUrls(), this.model.connected ? primary : '', this.cfConfigured ? this.cfOrigin : '');
    const activeUrl = this.activeRouteUrl();
    const viaEntries = buildMeshViaAddressEntries(this.viaCandidateUrls(), activeUrl);
    return mergeHubAddressEntries(directEntries, viaEntries, activeUrl);
  }

  private async loadAccessSummary(): Promise<void> {
    const serial = ++this.accessSerial;
    const targetHubId = this.model.profile.id;
    try {
      const summary = await this.model.readHubAccessSummary(targetHubId);
      if (!this.mounted || serial !== this.accessSerial || this.model.profile.id !== targetHubId) return;
      this.cfConfigured = Wire.bool(summary, 'configured');
      this.cfOrigin = Wire.text(summary, 'origin') || this.primaryCredentialOrigin();
    } catch (_) {
      if (!this.mounted || serial !== this.accessSerial || this.model.profile.id !== targetHubId) return;
      this.cfConfigured = false;
      this.cfOrigin = this.primaryCredentialOrigin();
    }
  }

  private routeKindLabelKey(kind: HubAddressRouteKind): string {
    if (kind === 'via') return 'mesh_via_badge_member';
    if (kind === 'lan') return 'net_pair_badge_lan';
    if (kind === 'relay') return 'net_pair_badge_relay';
    if (kind === 'cloudflare') return 'net_pair_badge_cloudflare';
    return 'net_pair_badge_direct';
  }

  private setReachability(url: string, status: HubReachabilityStatus): void {
    const next: Record<string, HubReachabilityStatus> = {};
    for (const k of Object.keys(this.reachabilityMap)) next[k] = this.reachabilityMap[k];
    next[url] = status;
    this.reachabilityMap = next;
  }

  private async testAddress(url: string): Promise<void> {
    Haptics.tap();
    this.setReachability(url, { url, state: 'testing', latencyMs: 0, errorCode: '' });
    try {
      const res = await this.model.testHubAddress(url);
      if (!this.mounted) return;
      const ok = Wire.bool(res, 'reachable');
      const latency = Wire.number(res, 'latency_ms', 0);
      const errCode = Wire.text(res, 'error');
      this.setReachability(url, {
        url,
        state: ok ? 'reachable' : 'unreachable',
        latencyMs: latency,
        errorCode: errCode
      });
    } catch (_) {
      if (!this.mounted) return;
      this.setReachability(url, { url, state: 'unreachable', latencyMs: 0, errorCode: 'unreachable' });
    }
  }

  private draftValidationStatus(): string {
    const candidates = this.candidateUrls();
    const existing = [this.primaryHubUrl()].concat(candidates);
    return validateHubAddressInput(this.draftAddress, existing, candidates.length).status;
  }

  private async addCandidateAddress(): Promise<void> {
    if (this.savingAddresses) return;
    const candidates = this.candidateUrls();
    const existing = [this.primaryHubUrl()].concat(candidates);
    const validation = validateHubAddressInput(this.draftAddress, existing, candidates.length);
    if (validation.status !== 'ready') return;
    this.savingAddresses = true;
    try {
      const next = candidates.concat([validation.normalizedUrl]);
      const ok = await this.model.updateHubAddresses(this.model.profile.id, next);
      if (this.mounted && ok) {
        this.draftAddress = '';
        Haptics.success();
        toastCenter.success(tr('net_pair_saved_toast'));
      }
    } finally {
      if (this.mounted) this.savingAddresses = false;
    }
  }

  private async moveCandidate(url: string, delta: number): Promise<void> {
    const list = this.candidateUrls();
    const idx = findAddressIndex(list, url);
    if (idx < 0) return;
    const reordered = reorderAddressList(list, idx, delta);
    this.savingAddresses = true;
    try {
      const ok = await this.model.updateHubAddresses(this.model.profile.id, reordered);
      if (this.mounted && ok) {
        Haptics.selection();
        toastCenter.success(tr('net_pair_saved_toast'));
      }
    } finally {
      if (this.mounted) this.savingAddresses = false;
    }
  }

  private async removeCandidate(url: string): Promise<void> {
    const next = removeAddressMatching(this.candidateUrls(), url);
    this.savingAddresses = true;
    try {
      const ok = await this.model.updateHubAddresses(this.model.profile.id, next);
      if (this.mounted && ok) {
        Haptics.tick();
        toastCenter.success(tr('net_pair_saved_toast'));
      }
    } finally {
      if (this.mounted) this.savingAddresses = false;
    }
  }

  private async saveCloudflareAccess(): Promise<void> {
    if (this.cfSaving) return;
    const origin = this.primaryCredentialOrigin();
    const check = validateCloudflareAccessDraft(origin, this.cfClientId, this.cfClientSecret);
    if (!check.valid) {
      this.cfError = check.errorCode;
      Haptics.error();
      return;
    }
    this.cfSaving = true;
    this.cfError = '';
    try {
      const accessObj = check.clearing
        ? undefined
        : HubAccess.fromInput(origin, this.cfClientId, this.cfClientSecret);
      await this.model.updateHubAccess(this.model.profile.id, accessObj);
      if (!this.mounted) return;
      this.cfConfigured = !check.clearing;
      this.cfOrigin = origin;
      this.cfClientId = '';
      this.cfClientSecret = '';
      Haptics.success();
      toastCenter.success(tr(check.clearing ? 'net_pair_cf_removed_toast' : 'net_pair_cf_saved_toast'));
    } catch (err) {
      if (!this.mounted) return;
      this.cfError = (err as Error).message || 'failed';
      Haptics.error();
    } finally {
      if (this.mounted) this.cfSaving = false;
    }
  }

  private confirmRemoveAccess(): void {
    this.getUIContext().showAlertDialog({
      title: tr('net_pair_cf_remove'),
      message: tr('net_pair_cf_note'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('net_pair_cf_remove'),
        fontColor: Colors.danger,
        action: () => {
          this.cfClientId = '';
          this.cfClientSecret = '';
          void this.saveCloudflareAccess();
        }
      }
    });
  }

  private async generatePairCode(): Promise<void> {
    const owner = this.model;
    const serial = ++this.qrSerial;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    if (!owner.connected && !owner.demo) {
      this.qrError = 'offline';
      return;
    }
    this.qrLoading = true;
    this.qrError = '';
    try {
      const body = buildPairCodeRequestBody(this.primaryHubUrl());
      const raw = await owner.repo().call(AUTH_PAIR_CODES_PATH, 'POST', body);
      if (!this.mounted || serial !== this.qrSerial || owner !== this.model || !owner.owns(generation, scope)) return;
      const parsed = parsePairCodeResponse(raw, Date.now());
      if (parsed) {
        this.pairCode = parsed;
        this.nowMs = Date.now();
        this.qrError = '';
      } else {
        this.qrError = 'net_pair_qr_failed';
      }
    } catch (err) {
      if (!this.mounted || serial !== this.qrSerial) return;
      this.qrError = (err as Error).message || 'net_pair_qr_failed';
    } finally {
      if (this.mounted && serial === this.qrSerial) {
        this.qrLoading = false;
      }
    }
  }

  private copyToClipboard(text: string): void {
    if (!text) return;
    try {
      pasteboard.getSystemPasteboard().setDataSync(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text)
      );
      Haptics.success();
      toastCenter.success(tr('net_pair_qr_copied_toast'));
    } catch (_) {
      Haptics.error();
    }
  }

  @Builder tabBar() {
    Row({ space: Tokens.spaceXxs }) {
      ForEach(['addresses', 'cf_access', 'connect_qr'], (tab: NetworkTab) => {
        Button({ type: ButtonType.Normal }) {
          Text(
            tr(tab === 'addresses' ? 'net_pair_tab_addresses'
              : tab === 'cf_access' ? 'net_pair_tab_cf_access' : 'net_pair_tab_connect_qr')
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(this.activeTab === tab ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.activeTab === tab ? Colors.ink : Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar })
        .backgroundColor(this.activeTab === tab ? Colors.surface : Color.Transparent)
        .borderRadius(Tokens.radiusControl)
        .accessibilitySelected(this.activeTab === tab)
        .onClick(() => {
          Haptics.selection();
          this.activeTab = tab;
          if (tab === 'connect_qr' && !this.pairCode && !this.qrLoading) {
            void this.generatePairCode();
          }
        })
        .id('net.pair.tab.' + tab)
      }, (tab: NetworkTab) => tab)
    }
    .width('100%')
    .padding(3)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusControl + 2)
  }

  @Builder addressesTab() {
    Column({ space: Tokens.spaceM }) {
      PersonaSectionLabel({ text: tr('net_pair_addresses_header') })

      Column({ space: Tokens.spaceS }) {
        ForEach(this.addressEntries(), (entry: HubAddressEntry, idx: number) => {
          Column({ space: Tokens.spaceXs }) {
            Text(entry.url)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .fontFeature(Tokens.tabularNumerals)
              .copyOption(CopyOptions.LocalDevice)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .wordBreak(WordBreak.BREAK_ALL)
              .width('100%')

            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              if (entry.isPrimary) {
                PersonaStatusPill({ tone: 'needs', label: tr('net_pair_badge_paired') })
              }
              if (entry.isInUse) {
                PersonaStatusPill({ tone: 'unread', label: tr('net_pair_badge_in_use') })
              }
              PersonaStatusPill({
                tone: entry.isVia ? 'working' : 'neutral',
                label: tr(this.routeKindLabelKey(entry.routeKind))
              })
              if (entry.hasAccessToken) {
                PersonaStatusPill({ tone: 'teal', label: tr('net_pair_badge_cloudflare') })
              }
            }
            .width('100%')

            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.SpaceBetween,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
            }) {
              Row({ space: Tokens.spaceXs }) {
                Button(
                  this.reachabilityMap[entry.url]?.state === 'testing'
                    ? tr('net_pair_testing')
                    : tr('net_pair_test_action'),
                  { type: ButtonType.Capsule }
                )
                  .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.link)
                  .backgroundColor(Colors.needsWash)
                  .enabled(this.reachabilityMap[entry.url]?.state !== 'testing')
                  .onClick(() => { void this.testAddress(entry.url); })
                  .id('net.pair.test.' + String(idx))

                if (this.reachabilityMap[entry.url]?.state === 'reachable') {
                  Text(
                    tr('net_pair_reachable_ms')
                      .replace('{ms}', String(this.reachabilityMap[entry.url].latencyMs))
                  )
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.positive)
                    .fontFeature(Tokens.tabularNumerals)
                } else if (this.reachabilityMap[entry.url]?.state === 'unreachable') {
                  Text(tr('net_pair_unreachable'))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.danger)
                }
              }
              .alignItems(VerticalAlign.Center)

              if (!entry.isPrimary && !entry.isVia) {
                Row({ space: Tokens.spaceXs }) {
                  Button({ type: ButtonType.Circle }) {
                    SymbolGlyph(Symbols.up).fontSize('14vp').fontColor([Colors.ink])
                  }
                  .width(Tokens.controlBar)
                  .height(Tokens.controlBar)
                  .backgroundColor(Colors.control)
                  .accessibilityText(tr('net_pair_move_up'))
                  .enabled(!this.savingAddresses && findAddressIndex(this.candidateUrls(), entry.url) > 0)
                  .onClick(() => { void this.moveCandidate(entry.url, -1); })

                  Button({ type: ButtonType.Circle }) {
                    SymbolGlyph(Symbols.down).fontSize('14vp').fontColor([Colors.ink])
                  }
                  .width(Tokens.controlBar)
                  .height(Tokens.controlBar)
                  .backgroundColor(Colors.control)
                  .accessibilityText(tr('net_pair_move_down'))
                  .enabled(
                    !this.savingAddresses &&
                    findAddressIndex(this.candidateUrls(), entry.url) >= 0 &&
                    findAddressIndex(this.candidateUrls(), entry.url) < this.candidateUrls().length - 1
                  )
                  .onClick(() => { void this.moveCandidate(entry.url, 1); })

                  Button({ type: ButtonType.Circle }) {
                    SymbolGlyph($r('sys.symbol.trash')).fontSize('14vp').fontColor([Colors.danger])
                  }
                  .width(Tokens.controlBar)
                  .height(Tokens.controlBar)
                  .backgroundColor(Colors.dangerWash)
                  .accessibilityText(tr('net_pair_remove'))
                  .enabled(!this.savingAddresses)
                  .onClick(() => { void this.removeCandidate(entry.url); })
                }
                .alignItems(VerticalAlign.Center)
              }
            }
            .width('100%')
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.cardBorder(this.env.dark),
            radius: PhoneStyle.cardRadius
          })
          .id('net.pair.address.' + String(idx))
        }, (entry: HubAddressEntry, idx: number) =>
          String(idx) + ':' + entry.url + ':' + (entry.isPrimary ? 'p' : entry.isVia ? 'v' : 'c') + ':' +
          (entry.isInUse ? 'u' : 'n') + ':' + (entry.hasAccessToken ? 'cf' : 'nc') + ':' +
          (this.reachabilityMap[entry.url]?.state || 'idle')
        )
      }
      .width('100%')

      // Add candidate address form
      Column({ space: Tokens.spaceS }) {
        TextInput({ text: this.draftAddress, placeholder: tr('net_pair_add_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((val: string) => { this.draftAddress = val; })
          .id('net.pair.address.input')

        if (this.draftAddress.trim().length > 0) {
          if (this.draftValidationStatus() === 'unsupported_scheme') {
            Text(tr('net_pair_err_scheme'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.danger)
              .width('100%')
          } else if (this.draftValidationStatus() === 'duplicate') {
            Text(tr('net_pair_err_duplicate'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.danger)
              .width('100%')
          } else if (this.draftValidationStatus() === 'limit_reached') {
            Text(tr('net_pair_err_limit'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.danger)
              .width('100%')
          } else if (this.draftValidationStatus() === 'invalid') {
            Text(tr('net_pair_err_invalid'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.danger)
              .width('100%')
          }
        }

        Button(tr('net_pair_add_action'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .enabled(!this.savingAddresses && this.draftValidationStatus() === 'ready')
          .onClick(() => { void this.addCandidateAddress(); })
          .id('net.pair.address.add')

        Text(tr('net_pair_addresses_footer'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')

        if (this.viaCandidateUrls().length > 0) {
          Text(tr('mesh_via_route_note'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .width('100%')
        }
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder cfAccessTab() {
    Column({ space: Tokens.spaceM }) {
      PersonaSectionLabel({ text: tr('net_pair_cf_header') })

      Column({ space: Tokens.spaceM }) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.lock_fill'))
            .fontSize('18vp')
            .fontColor([this.cfConfigured ? Colors.positive : Colors.secondary])
          Text(
            this.cfConfigured
              ? tr('net_pair_cf_configured').replace('{origin}', this.cfOrigin || this.primaryCredentialOrigin())
              : tr('net_pair_cf_not_configured')
          )
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .id('net.pair.cf.status')

        TextInput({ text: this.cfClientId, placeholder: tr('net_pair_cf_client_id') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((val: string) => { this.cfClientId = val; this.cfError = ''; })
          .id('net.pair.cf.id')

        TextInput({ text: this.cfClientSecret, placeholder: tr('net_pair_cf_client_secret') })
          .type(InputType.Password)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((val: string) => { this.cfClientSecret = val; this.cfError = ''; })
          .id('net.pair.cf.secret')

        if (this.cfError) {
          Text(trError(this.cfError))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
        }

        Button(tr('net_pair_cf_save'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .enabled(!this.cfSaving && !!this.cfClientId.trim() && !!this.cfClientSecret.trim())
          .onClick(() => { void this.saveCloudflareAccess(); })
          .id('net.pair.cf.save')

        if (this.cfConfigured) {
          Button(tr('net_pair_cf_remove'), { type: ButtonType.Capsule })
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.danger)
            .backgroundColor(Colors.dangerWash)
            .enabled(!this.cfSaving)
            .onClick(() => this.confirmRemoveAccess())
            .id('net.pair.cf.remove')
        }

        Text(tr('net_pair_cf_note'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder connectQrTab() {
    Column({ space: Tokens.spaceM }) {
      PersonaSectionLabel({ text: tr('net_pair_qr_header') })

      Row({ space: Tokens.spaceXxs }) {
        ForEach(['app', 'web'], (target: ConnectDeviceTarget) => {
          Button({ type: ButtonType.Normal }) {
            Text(tr(target === 'app' ? 'net_pair_qr_target_app' : 'net_pair_qr_target_web'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(this.qrTarget === target ? FontWeight.Bold : FontWeight.Medium)
              .fontColor(this.qrTarget === target ? Colors.ink : Colors.secondary)
          }
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .backgroundColor(this.qrTarget === target ? Colors.surface : Color.Transparent)
          .borderRadius(Tokens.radiusControl)
          .onClick(() => {
            Haptics.selection();
            this.qrTarget = target;
          })
          .id('net.pair.qr.target.' + target)
        }, (target: ConnectDeviceTarget) => target)
      }
      .width('100%')
      .padding(3)
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusControl + 2)

      Column({ space: Tokens.spaceM }) {
        if (this.qrLoading) {
          Row() { LoadingProgress().width(28).height(28).color(Colors.link) }
            .width('100%')
            .padding(Tokens.spaceXl)
            .justifyContent(FlexAlign.Center)
        } else if (this.qrError) {
          Text(trError(this.qrError))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
            .textAlign(TextAlign.Center)
            .width('100%')
          Button(tr('retry'), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: 120, minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .onClick(() => { void this.generatePairCode(); })
            .id('net.pair.qr.retry')
        } else if (this.pairCode) {
          if (pairCodeSecondsLeft(this.pairCode.expiresAtMs, this.nowMs) <= 0) {
            Text(tr('net_pair_qr_expired'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .width('100%')
              .textAlign(TextAlign.Center)
            Button(tr('net_pair_qr_regenerate'), { type: ButtonType.Capsule })
              .constraintSize({ minWidth: 160, minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .onClick(() => { void this.generatePairCode(); })
              .id('net.pair.qr.regenerate')
          } else {
            // Light framed HarmonyOS QRCode surface for reliable optical camera scanning in light & dark themes.
            Column() {
              QRCode(selectConnectDeviceQrPayload(this.pairCode, this.qrTarget))
                .width(208)
                .height(208)
                .color(Color.Black)
                .backgroundColor(Color.White)
                .id('net.pair.qr.code_graphic')
            }
            .padding(Tokens.spaceM)
            .backgroundColor(Color.White)
            .borderRadius(Tokens.radiusCard)

            Text(tr(this.qrTarget === 'app' ? 'net_pair_qr_hint_app' : 'net_pair_qr_hint_web'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .textAlign(TextAlign.Center)
              .width('100%')

            if (this.qrTarget === 'app' && this.pairCode.via.length > 0) {
              Row() {
                PersonaStatusPill({
                  tone: 'working',
                  label: tr('mesh_via_qr_included').replace('{count}', String(this.pairCode.via.length))
                })
              }
              .width('100%')
              .justifyContent(FlexAlign.Center)
              .id('net.pair.qr.via_badge')
            }

            if (isLoopbackHubUrl(this.primaryHubUrl())) {
              Text(tr('net_pair_qr_loopback_warn'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.working)
                .textAlign(TextAlign.Center)
                .width('100%')
            }

            Text(
              tr('net_pair_qr_countdown')
                .replace('{time}', formatPairCodeCountdown(pairCodeSecondsLeft(this.pairCode.expiresAtMs, this.nowMs)))
            )
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .fontFeature(Tokens.tabularNumerals)
              .id('net.pair.qr.countdown')

            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.SpaceBetween,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
            }) {
              Text(tr('net_pair_qr_code_label'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
              Text(this.pairCode.token)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontFamily('monospace')
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .copyOption(CopyOptions.LocalDevice)
                .id('net.pair.qr.token_text')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.codeSurface)
            .borderRadius(Tokens.radiusControl)

            Row({ space: Tokens.spaceS }) {
              Button(tr('net_pair_qr_copy_link'), { type: ButtonType.Capsule })
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.onAction)
                .backgroundColor(Colors.action)
                .onClick(() => this.copyToClipboard(selectConnectDeviceQrPayload(this.pairCode!, this.qrTarget)))
                .id('net.pair.qr.copy_link')

              Button(tr('net_pair_qr_copy_code'), { type: ButtonType.Capsule })
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
                .backgroundColor(Colors.needsWash)
                .onClick(() => this.copyToClipboard(this.pairCode!.token))
                .id('net.pair.qr.copy_code')
            }
            .width('100%')
          }
        }
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
      .alignItems(HorizontalAlign.Center)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('net_pair_title'),
        closeIdentity: 'net.pair.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          this.tabBar()
          if (this.activeTab === 'addresses') this.addressesTab()
          else if (this.activeTab === 'cf_access') this.cfAccessTab()
          else this.connectQrTab()
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('net.pair.sheet')
  }
}
