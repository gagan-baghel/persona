import { pasteboard } from '@kit.BasicServicesKit';
import { LengthMetrics } from '@kit.ArkUI';
import { image } from '@kit.ImageKit';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { ScreenWheel, ScreenTwoFingers, screenScrollFactor } from '../core/ScreenWheel';
import { screenScrollPreference } from '../platform/ScreenScrollPreference';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { MotionTokens } from '../core/MotionTokens';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { ScreenPresenter } from '../platform/ScreenPresenter';
import { ScreenKeyboard } from '../platform/ScreenKeyboard';
import { ScreenBiometricAuth } from '../platform/ScreenBiometricAuth';
import { RFBFramebuffer } from '../core/RFBFramebuffer';
import { canConnectVnc } from '../core/MachineDesktop';
import {
  combineModifiers,
  LINUX_SHORTCUT_KEYS,
  MAC_MODIFIER_KEYS,
  MAC_SHORTCUT_KEYS,
  ScreenTrackpad
} from '../core/ScreenTrackpad';
import type {
  ScreenInputMode,
  ScreenModifierKey,
  ScreenShortcutKey
} from '../core/ScreenTrackpad';
import type { PhoneScreenWindow } from '../core/PhoneScreenModel';
import { ClientModel } from '../models/ClientModel';
import { ComputerScreen } from '../models/ComputerScreen';
import { computerScreenPip } from '../models/ComputerScreenPip';
import { ScreenDisplay } from '../models/ScreenDisplays';
import { ScreenPoint, ScreenViewport } from '../models/ScreenViewport';
import { ResourceRow, Wire } from '../models/Wire';
import { Tokens } from '../design/Tokens';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import {
  SCREEN_VIDEO_LOADING_DELAY_MS,
  computeStableInlineHeight,
  loadingDotOpacities
} from '../core/ScreenVideoProtocol';
import { shouldAnimateLoop } from '../core/MotionTokens';

@ComponentV2
export struct ComputerScreenPage {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param active: boolean = true;
  @Param fullscreen: boolean = false;
  @Param autoUnlock: boolean = false;
  @Param fromSession: ResourceRow | undefined = undefined;
  @Event onClose: () => void = (): void => {};
  @Event onMinimizePip: () => void = (): void => {};
  @Event onHandBack: (session: ResourceRow) => void = (_session: ResourceRow): void => {};
  @Event onRotate: (landscape: boolean) => void = (_landscape: boolean): void => {};
  @Event onFullscreen: (shown: boolean) => void = (_shown: boolean): void => {};

  @Local screen: ComputerScreen = new ComputerScreen();
  @Local framePixels: image.PixelMap | undefined = undefined;
  @Local frameRatio: number = 1;
  @Local accountDraft: string = '';
  @Local passwordDraft: string = '';
  @Local frameAreaWidth: number = 0;
  @Local frameAreaHeight: number = 0;
  @Local viewport: ScreenViewport = new ScreenViewport();
  @Local keyboardShown: boolean = false;
  @Local shortcutBarShown: boolean = false;
  @Local clipboardBarShown: boolean = false;
  @Local clipboardBusy: boolean = false;
  @Local inputMode: ScreenInputMode = 'mouse';
  @Local heldModifiers: number[] = [];
  @Local trackpadX: number = 0.5;
  @Local trackpadY: number = 0.5;
  @Local phoneWindowsShown: boolean = false;
  @Local pressed: string = '';
  @Local rememberLogin: boolean = false;
  @Local viewingWidth: number = 0;
  @Local viewingHeight: number = 0;
  @Local toolbarHeight: number = Tokens.touch + Tokens.gap * 2;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loadingOverlayShown: boolean = false;
  @Local private loadingDotIndex: number = 0;
  @Local private lockedInlineHeight: number = 0;

  private mounted: boolean = false;
  private dockedToPip: boolean = false;
  private frameEpoch: number = 0;
  private rendering: boolean = false;
  private needsFrame: boolean = false;
  private presenter: ScreenPresenter = new ScreenPresenter();
  private videoSurfaceController: XComponentController = new XComponentController();
  private loadedSurfaceId: string = '';
  private loadingDelayTimer: number = -1;
  private loadingDotTimer: number = -1;
  private lockedViewingW: number = 0;
  private lockedViewingH: number = 0;
  private sampleStep: number = 0;
  @Local rasterWidth: number = 1;
  @Local rasterHeight: number = 1;
  private viewingGesture: boolean = false;
  private displayedRowKey: string = '';
  private pointerDown: boolean = false;
  private keyboard: ScreenKeyboard | undefined;
  private wheel: ScreenWheel = new ScreenWheel();
  private fingerMotion: ScreenTwoFingers = new ScreenTwoFingers();
  private trackpad: ScreenTrackpad = new ScreenTrackpad();
  private wheelTimer: number = -1;
  private frameTime: number = 0;
  private multiTouch: boolean = false;
  private scrolling: boolean = false;
  private wheelX: number = 0;
  private wheelY: number = 0;
  private previousY: number = 0;
  private previousTime: number = 0;
  private velocity: number = 0;
  private perPoint: number = 1;

  aboutToAppear(): void { this.mounted = true; screenScrollPreference.load(this.getUIContext().getHostContext()); this.updateVisibility(); this.syncLoadingOverlay(); }

  aboutToDisappear(): void {
    this.mounted = false;
    this.stopLoadingOverlay();
    if (!this.dockedToPip) {
      this.deactivate();
    } else {
      this.stopWheel();
      this.closeKeyboard();
      this.clearFrame();
    }
  }

  @Monitor('active') activeChanged(): void { this.updateVisibility(); }

  private updateVisibility(): void {
    if (!this.mounted) return;
    if (this.active) this.open();
    else if (!this.dockedToPip) this.deactivate();
  }

  private isVisible(): boolean { return this.mounted && this.active; }

  private isAgentWaiting(): boolean {
    if (!this.fromSession) return false;
    const data = this.fromSession.data();
    const state = Wire.text(data, 'state') || this.fromSession.state;
    return state === 'needs_you' || state === 'blocked' || state === 'waiting_for_user';
  }

  private deactivate(): void {
    this.displayedRowKey = '';
    this.viewingGesture = false;
    this.stopWheel();
    this.trackpad.reset();
    this.trackpadX = 0.5;
    this.trackpadY = 0.5;
    this.heldModifiers = [];
    this.shortcutBarShown = false;
    this.clipboardBarShown = false;
    this.phoneWindowsShown = false;
    this.inputMode = 'mouse';
    this.pointerDown = false;
    this.lockedInlineHeight = 0;
    this.lockedViewingW = 0;
    this.lockedViewingH = 0;
    this.stopLoadingOverlay();
    this.viewport.reset();
    this.clearFields();
    this.screen.hide();
    this.clearFrame();
  }

  @Monitor('row') rowChanged(): void { if (this.row.key() !== this.displayedRowKey) this.open(); }

  @Monitor('model.profile') profileChanged(): void { this.dismissForOwnerChange(); }

  @Monitor('model.connected') connectionChanged(): void { if (!this.model.connected) this.dismissForOwnerChange(); }

  @Monitor('model.machines') machinesChanged(): void {
    const machine: ResourceRow | undefined = this.model.machines.find((candidate: ResourceRow) => this.sameMachine(candidate));
    if (!machine || !Wire.bool(machine.data(), 'online') || !this.screen.validateOwner()) this.dismissForOwnerChange();
  }

  /** Rows opened from the Computers directory carry their Hub; the owner's own roster may not. */
  private sameMachine(candidate: ResourceRow): boolean {
    if (candidate.key() === this.row.key()) return true;
    if (candidate.group || candidate.kind !== this.row.kind || candidate.id !== this.row.id) return false;
    return (candidate.manager || this.model.profile.manager) === this.row.manager &&
      (!this.row.group || this.row.group === this.model.profile.id);
  }

  @Monitor('screen.frameRevision') frameChanged(): void { this.decodeFrame(); }
  @Monitor('screen.hasFrame') frameAvailabilityChanged(): void {
    if (!this.screen.hasFrame && !this.screen.switchingDisplay && !this.screen.videoShowing) this.clearFrame();
  }

