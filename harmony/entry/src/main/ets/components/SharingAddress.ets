import { url } from '@kit.ArkTS';
import { SHARING_SITE_PATH, isPublicSharingHost, mapShareHttpCode, parseSharingSite, shareSiteError, sharingAddressLabel,
  sharingSiteHeaders } from '../core/AgentSharing';
import type { SharingSite } from '../core/AgentSharing';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Wire } from '../models/Wire';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SharingAddress {
  @Require @Param model: ClientModel;
  @Param initial: SharingSite | undefined = undefined;
  @Param active: boolean = true;
  @Param disabled: boolean = false;
  @Event onSaved: () => void = () => {};
  @Event onSaving: (busy: boolean) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private site?: SharingSite;
  @Local private address: string = '';
  @Local private busy: boolean = false;
  @Local private error: string = '';
  @Local private showManual: boolean = false;
  private currentSite: () => boolean = (): boolean => false;
  private epoch: number = 0;
  private live: boolean = false;

  aboutToAppear(): void { this.live = true; void this.open(); }
  aboutToDisappear(): void { this.live = false; this.epoch++; }
  @Monitor('active', 'model', 'model.profile', 'model.connected', 'model.viewerRole', 'initial')
  contextChanged(): void { if (this.live) void this.open(); }

  private allowed(): boolean {
    return this.live && this.active && this.model.connected && !this.model.demo && this.model.viewerRole === 'full';
  }

  private guard(): () => boolean {
    const model = this.model, epoch = this.epoch, gen = model.connectionGeneration(), scope = model.scope();
    return (): boolean => this.allowed() && this.epoch === epoch && this.model === model && model.owns(gen, scope);
  }

  private async open(): Promise<void> {
    this.epoch++;
    this.site = undefined;
    this.address = '';
    this.showManual = false;
    this.error = '';
    if (this.busy) this.onSaving(false);
    this.busy = false;
    if (!this.allowed()) {
      this.error = this.model.connected ? 'sharing_address_admin' : 'offline';
      return;
    }
    const current = this.guard();
    this.busy = true;
    try {
      const site = this.initial || parseSharingSite(await this.model.repo().call(SHARING_SITE_PATH,
        'GET', {}, '', current, false, undefined, false, undefined, sharingSiteHeaders()));
      if (!current()) return;
      this.currentSite = current;
      this.site = site;
      this.address = site?.source === 'default' ? '' : site?.origin || '';
      if (!site) this.error = 'sharing_need_site_read';
    } catch (_) {
      if (current()) this.error = 'sharing_need_site_read';
    } finally {
      if (current()) this.busy = false;
    }
  }

  private suggestion(): string {
    if (!this.site?.privateNetwork || !this.site.canEdit || this.site.origin || this.model.isUsingViaRoute()) return '';
    const route = this.model.activeRouteUrl().trim();
    // URL parsers can silently reinterpret numeric hosts with leading zeroes.
    const parts = /^https?:\/\/(\[[a-f0-9:.]+\]|[a-z0-9.-]+)(?::\d{1,5})?(?:\/|$)/i.exec(route);
    if (!parts || /[\s\\?#]/.test(route) || !isPublicSharingHost(parts[1])) return '';
    try {
      const endpoint = url.URL.parseURL(route);
      if (endpoint.username || endpoint.password || !isPublicSharingHost(endpoint.hostname) ||
        (endpoint.port && (Number(endpoint.port) < 1 || Number(endpoint.port) > 65535))) return '';
      return endpoint.origin;
    } catch (_) {
      return '';
    }
  }

  private canRestore(): boolean {
    return !!this.site?.canEdit && this.site.source === 'settings' && !!this.site.origin && !!this.site.defaultOrigin;
  }

  private async restore(): Promise<void> {
    if (this.canRestore()) await this.writeOrigin('');
  }

  private async useCurrent(): Promise<void> {
    const origin = this.suggestion();
    if (origin) await this.writeOrigin(origin);
  }

  private async save(): Promise<void> {
    // Clearing a draft never clears the Hub setting. Only the explicit restore action can do that.
    const value = this.address.trim();
    if (value && value !== this.site?.origin) await this.writeOrigin(value);
  }

  private async writeOrigin(value: string): Promise<void> {
    if (this.disabled || this.busy || !this.site?.canEdit || !this.currentSite()) return;
    const current = this.guard();
    this.busy = true;
    this.error = '';
    this.onSaving(true);
    try {
      // A Hub setting, independent of the selected manager. A lost response can be checked with GET.
      const result = await this.model.repo().requestDirect(SHARING_SITE_PATH, 'PUT',
        Wire.payload(['origin'], [value]), undefined, sharingSiteHeaders());
      if (!current()) return;
      const next = parseSharingSite(result);
      if (!next) { this.error = 'sharing_address_failed'; return; }
      this.site = next;
      this.address = next.source === 'default' ? '' : next.origin;
      this.showManual = false;
      toastCenter.success(tr('sharing_address_saved'));
      this.onSaved();
    } catch (error) {
      if (current()) this.error = shareSiteError(mapShareHttpCode(error as Object, false));
    } finally {
      if (current()) { this.busy = false; this.onSaving(false); }
    }
  }

  @Builder addressText(value: () => string, identity: string) {
    Text(value())
      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab)).fontColor(Colors.ink)
      .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
      .copyOption(CopyOptions.LocalDevice).wordBreak(WordBreak.BREAK_ALL).id(identity)
  }

  @Builder hint(key: string, identity: string) {
    Text(tr(key))
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.secondary)
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).id(identity)
  }

  @Builder action(key: string, identity: string, activate: () => void) {
    Button(tr(key)).constraintSize({ minHeight: Tokens.touch })
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .enabled(!this.busy && !this.disabled).onClick(activate).id(identity)
  }

  @Builder manualEntry() {
    Column({ space: Tokens.spaceS }) {
      if (this.site?.origin) {
        this.hint('sharing_address_optional', 'sharing.address.optional')
      }
      TextInput({ text: this.address, placeholder: tr('sharing_address_example') })
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .type(InputType.Normal).maxLength(2048).enabled(!this.busy && !this.disabled)
        .onChange((value: string) => { this.address = value; this.error = ''; })
        .accessibilityText(tr('sharing_address')).id('sharing.address.input')
      Row({ space: Tokens.spaceS }) {
        Text(tr(!this.address.trim() ? 'sharing_address_hint' : this.address.trim() === this.site?.origin ?
          'sharing_address_current' : 'sharing_address_save_hint'))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontSize(Tokens.typeSize('caption',this.env.isCompactSlab)).fontColor(Colors.secondary).layoutWeight(1)
          .id('sharing.address.hint')
        Button(tr(this.busy ? 'share_saving_action' : 'save'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .constraintSize({ minHeight: Tokens.touch })
          .enabled(!this.busy && !this.disabled && !!this.address.trim() && this.address.trim() !== this.site?.origin)
          .onClick(() => { void this.save(); }).id('sharing.address.save')
      }.width('100%')
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      if (!this.initial) {
        Text(tr('sharing_address_intro'))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontSize(Tokens.typeSize('bodyUi',this.env.isCompactSlab)).fontColor(Colors.ink)
      }
      if (this.site?.origin) {
        // Keep these reads in the rendered expressions. A value passed to a builder
        // stays unchanged while the branch survives a save or a restore.
        Text(tr(sharingAddressLabel(this.site)))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.secondary)
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .id('sharing.address.source')
        Text(this.site.origin)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab)).fontColor(Colors.ink)
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .copyOption(CopyOptions.LocalDevice).wordBreak(WordBreak.BREAK_ALL).id('sharing.address.active')
        if (!this.site.ready) {
          this.hint('sharing_need_viewer', 'sharing.address.viewer')
        }
      } else if (!this.initial && this.site?.privateNetwork && this.site.reason !== 'private_network') {
        this.hint('sharing_address_internet', 'sharing.address.internet')
      }
      if (this.site?.canEdit) {
        if (this.canRestore()) {
          this.hint('sharing_address_restore_hint', 'sharing.address.restore_hint')
          this.addressText((): string => this.site?.defaultOrigin || '', 'sharing.address.default')
          this.action('sharing_address_use_hub', 'sharing.address.restore', () => { void this.restore(); })
        }
        if (this.suggestion()) {
          this.addressText((): string => this.suggestion(), 'sharing.address.suggestion')
          this.action('sharing_address_use_current', 'sharing.address.use_current', () => { void this.useCurrent(); })
          if (!this.showManual) {
            this.action('sharing_address_other', 'sharing.address.other', () => { this.showManual = true; this.error = ''; })
          }
        }
        if (!this.suggestion() || this.showManual) {
          this.manualEntry()
        }
      } else if (this.site) {
        this.hint(shareSiteError(this.site.reason || 'needs_admin'), 'sharing.address.locked')
      } else if (this.busy) {
        LoadingProgress().width(Tokens.touch).height(Tokens.touch)
      }
      if (this.error) {
        Text(tr(this.error)).fontSize(Tokens.typeSize('secondary',this.env.isCompactSlab)).fontColor(Colors.danger)
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .id('sharing.address.error')
      }
      if (!this.initial && !this.busy) {
        Button(tr('sharing_check_again')).constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .onClick(() => { void this.open(); }).id('sharing.address.refresh')
      }
    }
    .width('100%').alignItems(HorizontalAlign.Start).id('sharing.address')
  }
}

@ComponentV2
export struct SharingAddressSettings {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  build() {
    Scroll() {
      Column({ space: Tokens.spaceM }) {
        SharingAddress({ model: this.model, active: this.active })
      }.width('100%').padding(Tokens.spaceM)
    }.width('100%').height('100%').align(Alignment.Top).id('settings.sharing_links')
  }
}