  @Monitor('screen.videoShowing', 'screen.videoLink.width', 'screen.videoLink.height')
  videoDisplayChanged(): void {
    if (this.screen.videoShowing) {
      const aspect = this.screen.displayAspect();
      if (aspect > 0) {
        this.frameRatio = aspect;
        this.viewport.layout(this.frameAreaWidth, this.frameAreaHeight, this.frameRatio);
      }
    }
    this.syncLoadingOverlay();
  }

  @Monitor('screen.phase', 'screen.hasFrame', 'framePixels', 'screen.switchingDisplay', 'env.reduceMotion', 'env.foreground')
  loadingStateChanged(): void {
    if (!this.screen.isLive()) {
      this.lockedInlineHeight = 0;
      this.lockedViewingW = 0;
      this.lockedViewingH = 0;
    }
    this.screen.holdVideo('background', !this.env.foreground);
    this.syncLoadingOverlay();
  }

  private syncLoadingOverlay(): void {
    const waiting = this.isVisible() &&
      ['live', 'authenticating', 'connecting', 'checking'].includes(this.screen.phase) &&
      (!this.screen.hasFrame || (!this.framePixels && !this.screen.videoShowing)) &&
      !(this.screen.switchingDisplay && this.framePixels);
    if (!waiting) {
      this.stopLoadingOverlay();
      return;
    }
    if (!this.loadingOverlayShown && this.loadingDelayTimer === -1) {
      this.loadingDelayTimer = setTimeout((): void => {
        this.loadingDelayTimer = -1;
        if (!this.mounted) return;
        this.loadingOverlayShown = true;
        this.syncLoadingDotLoop();
      }, SCREEN_VIDEO_LOADING_DELAY_MS);
    } else if (this.loadingOverlayShown) {
      this.syncLoadingDotLoop();
    }
  }

  private syncLoadingDotLoop(): void {
    if (!this.loadingOverlayShown || !shouldAnimateLoop(this.isVisible(), this.env.foreground, this.env.reduceMotion)) {
      if (this.loadingDotTimer !== -1) {
        clearInterval(this.loadingDotTimer);
        this.loadingDotTimer = -1;
      }
      return;
    }
    if (this.loadingDotTimer === -1) {
      this.loadingDotTimer = setInterval((): void => {
        if (!this.mounted || !this.loadingOverlayShown || !this.isVisible() ||
          (this.screen.hasFrame && (!!this.framePixels || this.screen.videoShowing))) {
          this.syncLoadingOverlay();
          return;
        }
        this.loadingDotIndex = (this.loadingDotIndex + 1) % 3;
      }, 450);
    }
  }

  private stopLoadingOverlay(): void {
    if (this.loadingDelayTimer !== -1) {
      clearTimeout(this.loadingDelayTimer);
      this.loadingDelayTimer = -1;
    }
    if (this.loadingDotTimer !== -1) {
      clearInterval(this.loadingDotTimer);
      this.loadingDotTimer = -1;
    }
    this.loadingOverlayShown = false;
  }

  @Monitor('screen.phase') phaseChanged(): void {
    if (!this.screen.isLive()) this.clearFrame();
    if (['idle', 'closed', 'failed', 'auth_failed', 'sharing_off'].includes(this.screen.phase)) {
      this.clearFields();
      if (this.fullscreen) this.onFullscreen(false);
    }
    if (this.screen.phase === 'credentials' && !this.accountDraft && !this.screen.isLinuxDesktop) {
      this.accountDraft = this.screen.defaultAccount();
    }
  }

  @Monitor('screen.controlling') controlChanged(): void {
    this.viewport.cancel();
    this.setViewingGesture(false);
    this.stopWheel();
    this.trackpad.cancel();
    if (!this.screen.controlAllowed()) {
      this.closeKeyboard();
      this.shortcutBarShown = false;
      this.heldModifiers = [];
      this.pointerDown = false;
    }
  }

  private open(): void {
    if (!this.isVisible()) return;
    this.dockedToPip = false;
    this.displayedRowKey = this.row.key();
    this.viewingGesture = false;
    this.viewport.reset();
    this.clearFields();
    this.clearFrame();
    this.frameRatio = 1;
    this.stopWheel();
    this.trackpad.reset();
    this.trackpadX = 0.5;
    this.trackpadY = 0.5;
    this.heldModifiers = [];
    this.pointerDown = false;
    this.lockedInlineHeight = 0;
    this.lockedViewingW = 0;
    this.lockedViewingH = 0;
    this.syncLoadingOverlay();
    const resumed = computerScreenPip.takeScreen(this.row.key());
    if (resumed) {
      this.screen = resumed;
      if (this.loadedSurfaceId) this.screen.setVideoSurfaceId(this.loadedSurfaceId);
      this.screen.holdVideo('background', !this.env.foreground);
      this.screen.holdVideo('pip', false);
      if (this.screen.phoneScreenPhase === 'on') this.inputMode = 'phone';
      if (this.screen.isLive() && this.screen.hasFrame) this.decodeFrame();
      if (this.autoUnlock && !this.screen.isLinuxDesktop && this.screen.isLive()) {
        this.screen.unlockWithKeptPassword().catch((): void => {});
      }
      return;
    }
    this.inputMode = 'mouse';
    if (this.loadedSurfaceId) this.screen.setVideoSurfaceId(this.loadedSurfaceId);
    this.screen.holdVideo('background', !this.env.foreground);
    this.screen.open(this.model, this.row, false, this.autoUnlock).catch((): void => {});
  }

  private clearFields(): void {
    this.closeKeyboard();
    this.accountDraft = '';
    this.passwordDraft = '';
    this.rememberLogin = false;
  }

  private clearFrame(): void {
    this.frameEpoch++;
    this.needsFrame = false;
    this.framePixels = undefined;
    this.sampleStep = 0;
    this.presenter.clear();
  }

  private dismissForOwnerChange(): void {
    if (!this.isVisible()) return;
    this.deactivate();
    this.onClose();
  }

  private decodeFrame(): void {
    if (!this.isVisible() || !this.screen.isLive() || !this.screen.hasFrame) { this.clearFrame(); return; }
    this.needsFrame = true;
    if (!this.viewingGesture && !this.rendering) this.renderFrames();
  }

  private async renderFrames(): Promise<void> {
    this.rendering = true;
    try {
      while (this.needsFrame && !this.viewingGesture && this.isVisible() && this.screen.hasFrame) {
        this.needsFrame = false;
        const source = this.screen.presentationSource();
        if (!source) return;
        const epoch = this.frameEpoch, attempt = this.screen.connectionRevision();
        try {
          const step = this.previewStep(source);
          const next = await this.presenter.update(source, step);
          if (!next || epoch !== this.frameEpoch || !this.isVisible() || !this.screen.hasFrame || !this.screen.isLive()) continue;
          this.sampleStep = step;
          this.rasterWidth = Math.ceil(source.storedWidth / step); this.rasterHeight = Math.ceil(source.storedHeight / step);
          this.frameRatio = this.screen.displayAspect();
          if (this.lockedInlineHeight <= 0 && this.viewingWidth > 0 && this.viewingHeight > 0) {
            this.lockedInlineHeight = computeStableInlineHeight(0, this.viewingWidth, this.viewingHeight, this.toolbarHeight, Tokens.page, this.frameRatio, false);
            this.lockedViewingW = this.viewingWidth;
            this.lockedViewingH = this.viewingHeight;
          }
          this.viewport.layout(this.frameAreaWidth, this.frameAreaHeight, this.frameRatio);
          this.framePixels = next;
        } catch (_) {
          if (epoch === this.frameEpoch && !this.framePixels) this.screen.presentationFailed(attempt);
        }
      }
    } finally { this.rendering = false; }
  }

  private previewStep(source: RFBFramebuffer): number {
    const fit = Math.min(this.frameAreaWidth, this.frameAreaHeight * source.view.width / source.view.height);
    return fit > 0 && source.storedWidth >= 2 * this.getUIContext().vp2px(fit) * this.viewport.zoom ? 2 : 1;
  }

  private updateDetail(): void {
    if (this.viewingGesture || !this.framePixels) return;
    const source = this.screen.presentationSource();
    if (source && this.previewStep(source) !== this.sampleStep) this.decodeFrame();
  }

  private fitPicture(): void {
    this.viewport.reset();
    this.updateDetail();
  }

  private pixelAligned(value: number): number {
    const ctx = this.getUIContext();
    return ctx.px2vp(Math.round(ctx.vp2px(value)));
  }

  private showToast(message: string): void {
    try {
      this.getUIContext().getPromptAction().showToast({ message });
    } catch (_) { /* ignore when headless */ }
  }

  private confirmControl(): void {
    if (!this.isVisible() || !this.screen.isLive() || this.screen.controlAllowed()) return;
    const attempt = this.screen.connectionRevision(), rowKey = this.row.key();
    const target: string = this.row.title || this.row.id;
    this.getUIContext().showAlertDialog({
      title: tr('computer_screen_control_confirm_title'),
      message: tr('computer_screen_control_confirm_message') + '\n' + target,
      primaryButton: { value: tr('cancel'), action: (): void => {} },
      secondaryButton: { value: tr('computer_screen_allow_control'), action: (): void => { if (this.isVisible() && this.row.key() === rowKey && this.screen.connectionRevision() === attempt) this.screen.grantControl(); } }
    });
  }

  private submitCredentials(): void {
    if (this.screen.submitCredentials(this.accountDraft, this.passwordDraft, this.rememberLogin)) this.clearFields();
  }

  private toggleModifier(keysym: number): void {
    Haptics.selection();
    if (this.heldModifiers.includes(keysym)) {
      this.heldModifiers = this.heldModifiers.filter((k: number) => k !== keysym);
    } else {
      this.heldModifiers = this.heldModifiers.concat([keysym]);
    }
  }

  private sendShortcut(item: ScreenShortcutKey): void {
    Haptics.tap();
    const mods = combineModifiers(item.modifiers, this.heldModifiers);
    if (mods.length > 0) {
      this.screen.pressWithModifiers(item.keysym, mods);
    } else {
      this.screen.pressKey(item.keysym);
    }
  }

  private toggleKeyboard(): void {
    if (this.keyboardShown) { this.closeKeyboard(); return; }
    if (!this.isVisible() || !this.screen.controlAllowed()) return;
    this.screen.releasePointer(); this.pointerDown = false;
    this.screen.keyboardInputFailed = false;
    this.keyboardShown = true;
    this.shortcutBarShown = true;
    const keyboard = new ScreenKeyboard(
      (text: string): void => { this.screen.sendText(text, this.heldModifiers.slice()); },
      (key: number, count: number): void => {
        if (this.heldModifiers.length > 0) this.screen.pressWithModifiers(key, this.heldModifiers.slice());
        else this.screen.pressKey(key, count);
      },
      (): void => this.closeKeyboard());
    this.keyboard = keyboard;
    keyboard.open().catch((): void => {
      if (this.keyboard !== keyboard) return;
      this.closeKeyboard();
      this.showToast(tr('computer_screen_keyboard_unavailable'));
    });
  }

  private closeKeyboard(): void {
    this.keyboard?.close();
    this.keyboard = undefined;
    this.keyboardShown = false;
  }

  private async switchInputMode(mode: ScreenInputMode): Promise<void> {
    if (mode === this.inputMode) return;
    Haptics.selection();
    if (this.inputMode === 'phone' && mode !== 'phone') {
      await this.screen.stopPhoneScreen();
      this.phoneWindowsShown = false;
    }
    this.inputMode = mode;
    if (mode === 'trackpad') {
      const evt = this.trackpad.centerPointer();
      this.trackpadX = evt.x;
      this.trackpadY = evt.y;
      if (this.screen.controlAllowed()) this.screen.pointerAt(evt.x, evt.y, 0);
    } else if (mode === 'phone') {
      const w = this.frameAreaWidth > 0 ? this.frameAreaWidth : 390;
      const h = this.frameAreaHeight > 0 ? this.frameAreaHeight : 640;
      const ok = await this.screen.startPhoneScreen(w, h);
      if (ok && !this.screen.phoneScreenPlaced) {
        await this.openPhoneScreenWindows();
      }
    }
  }

  private async openPhoneScreenWindows(): Promise<void> {
    this.phoneWindowsShown = true;
    await this.screen.loadPhoneScreenWindows();
  }

  private async pickPhoneScreenWindow(win: PhoneScreenWindow): Promise<void> {
    Haptics.tap();
    const ok = await this.screen.placePhoneScreenWindow(win);
    if (ok) {
      this.phoneWindowsShown = false;
      this.showToast(tr('phone_screen_placed').replace('{name}', win.title || win.app));
    }
  }

  private centerTrackpadPointer(): void {
    Haptics.tap();
    const evt = this.trackpad.centerPointer();
    this.trackpadX = evt.x;
    this.trackpadY = evt.y;
    if (this.screen.controlAllowed()) this.screen.centerPointer();
  }

  private async readPhoneClipboardText(): Promise<string> {
    try {
      const data = await pasteboard.getSystemPasteboard().getData();
      return data ? (data.getPrimaryText() || '') : '';
    } catch (_) {
      return '';
    }
  }

  private async pasteOrSendClipboard(andPaste: boolean): Promise<void> {
    if (this.clipboardBusy) return;
    this.clipboardBusy = true;
    try {
      const text = await this.readPhoneClipboardText();
      if (!text) {
        this.showToast(tr('screen_clipboard_phone_empty'));
        return;
      }
      const ok = await this.screen.writeRemoteClipboard(text, andPaste);
      const name = this.row.title || this.row.id;
      if (ok) {
        this.showToast(tr(andPaste ? 'screen_clipboard_pasted' : 'screen_clipboard_sent').replace('{name}', name));
      } else {
        this.showToast(tr('screen_clipboard_send_failed').replace('{name}', name));
      }
    } finally {
      this.clipboardBusy = false;
    }
  }

  private async copyFromRemoteClipboard(): Promise<void> {
    if (this.clipboardBusy) return;
    this.clipboardBusy = true;
    try {
      const text = await this.screen.readRemoteClipboard();
      const name = this.row.title || this.row.id;
      if (!text) {
        this.showToast(tr('screen_clipboard_remote_empty').replace('{name}', name));
        return;
      }
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text)
      );
      this.showToast(tr('screen_clipboard_copied').replace('{name}', name));
    } catch (_) {
      this.showToast(tr('screen_clipboard_copy_failed'));
    } finally {
      this.clipboardBusy = false;
    }
  }

  private async handleLockComputer(): Promise<void> {
    Haptics.tap();
    const ok = await this.screen.lockComputer();
    this.showToast(tr(ok ? 'screen_lock_done' : 'screen_lock_failed'));
  }

  private async handleBiometricUnlock(): Promise<void> {
    Haptics.tap();
    const name = this.row.title || this.row.id;
    const auth = await ScreenBiometricAuth.authenticate(tr('screen_unlock_auth_title').replace('{name}', name));
    if (!auth.authenticated) {
      if (auth.reason !== 'canceled') {
        this.showToast(tr('screen_unlock_auth_failed'));
      }
      return;
    }
    const ok = await this.screen.unlockWithKeptPassword();
    this.showToast(tr(ok ? 'screen_unlock_sent' : 'screen_unlock_no_password'));
  }

  private minimizeToPip(): void {
    if (!this.screen.isLive()) return;
    Haptics.tap();
    this.closeKeyboard();
    if (this.fullscreen) this.onFullscreen(false);
    this.dockedToPip = true;
    this.screen.holdVideo('pip', true);
    this.clearFrame();
    computerScreenPip.dock(this.model, this.row, this.screen, undefined, this.fromSession);
    this.onMinimizePip();
  }

  private handBackAgent(): void {
    if (!this.fromSession) return;
    Haptics.tap();
    const target = this.fromSession;
    this.deactivate();
    this.onHandBack(target);
  }

  private focusCredential(field: string): void {
    if (!this.isVisible() || !this.screen.credentialsRequested) return;
    try { this.getUIContext().getFocusController().requestFocus('screen.login.' + field); }
    catch (_) { /* The destination may already be leaving the focus tree. */ }
  }

  private displayLabel(display: ScreenDisplay, index: number): string {
    return display.main ? tr('computer_screen_main_display') : tr('computer_screen_display') + ' ' + String(index + 1);
  }

  private displayOptions(): SelectOption[] {
    return this.screen.displays.map((display: ScreenDisplay, index: number): SelectOption => ({ value: this.displayLabel(display, index) }));
  }

  private selectedDisplayIndex(): number {
    return Math.max(0, this.screen.displays.findIndex((d: ScreenDisplay) => d.key === this.screen.selectedDisplay));
  }

  private switchDisplay(index: number): void {
    if (this.screen.displays[index]?.key === this.screen.selectedDisplay) return;
    this.pointerDown = false;
    this.viewport.reset();
    // Retain dimmed last frame snapshot until the new display frame lands (#14517).
    this.screen.selectDisplay(index);
    this.setViewingGesture(false);
  }

  private setViewingGesture(active: boolean): void {
    if (this.viewingGesture === active) return;
    this.viewingGesture = active;
    this.screen.setViewingGesture(active);
    if (!active) {
      if (this.needsFrame && !this.rendering) this.renderFrames();
      else this.updateDetail();
    }
  }

  private stopWheel(): void {
    if (this.wheelTimer !== -1) clearTimeout(this.wheelTimer);
    this.wheelTimer = -1; this.wheel.stop(); this.multiTouch = false; this.scrolling = false;
  }

  private paceWheel(): void {
    if (this.wheelTimer !== -1 || !this.wheel.busy) return;
    const attempt = this.screen.connectionRevision();
    this.frameTime = Date.now();
    const frame = (): void => {
      this.wheelTimer = -1;
      if (!this.isVisible() || !this.screen.controlAllowed() || attempt !== this.screen.connectionRevision()) { this.stopWheel(); return; }
      const now = Date.now(), dt = Math.min(.1, Math.max(0, (now - this.frameTime) / 1000));
      this.frameTime = now;
      const amount = this.wheel.frame(dt);
      if (amount && !this.screen.scrollFromView(this.wheelX, this.wheelY, this.frameAreaWidth, this.frameAreaHeight, amount)) { this.stopWheel(); return; }
      if (this.wheel.busy) this.wheelTimer = setTimeout(frame, 16);
    };
    this.wheelTimer = setTimeout(frame, 16);
  }

  private scrollWithTwoFingers(kind: string, fingers: ScreenPoint[]): boolean {
    if (fingers.length < 2) {
      if (kind === 'down') this.stopWheel();
      if (this.multiTouch) {
        if (this.scrolling && Date.now() - this.previousTime < 100) this.wheel.release(this.velocity, this.perPoint);
        this.multiTouch = false; this.scrolling = false; this.paceWheel();
      }
      return false;
    }
    const a = fingers[0], b = fingers[1], x = (a.x + b.x) / 2, y = (a.y + b.y) / 2, spread = Math.hypot(a.x - b.x, a.y - b.y), now = Date.now();
    if (!this.multiTouch) {
      this.stopWheel(); this.multiTouch = true;
      this.fingerMotion.begin(x, y, spread); this.wheel.begin(); this.previousY = y; this.previousTime = now; this.velocity = 0;
      this.perPoint = this.screen.scrollPointsInView(this.frameAreaWidth, this.frameAreaHeight) * screenScrollFactor(screenScrollPreference.choice);
      return false;
    }
    if (!this.screen.controlAllowed()) return false;
    const meaning = this.fingerMotion.moved(x, y, spread);
    if (meaning === 'pinch') return false;
    if (meaning !== 'scroll') return true;
    this.scrolling = true;
    const dy = y - this.previousY, dt = Math.max(.001, (now - this.previousTime) / 1000);
    this.velocity = dy / dt; this.wheelX = x; this.wheelY = y;
    this.wheel.move(dy, this.velocity, this.perPoint); this.previousY = y; this.previousTime = now; this.paceWheel();
    return true;
  }

  private touchFrame(event: TouchEvent): void {
    if (event.type === TouchType.Cancel) {
      if (this.pointerDown) this.screen.releasePointer();
      this.pointerDown = false;
      this.stopWheel();
      this.trackpad?.cancel();
      this.viewport.cancel();
      this.setViewingGesture(false);
      return;
    }
    if (!((this.screen.hasFrame && this.framePixels) || this.screen.videoShowing) || !event.changedTouches.length) return;
    const touch = event.changedTouches[0];
    const kind = event.type === TouchType.Down ? 'down' : event.type === TouchType.Up ? 'up' : event.type === TouchType.Move ? 'move' : 'cancel';
    const fingers: ScreenPoint[] = [];
    for (const finger of event.touches) {
      if (kind === 'up' && (finger.type === TouchType.Up || event.changedTouches.some((ended: TouchObject) => ended.id === finger.id))) continue;
      fingers.push(new ScreenPoint(finger.x, finger.y));
      if (fingers.length === 2) break;
    }
    if (this.inputMode === 'trackpad' && this.screen.controlAllowed()) {
      if (this.multiTouch || fingers.length >= 2) {
        const wasScrolling = this.scrolling;
        const scrollHandled = this.scrollWithTwoFingers(kind, fingers);
        if (this.scrolling || wasScrolling) {
          this.trackpad?.cancel();
          this.setViewingGesture(false);
          return;
        }
        if (scrollHandled) {
          this.setViewingGesture(false);
          return;
        }
      }
      const events = this.trackpad.touch(kind, touch.x, touch.y, fingers.length, this.frameAreaWidth, this.frameAreaHeight);
      this.trackpadX = this.trackpad.pointerX;
      this.trackpadY = this.trackpad.pointerY;
      for (const evt of events) {
        this.pointerDown = this.screen.pointerAt(evt.x, evt.y, evt.buttons) && evt.buttons !== 0;
      }
      return;
    }
    if (this.scrollWithTwoFingers(kind, fingers)) { this.setViewingGesture(false); return; }
    this.viewport.touch(kind, new ScreenPoint(touch.x, touch.y), fingers, this.screen.controlAllowed(),
      (x: number, y: number, buttons: number): void => { this.pointerDown = this.screen.pointerAt(x, y, buttons) && buttons !== 0; },
      (): void => { if (this.pointerDown) this.screen.releasePointer(); this.pointerDown = false; });
    this.viewport.publish();
    this.setViewingGesture(this.viewport.movingPicture());
  }

  @Builder machineHeading(signIn: boolean) {
    Row({ space: Tokens.inset }) {
      Stack() {
        SymbolGlyph(Symbols.machine).fontSize(Tokens.symbolFont).fontColor([Colors.ink])
      }.width(Tokens.avatar).height(Tokens.avatar).borderRadius(Tokens.inset).backgroundColor(Colors.control)
        .accessibilityLevel('no')
      Column({ space: Tokens.fine }) {
        Text(this.row.title || this.row.id).id('screen.machine.title')
          .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('pageTitle'))
          .maxFontScale(Tokens.typeMaxScale('pageTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(tr(signIn
          ? (this.screen.isLinuxDesktop ? 'screen_vnc_sign_in_title' : 'computer_screen_mac_sign_in')
          : (this.screen.controlAllowed() ? 'computer_screen_controlling' : 'computer_screen_read_only')))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      if (!signIn && this.screen.isLive()) {
        Button({ type: ButtonType.Circle, stateEffect: true }) {
          SymbolGlyph($r('sys.symbol.arrow_down_right_and_arrow_up_left'))
            .fontSize(Tokens.symbolFont)
            .fontColor([Colors.ink])
        }
        .width(Tokens.touch).height(Tokens.touch).padding(0)
        .backgroundColor(Colors.control)
        .accessibilityText(tr('screen_pip_minimize'))
        .bindTips(tr('screen_pip_minimize'))
        .id('screen.pip.enter')
        .onClick((): void => this.minimizeToPip())
      }
      if (!signIn && this.screen.loginRemembered) {
        Button(tr('computer_screen_forget_login'), { type: ButtonType.Capsule }).id('screen.login.forget')
          .constraintSize({ minHeight: Tokens.touch }).padding({ left: Tokens.gap, right: Tokens.gap })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .backgroundColor(Color.Transparent).fontColor(Colors.link)
          .onClick((): void => { Haptics.tap(); this.screen.forgetLogin(); })
      }
    }.width('100%').id('screen.machine.heading')
  }

  @Builder credentialForm() {
    Scroll() {
      Column({ space: Tokens.section }) {
        this.machineHeading(true)
        if (this.screen.isLinuxDesktop) {
          Text(tr('screen_vnc_sign_in_hint').replace('{name}', this.row.title || this.row.id))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
            .id('screen.login.vnc_hint')
        }
        Column({ space: Tokens.inset }) {
          Column() {
            Column({ space: Tokens.fine }) {
              Text(tr(this.screen.isLinuxDesktop ? 'screen_vnc_account_optional' : 'computer_screen_account'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
              TextInput({
                text: this.accountDraft,
                placeholder: tr(this.screen.isLinuxDesktop ? 'screen_vnc_account_optional_hint' : 'computer_screen_account_hint')
              })
                .id('screen.login.account').accessibilityText(tr('computer_screen_account')).maxLength(256)
                .enterKeyType(EnterKeyType.Next).enableKeyboardOnFocus(true)
                .onAppear((): void => this.focusCredential(this.screen.isLinuxDesktop ? 'password' : 'account'))
                .onSubmit((_key: EnterKeyType, event: SubmitEvent): void => {
                  event.keepEditableState();
                  this.focusCredential('password');
                })
                .onChange((value: string) => this.accountDraft = value).constraintSize({ minHeight: Tokens.touch })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
                .placeholderColor(Colors.secondary)
                .fontColor(Colors.ink).backgroundColor(Color.Transparent).padding(0)
            }.width('100%').alignItems(HorizontalAlign.Start)
            Divider().color(Colors.divider).margin({ top: Tokens.fine, bottom: Tokens.inset })
            Column({ space: Tokens.fine }) {
              Text(tr('computer_screen_password'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
              TextInput({ text: this.passwordDraft, placeholder: tr('computer_screen_password_hint') })
                .id('screen.login.password').accessibilityText(tr('computer_screen_password')).type(InputType.Password)
                .showPasswordIcon(true).maxLength(256).enterKeyType(EnterKeyType.Done).onSubmit((): void => this.submitCredentials())
                .onChange((value: string) => this.passwordDraft = value).constraintSize({ minHeight: Tokens.touch })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
                .placeholderColor(Colors.secondary)
                .fontColor(Colors.ink).backgroundColor(Color.Transparent).padding(0)
            }.width('100%').alignItems(HorizontalAlign.Start)
          }.padding({ top: Tokens.inset, bottom: Tokens.fine, left: Tokens.page, right: Tokens.page })
            .width('100%').backgroundColor(Colors.surface).borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
          Row({ space: Tokens.inset }) {
            Column({ space: Tokens.fine }) {
              Text(tr('computer_screen_remember'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
              Text(tr('computer_screen_remember_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
            }.alignItems(HorizontalAlign.Start).layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.rememberLogin }).id('screen.login.remember')
              .accessibilityText(tr('computer_screen_remember')).onChange((checked: boolean): void => { Haptics.selection(); this.rememberLogin = checked; })
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
          if (this.screen.loginNotice) this.loginNotice()
          Button(tr('computer_screen_connect'), { type: ButtonType.Capsule }).attributeModifier(ButtonStyles.primary)
            .width('100%').id('screen.login.submit')
            .enabled(canConnectVnc(this.accountDraft, this.passwordDraft, this.screen.isLinuxDesktop))
            .onClick(() => { Haptics.tap(); this.submitCredentials(); })
        }.width('100%')
      }.constraintSize({ maxWidth: Tokens.readingMax }).width('100%').alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.page, bottom: Tokens.page })
    }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Auto)
  }

  @Builder loginNotice() {
    Text(tr(this.screen.loginNotice)).id('screen.login.notice')
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
      .fontColor(Colors.secondary).width('100%')
  }

  private inlineFrameHeight(): number {
    const aspect = (this.framePixels || this.screen.videoShowing) ? this.frameRatio : this.screen.displayAspect() || 1.6;
    return computeStableInlineHeight(
      this.lockedInlineHeight,
      this.viewingWidth,
      this.viewingHeight,
      this.toolbarHeight,
      Tokens.page,
      aspect,
      this.screen.switchingDisplay
    );
  }

  @Builder videoFallbackBanner() {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph($r('sys.symbol.info_circle'))
        .fontSize('16vp')
        .fontColor([Colors.working])
        .flexShrink(0)
      Text(tr(this.screen.videoFallbackMessageKey || 'screen_video_fallback_lost'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink)
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .layoutWeight(1)
      Button(tr('screen_video_retry'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlCompact })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .id('screen.video.retry')
        .onClick((): void => { Haptics.tap(); void this.screen.retryVideoMode(); })
      Button(tr('screen_video_stop'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlCompact })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.control)
        .id('screen.video.stop')
        .onClick((): void => { Haptics.tap(); this.screen.stopVideoMode(); })
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.workingWash)
    .borderRadius(Tokens.radiusControl)
    .id('screen.video.fallback')
  }

  @Builder handbackBanner() {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph($r('sys.symbol.hand_point_up_tap')).fontSize('18vp').fontColor([Colors.working]).flexShrink(0)
      Column({ space: 2 }) {
        Text(tr('screen_handback_title'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(this.fromSession?.title || tr('screen_handback_hint'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      Button(tr('screen_handback_done'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.touch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .id('screen.handback.done')
        .onClick((): void => this.handBackAgent())
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(Colors.workingWash)
    .borderRadius(Tokens.radiusCard)
    .id('screen.handback.banner')
  }

  @Builder modifierButton(mod: ScreenModifierKey) {
    Button(mod.label, { type: ButtonType.Normal, stateEffect: true })
      .constraintSize({ minWidth: Tokens.touch, minHeight: Tokens.controlCompact })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
      .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
      .borderRadius(Tokens.radiusControl)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontWeight(FontWeight.Bold)
      .fontColor(this.heldModifiers.includes(mod.keysym) ? Colors.onAction : Colors.ink)
      .backgroundColor(this.heldModifiers.includes(mod.keysym) ? Colors.action : Colors.control)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: this.heldModifiers.includes(mod.keysym) ? Colors.action : PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusControl
      })
      .focusOnTouch(false)
      .id('screen.mod.' + mod.id)
      .accessibilityText(tr(mod.labelKey))
      .accessibilitySelected(this.heldModifiers.includes(mod.keysym))
      .onClick((): void => this.toggleModifier(mod.keysym))
  }

  @Builder shortcutButton(item: ScreenShortcutKey) {
    Button(item.label, { type: ButtonType.Normal, stateEffect: true })
      .constraintSize({ minWidth: Tokens.touch, minHeight: Tokens.controlCompact })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
      .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
      .borderRadius(Tokens.radiusControl)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontFamily('monospace')
      .fontWeight(FontWeight.Medium)
      .fontColor(Colors.ink)
      .backgroundColor(Colors.surface)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusControl })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .focusOnTouch(false)
      .id('screen.key.' + item.id)
      .accessibilityText(tr(item.labelKey))
      .bindTips(tr(item.labelKey))
      .onClick((): void => this.sendShortcut(item))
  }

  @Builder keyboardTools() {
    Column({ space: Tokens.fine }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('computer_screen_shortcut_keys'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .layoutWeight(1)
        if (this.heldModifiers.length > 0) {
          Button(tr('screen_mod_clear'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .constraintSize({ minHeight: Tokens.controlCompact })
            .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link)
            .id('screen.mod.clear')
            .onClick((): void => { Haptics.selection(); this.heldModifiers = []; })
        }
      }.width('100%')
      Scroll() {
        Row({ space: Tokens.fine }) {
          ForEach(MAC_MODIFIER_KEYS.slice(), (mod: ScreenModifierKey) => {
            this.modifierButton(mod)
          }, (mod: ScreenModifierKey) => mod.id + ':' + String(this.heldModifiers.includes(mod.keysym)))
          Divider().vertical(true).height(24).color(Colors.divider).margin({ left: 2, right: 2 })
          ForEach(
            (this.screen.isLinuxDesktop ? LINUX_SHORTCUT_KEYS : MAC_SHORTCUT_KEYS).slice(),
            (item: ScreenShortcutKey) => { this.shortcutButton(item) },
            (item: ScreenShortcutKey) => item.id + ':' + item.label
          )
        }
      }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).align(Alignment.Start).width('100%')
      if (this.screen.keyboardInputFailed) {
        Text(tr('computer_screen_input_failed')).id('screen.keyboard.error')
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.danger)
      }
    }.alignItems(HorizontalAlign.Start).padding({ left: Tokens.inset, right: Tokens.inset, top: Tokens.fine, bottom: Tokens.fine })
      .width('100%').id('screen.keyboard.editor')
  }

  @Builder clipboardTools() {
    Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
      Button(tr('screen_clipboard_paste_from_phone'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.touch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .enabled(!this.clipboardBusy)
        .id('screen.clipboard.paste')
        .onClick((): void => { Haptics.tap(); void this.pasteOrSendClipboard(true); })
      Button(tr(this.screen.isLinuxDesktop ? 'screen_clipboard_copy_to_computer' : 'screen_clipboard_copy_to_mac'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.touch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.control)
        .enabled(!this.clipboardBusy)
        .id('screen.clipboard.send')
        .onClick((): void => { Haptics.tap(); void this.pasteOrSendClipboard(false); })
      Button(tr(this.screen.isLinuxDesktop ? 'screen_clipboard_copy_from_computer' : 'screen_clipboard_copy_from_mac'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.touch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.control)
        .enabled(!this.clipboardBusy)
        .id('screen.clipboard.get')
        .onClick((): void => { Haptics.tap(); void this.copyFromRemoteClipboard(); })
    }
    .width('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .id('screen.clipboard.bar')
  }

  @Builder modeChip(mode: ScreenInputMode, labelKey: string, id: string) {
    Button(tr(labelKey), { type: ButtonType.Capsule })
      .constraintSize({ minHeight: Tokens.controlCompact })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
      .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontWeight(this.inputMode === mode ? FontWeight.Bold : FontWeight.Medium)
      .fontColor(this.inputMode === mode ? Colors.link : Colors.secondary)
      .backgroundColor(this.inputMode === mode ? Colors.needsWash : Colors.control)
      .id(id)
      .accessibilitySelected(this.inputMode === mode)
      .onClick((): void => { void this.switchInputMode(mode); })
  }

  @Builder phoneWindowsSheet() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('phone_screen_windows_title'),
        subtitle: this.row.title || this.row.id,
        closeIdentity: 'screen.phone.windows.close',
        trailingLabel: tr('refresh'),
        trailingIdentity: 'screen.phone.windows.refresh',
        showDivider: true,
        onClose: (): void => { this.phoneWindowsShown = false; },
        onTrailing: (): void => { void this.screen.loadPhoneScreenWindows(); }
      })
      if (this.screen.phoneScreenErrorKey) {
        Text(tr(this.screen.phoneScreenErrorKey))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS })
      }
      if (this.screen.phoneScreenLoadingWindows && this.screen.phoneScreenWindows.length === 0) {
        Column() {
          LoadingProgress().width(32).height(32).color(Colors.link)
        }.width('100%').layoutWeight(1).justifyContent(FlexAlign.Center).alignItems(HorizontalAlign.Center)
      } else if (this.screen.phoneScreenWindows.length === 0) {
        Column({ space: Tokens.spaceS }) {
          Text(tr('phone_screen_windows_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }.width('100%').layoutWeight(1).justifyContent(FlexAlign.Center).alignItems(HorizontalAlign.Center).padding(Tokens.spaceXl)
      } else {
        List({ space: Tokens.spaceXs }) {
          ForEach(this.screen.phoneScreenWindows, (win: PhoneScreenWindow) => {
            ListItem() {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceS }) {
                  Column({ space: 2 }) {
                    Row({ space: Tokens.spaceXs }) {
                      Text(win.app || tr('unknown'))
                        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      if (win.minimized) {
                        Text(tr('phone_screen_window_minimized'))
                          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('badge'))
                          .maxFontScale(Tokens.typeMaxScale('badge'))
                          .fontColor(Colors.secondary)
                          .padding({ left: 6, right: 6, top: 2, bottom: 2 })
                          .backgroundColor(Colors.control)
                          .borderRadius(Tokens.radiusBadge)
                      }
                    }
                    if (win.title) {
                      Text(win.title)
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                        .maxLines(2)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                    }
                  }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                  if (this.screen.phoneScreenPlacingId === win.id) {
                    LoadingProgress().width(20).height(20).color(Colors.link)
                  } else if (win.placed || this.screen.phoneScreenPlaced?.id === win.id) {
                    SymbolGlyph(Symbols.check).fontSize('18vp').fontColor([Colors.positive])
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
              }
              .width('100%').padding(0)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .enabled(this.screen.phoneScreenPlacingId === '')
              .id('screen.phone.window.' + win.id)
              .onClick((): void => { void this.pickPhoneScreenWindow(win); })
            }
          }, (win: PhoneScreenWindow) => win.id + ':' + win.title + ':' + String(win.minimized) + ':' + String(win.placed) + ':' + String(this.screen.phoneScreenPlaced?.id === win.id) + ':' + this.screen.phoneScreenPlacingId)
        }
        .width('100%').layoutWeight(1)
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
      }
    }
    .width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }

  private feedback(key: string, event: TouchEvent): void {
    if (event.type === TouchType.Down) this.pressed = key;
    if (event.type === TouchType.Up || event.type === TouchType.Cancel) this.pressed = '';
  }

  private setFullscreen(shown: boolean): void {
    this.viewport.cancel();
    this.setViewingGesture(false);
    if (this.pointerDown) this.screen.releasePointer();
    this.pointerDown = false;
    this.closeKeyboard();
    this.onFullscreen(shown);
  }

  @Builder utilityButton(key: string, label: string, symbol: Resource, action: () => void) {
    Button({ type: ButtonType.Circle, stateEffect: true }) {
      SymbolGlyph(symbol).fontSize(Tokens.symbolFont).fontColor([this.fullscreen ? Color.White : Colors.ink])
    }.width(Tokens.touch).height(Tokens.touch).padding(0)
      .backgroundColor(this.fullscreen ? Colors.viewerControl : Colors.control)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.fullscreen ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark), radius: Tokens.touch / 2 })
      .scale({ x: this.pressed === key ? MotionTokens.pressScale : 1, y: this.pressed === key ? MotionTokens.pressScale : 1 })
      .animation(Motion.release(this.env.reduceMotion))
      .id(key).accessibilityText(label).bindTips(label).onNeedSoftkeyboard((): boolean => key === 'screen.keyboard')
      .onTouch((e: TouchEvent) => this.feedback(key, e)).onClick(() => { Haptics.tap(); action(); })
  }

  @Builder controlButton() {
    Button({ type: ButtonType.Capsule, stateEffect: true }) {
      Row({ space: Tokens.fine }) {
        SymbolGlyph(this.screen.controlAllowed() ? $r('sys.symbol.square_fill') : $r('sys.symbol.hand_point_up_tap'))
          .fontSize('16vp').fontColor([this.screen.controlAllowed() ? Colors.danger : Colors.onAction])
        Stack() {
          Text(tr('computer_screen_control_short'))
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.onAction)
            .visibility(this.screen.controlAllowed() ? Visibility.Hidden : Visibility.Visible)
          Text(tr('computer_screen_stop_short'))
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.danger)
            .visibility(this.screen.controlAllowed() ? Visibility.Visible : Visibility.Hidden)
        }
      }
    }.constraintSize({ minHeight: Tokens.touch }).padding({ left: Tokens.inset, right: Tokens.inset })
      .backgroundColor(this.screen.controlAllowed() ? Colors.dangerWash : Colors.action)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.screen.controlAllowed() ? Colors.danger : Color.Transparent, radius: Tokens.radiusCapsule })
      .scale({ x: this.pressed === 'control' ? MotionTokens.pressScale : 1, y: this.pressed === 'control' ? MotionTokens.pressScale : 1 })
      .animation(Motion.release(this.env.reduceMotion))
      .id(this.screen.controlAllowed() ? 'screen.control.stop' : 'screen.control.start')
      .accessibilityText(tr(this.screen.controlAllowed() ? 'computer_screen_release_control' : 'computer_screen_control'))
      .onTouch((e: TouchEvent) => this.feedback('control', e))
      .onClick((): void => { Haptics.tap(); if (this.screen.controlAllowed()) this.screen.releaseControl(); else this.confirmControl(); })
  }

  @Builder screenToolbar() {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.gap }) {
        if (this.screen.displays.length > 1 && this.inputMode !== 'phone') {
          Select(this.displayOptions()).attributeModifier(SelectStyles.inline).layoutWeight(1)
            .selected(this.selectedDisplayIndex()).value(this.displayLabel(this.screen.displays[this.selectedDisplayIndex()], this.selectedDisplayIndex()))
            .id('screen.displays').onSelect((index: number) => { Haptics.selection(); this.switchDisplay(index); })
        } else {
          Text(this.inputMode === 'phone'
            ? (this.screen.phoneScreenPlaced?.title || this.screen.phoneScreenPlaced?.app || tr('screen_mode_phone'))
            : tr('computer_screen_main_display'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
        }
        this.utilityButton('screen.clipboard.toggle', tr('screen_clipboard_title'), $r('sys.symbol.doc_text_on_doc_text'),
          (): void => { this.clipboardBarShown = !this.clipboardBarShown; })
        this.utilityButton('screen.fullscreen.enter', tr('computer_screen_fullscreen'), $r('sys.symbol.full_screen'),
          (): void => this.setFullscreen(true))
        this.controlButton()
      }.width('100%')

      Scroll() {
        Row({ space: Tokens.spaceXs }) {
          this.modeChip('mouse', 'screen_mode_mouse', 'screen.mode.mouse')
          this.modeChip('trackpad', 'screen_mode_trackpad', 'screen.mode.trackpad')
          if (!this.screen.isLinuxDesktop && this.screen.phoneScreenSupported) {
            this.modeChip('phone', 'screen_mode_phone', 'screen.mode.phone')
          }
          if (!this.screen.isLinuxDesktop && this.screen.screenVideoAdvertised) {
            Button(tr(this.screen.screenVideoPreferred ? 'screen_video_stop_button' : 'screen_video_start_button'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(this.screen.screenVideoPreferred ? FontWeight.Bold : FontWeight.Medium)
              .fontColor(this.screen.screenVideoPreferred ? Colors.link : Colors.ink)
              .backgroundColor(this.screen.screenVideoPreferred ? Colors.needsWash : Colors.control)
              .accessibilitySelected(this.screen.screenVideoPreferred)
              .id('screen.video.toggle')
              .onClick((): void => { Haptics.selection(); this.screen.toggleVideoMode(); })
          }
          if (this.inputMode === 'trackpad' && this.screen.controlAllowed()) {
            Button(tr('screen_trackpad_center'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink).backgroundColor(Colors.control)
              .id('screen.trackpad.center')
              .onClick((): void => this.centerTrackpadPointer())
          }
          if (this.inputMode === 'phone' && this.screen.phoneScreenPhase === 'on') {
            Button(tr('phone_screen_windows_button'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link).backgroundColor(Colors.needsWash)
              .id('screen.phone.windows')
              .onClick((): void => { Haptics.tap(); void this.openPhoneScreenWindows(); })
          }
          if (this.screen.controlAllowed()) {
            Button(tr('computer_screen_shortcut_keys'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(this.shortcutBarShown ? Colors.link : Colors.ink)
              .backgroundColor(this.shortcutBarShown ? Colors.needsWash : Colors.control)
              .id('screen.shortcuts.toggle')
              .onClick((): void => { Haptics.selection(); this.shortcutBarShown = !this.shortcutBarShown; })
          }
          if (!this.screen.isLinuxDesktop && this.screen.loginRemembered) {
            Button(tr('screen_one_tap_unlock'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link).backgroundColor(Colors.needsWash)
              .enabled(!this.screen.unlocking)
              .id('screen.unlock')
              .onClick((): void => { void this.handleBiometricUnlock(); })
          }
          if (!this.screen.isLinuxDesktop) {
            Button(tr('screen_lock_action'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlCompact })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink).backgroundColor(Colors.control)
              .enabled(!this.screen.locking)
              .id('screen.lock')
              .onClick((): void => { void this.handleLockComputer(); })
          }
        }
      }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).align(Alignment.Start).width('100%')
    }
    .width('100%').padding({ top: Tokens.gap, bottom: Tokens.gap }).id('screen.tools')
    .onAreaChange((_old: Area, area: Area): void => { this.toolbarHeight = Number(area.height); })
  }

  @Builder desktop() {
      Stack({ alignContent: Alignment.Center }) {
        Stack({ alignContent: Alignment.TopStart }) {
          XComponent({
            id: 'screen.video.surface',
            type: XComponentType.SURFACE,
            controller: this.videoSurfaceController
          })
            .onLoad((): void => {
              const id = this.videoSurfaceController.getXComponentSurfaceId();
              this.loadedSurfaceId = id;
              this.screen.setVideoSurfaceId(id);
            })
            .onDestroy((): void => {
              this.loadedSurfaceId = '';
              this.screen.setVideoSurfaceId('');
            })
            .width(Math.max(1, this.viewport.displayed.width))
            .height(Math.max(1, this.viewport.displayed.height))
            .translate({ x: this.pixelAligned(this.viewport.displayed.x), y: this.pixelAligned(this.viewport.displayed.y) })
            .visibility(this.screen.isLive() && this.screen.videoShowing ? Visibility.Visible : Visibility.Hidden)
            .hitTestBehavior(HitTestMode.None)
          if (this.screen.isLive() && (this.screen.hasFrame || this.screen.switchingDisplay) && this.framePixels && !this.screen.videoShowing) {
            Image(this.framePixels).id('screen.frame')
              .width(this.getUIContext().px2vp(this.rasterWidth)).height(this.getUIContext().px2vp(this.rasterHeight))
              .objectFit(ImageFit.Fill).autoResize(false).interpolation(ImageInterpolation.Low)
              .scale({ x: this.getUIContext().vp2px(this.viewport.displayed.width) / this.rasterWidth,
                y: this.getUIContext().vp2px(this.viewport.displayed.height) / this.rasterHeight, centerX: 0, centerY: 0 })
              .translate({ x: this.pixelAligned(this.viewport.displayed.x), y: this.pixelAligned(this.viewport.displayed.y) })
              .opacity(this.screen.switchingDisplay ? 0.45 : 1)
              .contentTransition(ContentTransitionEffect.IDENTITY).draggable(false).hitTestBehavior(HitTestMode.None)
          }
          if (this.screen.isLive() && this.screen.controlAllowed() &&
            (this.inputMode === 'trackpad' || this.screen.pointerActive) &&
            ((this.screen.hasFrame && this.framePixels) || this.screen.videoShowing)) {
            Circle()
              .width(14).height(14)
              .fill(Colors.action)
              .stroke(Colors.onAction).strokeWidth(2)
              .position({
                x: this.viewport.displayed.x + (this.inputMode === 'trackpad' ? this.trackpadX : this.screen.pointerNormX) * this.viewport.displayed.width - 7,
                y: this.viewport.displayed.y + (this.inputMode === 'trackpad' ? this.trackpadY : this.screen.pointerNormY) * this.viewport.displayed.height - 7
              })
              .hitTestBehavior(HitTestMode.None)
              .id(this.inputMode === 'trackpad' ? 'screen.trackpad.cursor' : 'screen.pointer.cursor')
          }
        }.width('100%').height('100%').clip(true).backgroundColor(this.fullscreen ? Color.Black : Colors.canvas).id('screen.viewport').onTouch((event: TouchEvent) => this.touchFrame(event))
        if (this.inputMode === 'phone' && (this.screen.phoneScreenPhase === 'starting' || this.screen.phoneScreenPhase === 'failed')) {
          Row({ space: Tokens.spaceXs }) {
            if (this.screen.phoneScreenPhase === 'starting') {
              LoadingProgress().width(16).height(16).color(Colors.onAction)
            }
            Text(this.screen.phoneScreenPhase === 'starting'
              ? tr('phone_screen_starting').replace('{name}', this.row.title || this.row.id)
              : tr(this.screen.phoneScreenErrorKey || 'phone_screen_err_failed'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.onAction)
              .layoutWeight(1)
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.viewerControl)
          .borderRadius(Tokens.radiusControl)
          .position({ top: Tokens.spaceS, left: Tokens.spaceS, right: Tokens.spaceS })
          .id('screen.phone.status')
        }
        if ((!this.screen.hasFrame || (!this.framePixels && !this.screen.videoShowing)) && !(this.screen.switchingDisplay && this.framePixels)) {
          if (['live', 'authenticating', 'connecting', 'checking'].includes(this.screen.phase)) {
            if (this.loadingOverlayShown) {
              Column({ space: Tokens.spaceS }) {
                Row({ space: 6 }) {
                  Circle().width(6).height(6)
                    .fill(this.fullscreen ? Colors.secondaryGlassInk : Colors.secondary)
                    .opacity(loadingDotOpacities(this.env.reduceMotion, this.loadingDotIndex)[0])
                  Circle().width(6).height(6)
                    .fill(this.fullscreen ? Colors.secondaryGlassInk : Colors.secondary)
                    .opacity(loadingDotOpacities(this.env.reduceMotion, this.loadingDotIndex)[1])
                  Circle().width(6).height(6)
                    .fill(this.fullscreen ? Colors.secondaryGlassInk : Colors.secondary)
                    .opacity(loadingDotOpacities(this.env.reduceMotion, this.loadingDotIndex)[2])
                }.id('screen.loading.dots')
                Text(tr(this.screen.messageKey)).id('screen.status')
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(this.fullscreen ? Colors.secondaryGlassInk : Colors.secondary).textAlign(TextAlign.Center)
              }.align(Alignment.Center).padding(Tokens.page).id('screen.loading.quiet')
            }
          } else if (!this.screen.credentialsRequested) Column({ space: Tokens.gap }) {
            Text(tr(this.screen.messageKey)).id('screen.error.' + (this.screen.failureDetail || 'status'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(this.fullscreen ? Colors.secondaryGlassInk : Colors.secondary).textAlign(TextAlign.Center)
            Button(tr('computer_screen_connect')).id('screen.retry').attributeModifier(ButtonStyles.secondary).onClick(() => { Haptics.tap(); this.open(); })
          }.align(Alignment.Center).width('100%').padding(Tokens.page)
        }
        if (this.fullscreen) {
          Row({ space: Tokens.gap }) {
            if (this.screen.controlAllowed()) this.controlButton()
            this.utilityButton('screen.pip.fullscreen', tr('screen_pip_minimize'), $r('sys.symbol.arrow_down_right_and_arrow_up_left'), (): void => this.minimizeToPip())
            this.utilityButton('screen.rotate', tr(this.frameAreaWidth < this.frameAreaHeight ? 'computer_screen_landscape' : 'computer_screen_portrait'),
              $r('sys.symbol.rectangle_portrait_rotate'), (): void => this.onRotate(this.frameAreaWidth < this.frameAreaHeight))
            this.utilityButton('screen.fullscreen.exit', tr('computer_screen_exit_fullscreen'), $r('sys.symbol.exit_full_screen'), (): void => this.setFullscreen(false))
          }.position({ top: Tokens.page, right: Tokens.page })
        }
        if (this.screen.isLive() && this.screen.controlAllowed()) {
          Row({ space: Tokens.spaceS }) {
            this.utilityButton('screen.keyboard', tr(this.keyboardShown ? 'computer_screen_hide_keys' : 'computer_screen_show_keys'), $r('sys.symbol.keyboard'),
              (): void => this.toggleKeyboard())
          }.position({ left: Tokens.page, bottom: Tokens.page })
        }
        if (this.screen.hasFrame && this.viewport.zoomPercent > 100) {
          Button({ type: ButtonType.Capsule }) {
            Text(String(this.viewport.zoomPercent) + '%')
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Color.White)
              .maxLines(1)
          }
            .id('screen.zoom.reset')
            .constraintSize({ minWidth: 68, minHeight: Tokens.touch }).padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.viewerControl).borderRadius(Tokens.radiusCapsule)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCapsule })
            .accessibilityText(tr('computer_screen_fit')).bindTips(tr('computer_screen_fit')).position({ right: Tokens.page, bottom: Tokens.page })
            .onClick((): void => { Haptics.tap(); this.fitPicture(); })
        }
      }.height(this.fullscreen || !this.screen.isLive() ? '100%' : this.inlineFrameHeight()).width('100%')
        .borderRadius(this.fullscreen || !this.screen.isLive() ? 0 : Tokens.inset).clip(true)
        .backgroundColor(this.fullscreen ? Color.Black : Colors.canvas)
        .onAreaChange((_oldArea: Area, area: Area) => {
          this.frameAreaWidth = Number(area.width); this.frameAreaHeight = Number(area.height);
          this.viewport.layout(this.frameAreaWidth, this.frameAreaHeight, this.frameRatio);
          this.updateDetail();
        })
  }

  build() {
    Column() {
      if (this.screen.credentialsRequested) {
        this.credentialForm()
      } else {
        if (this.screen.isLive() && !this.fullscreen) {
          Column({ space: Tokens.fine }) {
            this.machineHeading(false)
            if (this.isAgentWaiting()) this.handbackBanner()
            if (this.screen.videoFallback !== 'none' && !this.screen.videoShowing) this.videoFallbackBanner()
            if (this.screen.loginNotice) this.loginNotice()
          }.width('100%').padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.inset })
        }
        Column() {
          this.desktop()
          if (this.screen.isLive() && !this.fullscreen) this.screenToolbar()
        }.layoutWeight(1).width('100%').alignItems(HorizontalAlign.Center)
          .padding({ left: this.fullscreen ? 0 : Tokens.page, right: this.fullscreen ? 0 : Tokens.page })
          .onAreaChange((_old: Area, area: Area): void => {
            const nextW = Number(area.width);
            const nextH = Number(area.height);
            this.viewingWidth = nextW;
            this.viewingHeight = nextH;
            if (this.screen.isLive() && !this.screen.switchingDisplay && nextW > 0 && nextH > 0 &&
              (this.lockedInlineHeight <= 0 || Math.abs(nextW - this.lockedViewingW) > 1 || Math.abs(nextH - this.lockedViewingH) > 1)) {
              const aspect = (this.framePixels || this.screen.videoShowing) ? this.frameRatio : (this.screen.displayAspect() || 1.6);
              this.lockedInlineHeight = computeStableInlineHeight(0, nextW, nextH, this.toolbarHeight, Tokens.page, aspect, false);
              this.lockedViewingW = nextW;
              this.lockedViewingH = nextH;
            }
          })
        if (this.clipboardBarShown && this.screen.isLive()) this.clipboardTools()
        if ((this.keyboardShown || this.shortcutBarShown) && this.screen.isLive() && this.screen.controlAllowed()) this.keyboardTools()
      }
    }
    .width('100%').height('100%').backgroundColor(this.fullscreen ? Color.Black : Colors.canvas)
    .bindSheet($$this.phoneWindowsShown, this.phoneWindowsSheet(), {
      height: SheetSize.MEDIUM,
      detents: [SheetSize.MEDIUM, SheetSize.LARGE],
      dragBar: true,
      showClose: false,
      backgroundColor: Colors.sheetBackground,
      onDisappear: (): void => { this.phoneWindowsShown = false; }
    })
  }
}
