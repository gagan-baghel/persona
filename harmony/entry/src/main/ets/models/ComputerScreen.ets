import { ClientModel } from './ClientModel';
import { ResourceRow, Wire } from './Wire';
import { HubRepository, segment } from './HubRepository';
import { HubTransport, HttpFailure } from '../platform/HubTransport';
import { RFBClient, RFBScreenInfo, RFBCursor } from '../core/RFBClient';
import type { RFBTransport } from '../core/RFBClient';
import { RFBFramebuffer, RFBRegion } from '../core/RFBFramebuffer';
import { ScreenDisplay, ScreenDisplays } from './ScreenDisplays';
import { decodeScreenPatch } from '../platform/ScreenDecode';
import { RFBAuth, RFBCredentials } from '../core/RFBAuth';
import { RFBOwnerLease } from '../core/RFBOwnerLease';
import { ScreenCredentialStore } from '../platform/ScreenCredentialStore';
import { ScreenVideoLink } from './ScreenVideoLink';
import type { ScreenVideoTransport } from './ScreenVideoLink';
import { createScreenVideoSurfaceDecoder, isScreenVideoReady, parseScreenVideoAdvertise } from '../core/ScreenVideoProtocol';
import type { ScreenVideoDecoderFactory, ScreenVideoFallbackKind } from '../core/ScreenVideoProtocol';
import {
  canConnectVnc,
  defaultScreenAccount,
  generateScreenPairToken,
  isLinuxOs,
  isMacOs,
  machineDesktopPath,
  machineOsFromData,
  parseMachineDesktop,
  screenConnectPort,
  screenRelayPath
} from '../core/MachineDesktop';
import {
  KEYSYM_COMMAND,
  KEYSYM_CONTROL,
  KEYSYM_RETURN,
  KEYSYM_SHIFT
} from '../core/ScreenTrackpad';
import {
  buildPhoneScreenBody,
  parsePhoneScreenReply,
  phoneScreenAspectWithinTolerance,
  phoneScreenErrorKey,
  phoneScreenPath,
  replacePhoneScreenDisplay
} from '../core/PhoneScreenModel';
import type {
  PhoneScreenDisplay,
  PhoneScreenPhase,
  PhoneScreenWindow
} from '../core/PhoneScreenModel';
import {
  machineComputerActionPath,
  machineComputerClipboardPath,
  machineComputerPath,
  parseMachineComputer
} from '../core/MachineOps';

const KEY_BATCH_SIZE: number = 256;
// macOS Screen Sharing accepts pointer events before it reliably accepts keys after sign-in.
const KEYBOARD_SETTLE_MS: number = 3500;
const UNLOCK_WAKE_PAUSE_MS: number = 800;
const MAX_PRELUDE_BYTES: number = 2 * 1024 * 1024;
const SCREEN_RESPONSE_TIMEOUT_MS: number = 20000;
const FRAME_INTERVAL_MS: number = 16;

export interface ScreenVideoPreferenceStore {
  load(key: string): Promise<string>;
  save(key: string, value: string): Promise<void>;
}

class ComputerScreenRelay implements RFBTransport {
  private readonly stream: HubTransport;
  constructor(stream: HubTransport) { this.stream = stream; }
  sendBinary(bytes: ArrayBuffer, replaceQueuedMotion: boolean = false): boolean { return this.stream.sendBinary(bytes, replaceQueuedMotion); }
  close(): void { this.stream.close(); }
}

class ScreenVideoHubRelay implements ScreenVideoTransport {
  private readonly stream: HubTransport;
  constructor(stream: HubTransport) { this.stream = stream; }
  connect(
    onMessage: (message: string) => void,
    onState: (state: string, cause?: Error) => void,
    onBinary: (bytes: ArrayBuffer) => void
  ): Promise<void> {
    return this.stream.connect(onMessage, onState, onBinary);
  }
  sendBinary(bytes: ArrayBuffer, replaceQueuedMotion: boolean = false, category?: 'video_report'): boolean {
    return this.stream.sendBinary(bytes, replaceQueuedMotion, category);
  }
  close(): void { this.stream.close(); }
  getCloseCode(): number { return typeof this.stream.getCloseCode === 'function' ? this.stream.getCloseCode() : 0; }
  getCloseReason(): string { return typeof this.stream.getCloseReason === 'function' ? this.stream.getCloseReason() : ''; }
}

/** One visible computer screen, bound to its selected machine owner and connection generation. */
@ObservedV2
export class ComputerScreen {
  @Trace phase: string = 'idle';
  @Trace messageKey: string = 'computer_screen_waiting';
  @Trace credentialsRequested: boolean = false;
  @Trace loginRemembered: boolean = false;
  @Trace loginNotice: string = '';
  @Trace frameRevision: number = 0;
  @Trace remoteWidth: number = 0;
  @Trace remoteHeight: number = 0;
  @Trace displays: ScreenDisplay[] = [];
  @Trace selectedDisplay: string = '';
  @Trace hasFrame: boolean = false;
  @Trace failureDetail: string = '';
  @Trace cursor: RFBCursor | undefined = undefined;
  @Trace clipboard: string = '';
  @Trace controlling: boolean = false;
  @Trace keyboardInputFailed: boolean = false;
  @Trace isLinuxDesktop: boolean = false;
  @Trace vncPort: number = 5900;
  @Trace computerLocked: boolean = false;
  @Trace unlocking: boolean = false;
  @Trace locking: boolean = false;
  @Trace phoneScreenSupported: boolean = false;
  @Trace phoneScreenPermission: string = '';
  @Trace phoneScreenPhase: PhoneScreenPhase = 'off';
  @Trace phoneScreenWindows: PhoneScreenWindow[] = [];
  @Trace phoneScreenPlaced: PhoneScreenWindow | undefined = undefined;
  @Trace phoneScreenErrorKey: string = '';
  @Trace phoneScreenLoadingWindows: boolean = false;
  @Trace phoneScreenPlacingId: string = '';
  @Trace screenVideoAdvertised: boolean = false;
  @Trace screenVideoReady: boolean = false;
  @Trace screenVideoPermission: string = '';
  @Trace screenVideoAsked: boolean = false;
  @Trace screenVideoCodecs: string[] = [];
  @Trace screenVideoPreferred: boolean = false;
  @Trace videoShowing: boolean = false;
  @Trace videoFallback: ScreenVideoFallbackKind = 'none';
  @Trace videoFallbackMessageKey: string = '';
  @Trace switchingDisplay: boolean = false;
  @Trace pointerNormX: number = 0.5;
  @Trace pointerNormY: number = 0.5;
  @Trace pointerActive: boolean = false;

  readonly videoLink: ScreenVideoLink = new ScreenVideoLink();
  private customDecoderFactory: ScreenVideoDecoderFactory | undefined = undefined;
  private customPrefStore: ScreenVideoPreferenceStore | undefined = undefined;
  private videoPreferenceLoaded: string = '';

  private parent: ClientModel | undefined;
  private owner: ClientModel | undefined;
  private row: ResourceRow | undefined;
  private rowKey: string = '';
  private repository: HubRepository | undefined;
  private stream: HubTransport | undefined;
  private client: RFBClient | undefined;
  private lease: RFBOwnerLease | undefined;
  private parentGeneration: number = 0;
  private parentScope: string = '';
  private ownerGeneration: number = 0;
  private ownerScope: string = '';
  private attempt: number = 0;
  private controlRevision: number = 0;
  private keysReadyAt: number = 0;
  private inputTail: Promise<void> = Promise.resolve();
  private frameTimer: number = -1;
  private lastFrameAt: number = 0;
  private responseTimer: number = -1;
  private visible: boolean = false;
  private socketReady: boolean = false;
  private credentialAnswer: ((value: RFBCredentials | undefined) => void) | undefined;
  private loginStore: ScreenCredentialStore | undefined;
  private savedAttempt: RFBCredentials | undefined;
  private rememberOnSuccess: RFBCredentials | undefined;
  private manualLogin: boolean = false;
  private machineUID: string = '';
  private machineManager: string = '';
  private skipSaved: boolean = false;
  private pairToken: string = '';
  private autoUnlockPending: boolean = false;
  private phoneScreenStartedW: number = 0;
  private phoneScreenStartedH: number = 0;
  private phoneScreenDisplay: PhoneScreenDisplay | null = null;
  private phoneScreenDisplays: PhoneScreenDisplay[] = [];
  private machineDisplayRows: ScreenDisplay[] = [];

  constructor() {}

  async open(parent: ClientModel, row: ResourceRow, rejectedSaved: boolean = false, autoUnlock: boolean = false): Promise<void> {
    this.close();
    this.skipSaved = rejectedSaved;
    this.autoUnlockPending = autoUnlock;
    if (rejectedSaved) this.loginNotice = 'computer_screen_saved_rejected';
    this.parent = parent;
    this.row = row;
    this.rowKey = row.key();
    this.parentGeneration = parent.connectionGeneration();
    this.parentScope = parent.scope();
    this.visible = true;
    this.phase = 'checking';
    this.messageKey = 'computer_screen_waiting';
    this.credentialsRequested = false;
    this.attempt++;
    const attempt: number = this.attempt;

    if (!row.id || row.kind !== 'machine' || parent.demo || !parent.connected || !parent.owns(this.parentGeneration, this.parentScope)) {
      this.fail(attempt, 'computer_screen_screen_unavailable');
      return;
    }

    try {
      const owner: ClientModel = await parent.viewFor(row);
      if (!this.parentCurrent(attempt) || !owner.connected || owner.demo ||
        (row.group && owner.profile.id !== row.group) || (row.manager && owner.profile.manager !== row.manager)) {
        this.fail(attempt, 'computer_screen_screen_unavailable');
        return;
      }
      const machine: ResourceRow | undefined = ResourceRow.ownedMachine(owner.machines, row.id, owner.profile.id, owner.profile.manager);
      const targetMachine = machine || row;
      const mac = this.isMac(targetMachine);
      const linux = this.isLinux(targetMachine);
      if (!machine || (!mac && !linux) || !this.machineCanConnect(machine)) {
        this.fail(attempt, (mac || linux) ? 'computer_screen_screen_unavailable' : 'computer_screen_not_mac');
        return;
      }

      this.owner = owner;
      this.ownerGeneration = owner.connectionGeneration();
      this.ownerScope = owner.scope();
      const repository: HubRepository = owner.repo();
      this.repository = repository;
      this.machineUID = Wire.text(machine.data(), 'machine_uid');
      this.machineManager = machine.manager || owner.profile.manager;
      if (owner.profile.id && owner.profile.hubId) {
        this.loginStore = new ScreenCredentialStore(owner.profile.id, owner.profile.hubId,
          owner.profile.pin || owner.profile.baseUrl, this.machineManager, machine.id, this.machineUID);
      }
      const lease: RFBOwnerLease = new RFBOwnerLease((): boolean => this.isCurrent(attempt));
      this.lease = lease;

      this.isLinuxDesktop = linux && !mac;
      let machineDisplays: ScreenDisplay[] = [];
      let streamPath: string = '';

      if (this.isLinuxDesktop) {
        const prefetched = typeof owner.prefetchComputerStatus === 'function'
          ? await owner.prefetchComputerStatus(targetMachine)
          : undefined;
        const response: Record<string, Object> = prefetched || await repository.call(machineDesktopPath(row.id));
        if (!this.isCurrent(attempt)) return;
        const desktop = parseMachineDesktop(response);
        if (!desktop.vnc) {
          this.fail(attempt, 'computer_screen_sharing_off');
          return;
        }
        if (!desktop.signsIn) {
          this.fail(attempt, 'computer_screen_unsupported');
          return;
        }
        this.vncPort = screenConnectPort(true, desktop);
        this.pairToken = '';
        this.computerLocked = false;
        this.phoneScreenSupported = false;
        this.phoneScreenPermission = '';
        this.screenVideoAdvertised = false;
        this.screenVideoReady = false;
        this.screenVideoPermission = '';
        this.screenVideoAsked = false;
        this.screenVideoCodecs = [];
        this.screenVideoPreferred = false;
        streamPath = screenRelayPath(row.id, this.vncPort);
      } else {
        const prefetched = typeof owner.prefetchComputerStatus === 'function'
          ? await owner.prefetchComputerStatus(targetMachine)
          : undefined;
        const response: Record<string, Object> = prefetched || await repository.call(machineComputerPath(row.id));
        if (!this.isCurrent(attempt)) return;
        if (!Wire.bool(response, 'screen_sharing')) {
          this.fail(attempt, 'computer_screen_sharing_off');
          return;
        }
        const comp = parseMachineComputer(response);
        this.computerLocked = comp.desktop === 'locked';
        this.phoneScreenSupported = comp.phone_screen_version > 0;
        this.phoneScreenPermission = comp.phone_screen_permission;
        const adv = comp.screen_video.version > 0
          ? comp.screen_video
          : parseScreenVideoAdvertise(Wire.object(targetMachine.data(), 'computer')['screen_video']);
        this.screenVideoAdvertised = adv.version >= 1;
        this.screenVideoReady = isScreenVideoReady(adv);
        this.screenVideoPermission = adv.permission;
        this.screenVideoAsked = adv.asked;
        this.screenVideoCodecs = adv.codecs.slice();
        const savedPref = await this.loadVideoPreference(owner, row);
        if (!this.isCurrent(attempt)) return;
        this.videoPreferenceLoaded = savedPref;
        this.screenVideoPreferred = savedPref === 'video'
          ? true
          : savedPref === 'vnc'
            ? false
            : (this.screenVideoReady && this.hasVideoDecoder());
        this.bindVideoLink(attempt);
        this.vncPort = 5900;
        this.pairToken = generateScreenPairToken(RFBAuth.randomPairBytes());
        machineDisplays = ScreenDisplays.machine(response);
        this.machineDisplayRows = machineDisplays;
        streamPath = screenRelayPath(row.id, 5900, this.pairToken);
      }

      const stream: HubTransport = repository.transport.stream(streamPath);
      this.stream = stream;
      const pendingRFB: ArrayBuffer[] = [];
      let pendingBytes: number = 0;
      let clientStarted: boolean = false;
      const client: RFBClient = new RFBClient(
        new ComputerScreenRelay(stream),
        (): Promise<RFBCredentials | undefined> => this.askForCredentials(attempt),
        (): boolean => this.lease?.allowsInput() === true && this.isCurrent(attempt)
      );
      this.client = client;
      client.decodePatch = decodeScreenPatch;
      client.chooseView = (width: number, height: number, screens: RFBScreenInfo[]): RFBRegion | undefined => {
        if (!this.isCurrent(attempt)) return undefined;
        const activeDisplays = this.phoneScreenPhase === 'on' && this.phoneScreenDisplays.length > 0
          ? this.phoneScreenDisplaysAsScreenDisplays()
          : machineDisplays;
        const available = ScreenDisplays.layout(width, height, screens, activeDisplays);
        const preferredKey = this.phoneScreenPhase === 'on' && this.phoneScreenDisplay
          ? String(this.phoneScreenDisplay.id)
          : this.selectedDisplay;
        const selected = available.find((d: ScreenDisplay) => d.key === preferredKey) || available[0];
        this.displays = available;
        this.selectedDisplay = selected?.key || '';
        return selected;
      };
      client.onState = (phase: string, code: string, detail: string): void => this.protocolState(attempt, phase, code, detail);
      client.onFrame = (_framebuffer: RFBFramebuffer): void => this.frameArrived(attempt);
      client.onResize = (width: number, height: number): void => {
        if (!this.isCurrent(attempt)) return;
        this.remoteWidth = width;
        this.remoteHeight = height;
        this.waitForFrame(attempt);
      };
      client.onCursor = (next: RFBCursor): void => {
        if (this.isCurrent(attempt)) this.cursor = next;
      };
      client.onClipboard = (text: string): void => {
        if (this.isCurrent(attempt)) this.clipboard = text;
      };

      await stream.connect((_message: string): void => {
        if (this.isCurrent(attempt)) this.fail(attempt, 'computer_screen_unsupported');
      }, (state: string): void => {
        if ((state === 'offline' || state === 'closed') && this.socketReady && this.visible &&
          !['failed', 'auth_failed', 'sharing_off', 'closed'].includes(this.phase)) {
          if (this.isCurrent(attempt)) this.fail(attempt, 'computer_screen_connection_lost');
          else if (attempt === this.attempt) this.close();
        }
      }, (bytes: ArrayBuffer): void => {
        if (!this.isCurrent(attempt)) { if (attempt === this.attempt) this.close(); return; }
        if (clientStarted) { client.receive(bytes); return; }
        if (pendingBytes + bytes.byteLength > MAX_PRELUDE_BYTES) { this.fail(attempt, 'computer_screen_unsupported'); return; }
        const copy: ArrayBuffer = new ArrayBuffer(bytes.byteLength);
        new Uint8Array(copy).set(new Uint8Array(bytes));
        pendingRFB.push(copy);
        pendingBytes += copy.byteLength;
      });
      if (!this.isCurrent(attempt)) { if (attempt === this.attempt) this.close(); return; }
      this.socketReady = true;
      const work: Promise<void> = client.start();
      clientStarted = true;
      pendingRFB.forEach((bytes: ArrayBuffer) => client.receive(bytes));
      pendingRFB.length = 0;
      pendingBytes = 0;
      await work;
    } catch (error) {
      if (!this.parentCurrent(attempt)) { if (attempt === this.attempt) this.close(); return; }
      const failure: Error = error as Error;
      if (failure instanceof HttpFailure && failure.status === 403) this.fail(attempt, 'computer_screen_read_only_device');
      else if (failure instanceof HttpFailure && failure.status === 404) this.fail(attempt, 'computer_screen_screen_unavailable');
      else if (failure.message === 'connection_closed' || failure.message === 'client_closed') this.fail(attempt, 'computer_screen_connection_lost');
      else this.fail(attempt, 'computer_screen_connection_failed');
    }
  }

  retry(): void {
    const parent: ClientModel | undefined = this.parent;
    const row: ResourceRow | undefined = this.row;
    if (!parent || !row || !this.visible) return;
    this.open(parent, row).catch((): void => this.fail(this.attempt, 'computer_screen_connection_failed'));
  }

  close(): void {
    if (this.phoneScreenPhase !== 'off' && this.pairToken && this.repository && this.row) {
      const repo = this.repository;
      const machineId = this.row.id;
      const pair = this.pairToken;
      repo.transport.request(
        phoneScreenPath(machineId),
        'POST',
        JSON.stringify(buildPhoneScreenBody(pair, 'stop'))
      ).catch((): void => {});
    }
    this.visible = false;
    this.attempt++;
    this.keysReadyAt = 0;
    this.keyboardInputFailed = false;
    this.loginStore = undefined;
    this.savedAttempt = undefined;
    this.rememberOnSuccess = undefined;
    this.manualLogin = false;
    this.machineUID = '';
    this.machineManager = '';
    this.loginRemembered = false;
    this.loginNotice = '';
    this.pairToken = '';
    this.autoUnlockPending = false;
    this.isLinuxDesktop = false;
    this.vncPort = 5900;
    this.computerLocked = false;
    this.unlocking = false;
    this.locking = false;
    this.phoneScreenSupported = false;
    this.phoneScreenPermission = '';
    this.phoneScreenPhase = 'off';
    this.phoneScreenWindows = [];
    this.phoneScreenPlaced = undefined;
    this.phoneScreenErrorKey = '';
    this.phoneScreenLoadingWindows = false;
    this.phoneScreenPlacingId = '';
    this.phoneScreenStartedW = 0;
    this.phoneScreenStartedH = 0;
    this.phoneScreenDisplay = null;
    this.phoneScreenDisplays = [];
    this.machineDisplayRows = [];
    this.videoLink.close();
    this.screenVideoAdvertised = false;
    this.screenVideoReady = false;
    this.screenVideoPermission = '';
    this.screenVideoAsked = false;
    this.screenVideoCodecs = [];
    this.screenVideoPreferred = false;
    this.videoPreferenceLoaded = '';
    this.videoShowing = false;
    this.videoFallback = 'none';
    this.videoFallbackMessageKey = '';
    this.switchingDisplay = false;
    this.pointerNormX = 0.5;
    this.pointerNormY = 0.5;
    this.pointerActive = false;
    this.clearResponseTimer();
    this.socketReady = false;
    this.lastFrameAt = 0;
    if (this.frameTimer !== -1) { clearTimeout(this.frameTimer); this.frameTimer = -1; }
    const answer: ((value: RFBCredentials | undefined) => void) | undefined = this.credentialAnswer;
    this.credentialAnswer = undefined;
    this.credentialsRequested = false;
    answer?.(undefined);
    this.lease?.revoke();
    this.lease = undefined;
    this.client?.close();
    this.client = undefined;
    this.stream?.close();
    this.stream = undefined;
    this.repository = undefined;
    this.owner = undefined;
    this.parent = undefined;
    this.row = undefined;
    this.rowKey = '';
    this.remoteWidth = 0;
    this.remoteHeight = 0;
    this.displays = [];
    this.selectedDisplay = '';
    this.hasFrame = false;
    this.failureDetail = '';
    this.cursor = undefined;
    this.clipboard = '';
    this.phase = 'closed';
    this.frameRevision++;
    this.controlling = false;
  }

  hide(): void { this.close(); }

  isLive(): boolean { return this.phase === 'live' && this.isCurrent(this.attempt); }

  defaultAccount(): string {
    if (!this.row || this.isLinuxDesktop) return '';
    return defaultScreenAccount(Wire.text(this.row.data(), 'home'));
  }

  validateOwner(): boolean {
    if (!this.visible) return false;
    if (!this.owner) {
      if (this.parentCurrent(this.attempt)) return true;
      this.close();
      return false;
    }
    if (this.isCurrent(this.attempt)) return true;
    this.close();
    return false;
  }

  controlAllowed(): boolean { return this.controlling && this.isCurrent(this.attempt) && this.lease?.allowsInput() === true; }

  connectionRevision(): number { return this.attempt; }

  grantControl(): boolean {
    if (!this.isLive() || !this.lease?.grant()) return false;
    if (!this.controlling) this.controlRevision++;
    this.keyboardInputFailed = false;
    this.controlling = true;
    return true;
  }

  releaseControl(): void {
    if (this.controlAllowed()) this.client?.releasePointer();
    this.controlRevision++;
    this.keyboardInputFailed = false;
    this.lease?.disable();
    this.controlling = false;
  }

  refresh(): void {
    if (this.isLive()) this.client?.refresh();
    else this.retry();
  }

  setViewingGesture(active: boolean): void { this.client?.holdUpdates(active || this.videoShowing); }

  setVideoDecoderFactory(factory: ScreenVideoDecoderFactory): void {
    this.customDecoderFactory = factory;
    this.videoLink.setDecoderFactory(factory);
  }

  setVideoPreferenceStore(store: ScreenVideoPreferenceStore | undefined): void {
    this.customPrefStore = store;
  }

  hasVideoDecoder(): boolean {
    const decoder = this.customDecoderFactory ? this.customDecoderFactory() : createScreenVideoSurfaceDecoder();
    return !!decoder && decoder.isSupported();
  }

  setVideoSurfaceId(surfaceId: string): void {
    this.videoLink.setSurfaceId(surfaceId);
  }

  holdVideo(reason: string, on: boolean): void {
    this.videoLink.hold(reason, on);
  }

  toggleVideoMode(): void {
    if (this.screenVideoPreferred) this.stopVideoMode();
    else this.startVideoMode();
  }

  startVideoMode(): void {
    if (this.isLinuxDesktop || !this.screenVideoAdvertised) return;
    this.screenVideoPreferred = true;
    this.saveVideoPreference('video');
    if (!this.screenVideoReady) {
      const key = this.screenVideoAsked ? 'screen_video_fallback_permission' : 'screen_video_fallback_permission_asking';
      this.videoFallback = 'not_allowed';
      this.videoFallbackMessageKey = key;
      return;
    }
    this.videoFallback = 'none';
    this.videoFallbackMessageKey = '';
    this.syncVideoLink(true);
  }

  async retryVideoMode(): Promise<void> {
    if (!this.screenVideoAdvertised) return;
    const attempt = this.attempt;
    this.screenVideoPreferred = true;
    this.saveVideoPreference('video');
    if (!this.screenVideoReady && !this.isLinuxDesktop && this.repository && this.row) {
      try {
        const owner = this.owner;
        const fresh = owner && typeof owner.prefetchComputerStatus === 'function'
          ? await owner.prefetchComputerStatus(this.row, true)
          : await this.repository.call(machineComputerPath(this.row.id));
        if (!this.isCurrent(attempt) || !fresh) return;
        const comp = parseMachineComputer(fresh);
        const adv = comp.screen_video;
        this.screenVideoAdvertised = adv.version >= 1;
        this.screenVideoReady = isScreenVideoReady(adv);
        this.screenVideoPermission = adv.permission;
        this.screenVideoAsked = adv.asked;
        this.screenVideoCodecs = adv.codecs.slice();
      } catch (_) { /* Keep current readiness if refresh fails. */ }
      if (!this.isCurrent(attempt)) return;
      if (!this.screenVideoReady) {
        this.videoFallback = 'not_allowed';
        this.videoFallbackMessageKey = this.screenVideoAsked
          ? 'screen_video_fallback_permission'
          : 'screen_video_fallback_permission_asking';
        return;
      }
      this.videoFallback = 'none';
      this.videoFallbackMessageKey = '';
    }
    this.videoLink.retryNow();
    this.syncVideoLink(true);
  }

  stopVideoMode(): void {
    this.screenVideoPreferred = false;
    this.saveVideoPreference('vnc');
    this.videoLink.stopByUser();
    this.videoShowing = false;
    this.videoFallback = 'none';
    this.videoFallbackMessageKey = '';
    this.client?.holdUpdates(false);
    if (this.isLive()) this.client?.refresh();
  }

  private videoPrefKey(row: ResourceRow): string {
    return 'screen-video:' + (this.machineUID || row.id);
  }

  private async loadVideoPreference(owner: ClientModel, row: ResourceRow): Promise<string> {
    const key = this.videoPrefKey(row);
    try {
      if (this.customPrefStore) return await this.customPrefStore.load(key);
      if (typeof owner.loadView === 'function') return await owner.loadView(key);
    } catch (_) { /* default */ }
    return '';
  }

  private saveVideoPreference(value: string): void {
    if (!this.row) return;
    const key = this.videoPrefKey(this.row);
    if (this.customPrefStore) {
      this.customPrefStore.save(key, value).catch((): void => {});
      return;
    }
    if (this.owner && typeof this.owner.saveView === 'function') {
      this.owner.saveView(key, value).catch((): void => {});
    }
  }

  private bindVideoLink(attempt: number): void {
    if (this.customDecoderFactory) {
      this.videoLink.setDecoderFactory(this.customDecoderFactory);
    }
    this.videoLink.onShowing = (on: boolean): void => {
      if (!this.isCurrent(attempt)) return;
      this.videoShowing = on;
      this.client?.holdUpdates(on);
      if (on) {
        this.clearResponseTimer();
        this.switchingDisplay = false;
        this.hasFrame = true;
      }
    };
    this.videoLink.onFirstFrame = (): void => {
      if (!this.isCurrent(attempt)) return;
      this.switchingDisplay = false;
      this.clearResponseTimer();
      this.hasFrame = true;
    };
    this.videoLink.onFallbackChanged = (kind: ScreenVideoFallbackKind, key: string): void => {
      if (!this.isCurrent(attempt)) return;
      this.videoFallback = kind;
      if (kind === 'not_allowed' && !this.screenVideoAsked && this.screenVideoPermission === 'missing') {
        this.videoFallbackMessageKey = 'screen_video_fallback_permission_asking';
      } else {
        this.videoFallbackMessageKey = key;
      }
    };
  }

  private selectedVideoDisplayId(): number | undefined {
    const key = this.selectedDisplay;
    if (!key) return undefined;
    const n = Number(key);
    return Number.isInteger(n) && n > 0 ? n : undefined;
  }

  private syncVideoLink(forceRetry: boolean = false): void {
    if (this.isLinuxDesktop || !this.isLive() || !this.repository || !this.row || !this.pairToken) {
      this.videoLink.rfb(undefined);
      this.videoLink.want(undefined);
      return;
    }
    const repo = this.repository;
    this.videoLink.rfb({
      machineId: this.row.id,
      pairToken: this.pairToken,
      createTransport: (path: string): ScreenVideoTransport => new ScreenVideoHubRelay(repo.transport.stream(path))
    });
    if (this.screenVideoPreferred && this.screenVideoReady && this.phoneScreenPhase !== 'on') {
      this.videoLink.want({
        displayId: this.selectedVideoDisplayId(),
        codecs: this.screenVideoCodecs.length > 0 ? this.screenVideoCodecs : ['hevc', 'h264']
      });
      if (forceRetry) this.videoLink.retryNow();
    } else {
      this.videoLink.want(undefined);
    }
  }

  displayAspect(): number {
    if (this.videoShowing && this.videoLink.width > 0 && this.videoLink.height > 0) {
      return this.videoLink.width / this.videoLink.height;
    }
    const view = this.client?.framebuffer.view;
    return view ? view.width / view.height : 0;
  }

  selectDisplay(index: number): void {
    const next: ScreenDisplay | undefined = this.displays[index];
    if (!next || next.key === this.selectedDisplay || !this.isLive()) return;
    this.releasePointer();
    if (!this.client?.selectView(next)) { this.fail(this.attempt, 'computer_screen_connection_lost'); return; }
    this.switchingDisplay = true;
    this.selectedDisplay = next.key;
    this.waitForFrame(this.attempt);
    this.syncVideoLink();
  }

  private phoneScreenDisplaysAsScreenDisplays(): ScreenDisplay[] {
    const rawDisplays: Record<string, Object>[] = this.phoneScreenDisplays.map((d: PhoneScreenDisplay): Record<string, Object> =>
      Wire.payload(['id', 'x', 'y', 'width', 'height', 'main', 'scale'], [d.id, d.x, d.y, d.width, d.height, d.main, d.scale])
    );
    return ScreenDisplays.machine(Wire.payload(['displays'], [rawDisplays]));
  }

  private applyPhoneScreenDisplayCrop(): void {
    if (!this.client || !this.phoneScreenDisplay || !this.isLive()) return;
    const rawList = this.phoneScreenDisplays.length > 0 ? this.phoneScreenDisplays : [this.phoneScreenDisplay];
    const pseudoDisplays = ScreenDisplays.machine(Wire.payload(['displays'], [
      rawList.map((d: PhoneScreenDisplay): Record<string, Object> =>
        Wire.payload(['id', 'x', 'y', 'width', 'height', 'main', 'scale'], [d.id, d.x, d.y, d.width, d.height, d.main, d.scale])
      )
    ]));
    const available = ScreenDisplays.layout(this.remoteWidth, this.remoteHeight, [], pseudoDisplays);
    const key = String(this.phoneScreenDisplay.id);
    this.selectedDisplay = key;
    const target = available.find((d: ScreenDisplay) => d.key === key);
    if (target) {
      this.displays = available;
      this.client.selectView(target);
      this.waitForFrame(this.attempt);
    }
  }

  /** The framebuffer pixel under a point of the viewer, within the display it shows; [] outside the picture. */
  private pointInView(x: number, y: number, viewWidth: number, viewHeight: number): number[] {
    const view = this.client?.framebuffer.view;
    if ((!this.hasFrame && !this.videoShowing) || !this.controlAllowed() || !view || view.width <= 0 || view.height <= 0 || viewWidth <= 0 || viewHeight <= 0) return [];
    const scale: number = Math.min(viewWidth / view.width, viewHeight / view.height);
    if (!Number.isFinite(scale) || scale <= 0) return [];
    const contentWidth: number = view.width * scale;
    const contentHeight: number = view.height * scale;
    const offsetX: number = (viewWidth - contentWidth) / 2;
    const offsetY: number = (viewHeight - contentHeight) / 2;
    const localX: number = x - offsetX;
    const localY: number = y - offsetY;
    if (localX < 0 || localY < 0 || localX >= contentWidth || localY >= contentHeight) return [];
    const nx = localX / contentWidth;
    const ny = localY / contentHeight;
    return [view.x + Math.floor(nx * view.width), view.y + Math.floor(ny * view.height), nx, ny];
  }

  pointerFromView(x: number, y: number, viewWidth: number, viewHeight: number, buttons: number): boolean {
    const pt = this.pointInView(x, y, viewWidth, viewHeight);
    if (pt.length < 2) return false;
    if (pt.length >= 4) {
      this.pointerNormX = pt[2];
      this.pointerNormY = pt[3];
      this.pointerActive = true;
    }
    return this.client?.pointer(pt[0], pt[1], buttons) || false;
  }

  scrollFromView(x:number,y:number,width:number,height:number,notches:number):boolean {
    const pt=this.pointInView(x,y,width,height);
    return pt.length>=2 && (this.client?.wheel(pt[0],pt[1],notches) || false);
  }

  scrollPointsInView(width:number,height:number):number {
    const view=this.client?.framebuffer.view;
    if (!this.controlAllowed() || !view || view.width<=0 || view.height<=0 || width<=0 || height<=0 || this.remoteWidth<=0 || this.remoteHeight<=0) return 0;
    const machine=this.row?.data();
    const computer=machine ? Wire.object(machine,'computer') : Wire.payload([],[]);
    const browser=machine ? Wire.object(machine,'browser') : Wire.payload([],[]);
    const primary=Wire.bool(computer,'enabled') && Wire.bool(computer,'screen_sharing') ? Wire.rows(computer,'displays') : [];
    const displays=primary.length ? primary : Wire.bool(browser,'enabled') && Wire.bool(browser,'screen_sharing') ? Wire.rows(browser,'displays') : [];
    let x=Infinity,y=Infinity,r=-Infinity,b=-Infinity;
    for (const display of displays) {
      const w=Wire.number(display,'width'),h=Wire.number(display,'height');
      if (w<=0 || h<=0) continue;
      const left=Wire.number(display,'x'),top=Wire.number(display,'y');
      x=Math.min(x,left);y=Math.min(y,top);r=Math.max(r,left+w);b=Math.max(b,top+h);
    }
    const sx=this.remoteWidth/(r-x),sy=this.remoteHeight/(b-y);
    const macScale=sx>0 && sy>0 && Math.abs(sx/sy-1)<=.02 ? Math.max(1,Math.min(4,sx)) : 1;
    return Math.max(view.width/width,view.height/height)/macScale;
  }

  pointerAt(x: number, y: number, buttons: number): boolean {
    const view = this.client?.framebuffer.view;
    if (!view || (!this.hasFrame && !this.videoShowing) || !this.controlAllowed() || !(x >= 0 && x < 1 && y >= 0 && y < 1)) return false;
    this.pointerNormX = x;
    this.pointerNormY = y;
    this.pointerActive = true;
    return this.client?.pointer(view.x + Math.floor(x * view.width), view.y + Math.floor(y * view.height), buttons) || false;
  }

  centerPointer(): boolean {
    return this.pointerAt(0.5, 0.5, 0);
  }

  releasePointer(): void { if (this.controlAllowed()) this.client?.releasePointer(); }

  private enqueueInput(write: (current: () => boolean) => Promise<boolean>): Promise<boolean> {
    if (!this.controlAllowed()) return Promise.resolve(false);
    const grant: number = this.controlRevision;
    const attempt: number = this.attempt;
    const current = (): boolean => grant === this.controlRevision && attempt === this.attempt && this.controlAllowed();
    const result: Promise<boolean> = this.inputTail.then(async (): Promise<boolean> => {
      if (!current()) return false;
      const wait: number = this.keysReadyAt - Date.now();
      if (wait > 0) await new Promise<void>((resolve): void => { setTimeout(resolve, wait); });
      if (!current()) return false;
      const sent: boolean = await write(current).catch((): boolean => false);
      if (!sent && current()) this.keyboardInputFailed = true;
      return sent;
    });
    this.inputTail = result.then((): void => {});
    return result;
  }

  pressKey(keysym: number, count: number = 1): Promise<boolean> {
    return this.enqueueInput(async (): Promise<boolean> => {
      if (!this.client || !Number.isSafeInteger(count) || count < 1 || count > KEY_BATCH_SIZE) return false;
      for (let i = 0; i < count; i++) if (!this.client.pressKey(keysym)) return false;
      return true;
    });
  }

  pressWithModifiers(keysym: number, modifiers: number[]): Promise<boolean> {
    return this.enqueueInput(async (): Promise<boolean> => {
      if (!this.client) return false;
      if (modifiers.length === 0) return this.client.pressKey(keysym);
      return this.client.pressWithModifiers(keysym, modifiers);
    });
  }

  sendText(text: string, modifiers: number[] = []): Promise<boolean> {
    return this.enqueueInput(async (current: () => boolean): Promise<boolean> => {
      if (!text || !this.client || !this.repository || !this.row) return false;
      if (!/[^\x00-\xff]/.test(text)) {
        if (modifiers.length > 0) {
          for (let i = 0; i < text.length; i++) {
            const code = text.charCodeAt(i);
            const keysym = code === 10 || code === 13 ? KEYSYM_RETURN : code === 9 ? 0xff09 : code;
            if (!this.client.pressWithModifiers(keysym, modifiers)) return false;
          }
          return true;
        }
        for (let at: number = 0; at < text.length; at += KEY_BATCH_SIZE) {
          if (!this.client.typeText(text.slice(at, at + KEY_BATCH_SIZE))) return false;
        }
        return true;
      }
      if (this.isLinuxDesktop) {
        if (!this.client.sendClientCutText(text)) return false;
        return current() && this.client.pressWithModifiers(0x76, [KEYSYM_CONTROL]);
      }
      await this.repository.transport.request(machineComputerClipboardPath(this.row.id),
        'POST', JSON.stringify(Wire.payload(['text'], [text])));
      return current() && this.client.pressWithModifiers(0x76, [KEYSYM_COMMAND]);
    });
  }

  /** Reads remote clipboard via `/computer/clipboard` on Mac (fallback: RFB ServerCutText). */
  async readRemoteClipboard(): Promise<string> {
    if (!this.isCurrent(this.attempt) || !this.row) return '';
    if (!this.isLinuxDesktop && this.repository) {
      try {
        const res = await this.repository.call(machineComputerClipboardPath(this.row.id));
        const text = Wire.text(res, 'text');
        if (text) {
          this.clipboard = text;
          return text;
        }
      } catch (_) { /* Fallback to RFB ServerCutText below. */ }
    }
    return this.clipboard;
  }

  /** Sends text to remote clipboard (`POST /computer/clipboard` or RFB ClientCutText) and optionally pastes. */
  async writeRemoteClipboard(text: string, andPaste: boolean): Promise<boolean> {
    if (!text || !this.isCurrent(this.attempt) || !this.row) return false;
    if (this.isLinuxDesktop) {
      if (!this.client) return false;
      if (!this.controlAllowed() && !this.grantControl()) return false;
      if (!this.client.sendClientCutText(text)) return false;
      if (!andPaste) return true;
      return this.pressWithModifiers(0x76, [KEYSYM_CONTROL]);
    }
    if (!this.repository) return false;
    try {
      await this.repository.transport.request(
        machineComputerClipboardPath(this.row.id),
        'POST',
        JSON.stringify(Wire.payload(['text'], [text]))
      );
      if (!andPaste) return true;
      if (!this.controlAllowed()) return true;
      return await this.pressWithModifiers(0x76, [KEYSYM_COMMAND]);
    } catch (_) {
      return false;
    }
  }

  /** Locks the Mac display via `POST /api/v1/machines/{mid}/computer/lock`. */
  async lockComputer(): Promise<boolean> {
    if (this.isLinuxDesktop || !this.repository || !this.row || !this.isCurrent(this.attempt) || this.locking) {
      return false;
    }
    const attempt = this.attempt;
    this.locking = true;
    try {
      const raw = await this.repository.transport.request(machineComputerActionPath(this.row.id, 'lock'), 'POST', '{}');
      if (!this.isCurrent(attempt)) return false;
      const parsed = parseMachineComputer(Wire.parse(raw));
      this.computerLocked = parsed.desktop === 'locked' || true;
      return true;
    } catch (_) {
      return false;
    } finally {
      if (this.attempt === attempt) this.locking = false;
    }
  }

  /**
   * One-Tap Unlock (`apple/Modules/ScreenShare/VNCPage.swift:1150`):
   * Wakes lock screen with Shift, pauses 800ms, types kept login password + Return over RFB,
   * and posts audit-only `POST /api/v1/machines/{mid}/computer/unlocking` with an empty body.
   */
  async unlockWithKeptPassword(overridePassword?: string, wakePauseMs: number = UNLOCK_WAKE_PAUSE_MS): Promise<boolean> {
    if (this.isLinuxDesktop || !this.isLive() || !this.row || this.unlocking) return false;
    const attempt = this.attempt;
    this.unlocking = true;
    let password = overridePassword || '';
    try {
      if (!password && this.loginStore) {
        const saved = await this.loginStore.load();
        if (saved) {
          password = saved.password;
          saved.account = '';
          saved.password = '';
        }
      }
      if (!password || !this.isCurrent(attempt)) return false;
      if (!this.controlAllowed() && !this.grantControl()) return false;
      const typed = await this.enqueueInput(async (current: () => boolean): Promise<boolean> => {
        if (!this.client) return false;
        if (!this.client.pressKey(KEYSYM_SHIFT)) return false;
        if (wakePauseMs > 0) {
          await new Promise<void>((resolve): void => { setTimeout(resolve, wakePauseMs); });
        }
        if (!current() || !this.client) return false;
        for (let at = 0; at < password.length; at += KEY_BATCH_SIZE) {
          if (!this.client.typeText(password.slice(at, at + KEY_BATCH_SIZE))) return false;
        }
        return current() && this.client.pressKey(KEYSYM_RETURN);
      });
      if (!typed || !this.isCurrent(attempt)) return false;
      this.computerLocked = false;
      if (this.repository && this.row) {
        this.repository.transport.request(machineComputerActionPath(this.row.id, 'unlocking'), 'POST', '')
          .catch((): void => {});
      }
      return true;
    } finally {
      password = '';
      if (this.attempt === attempt) this.unlocking = false;
    }
  }

  /** Starts Phone Screen portrait virtual display bound to this RFB stream's `pair` token. */
  async startPhoneScreen(width: number, height: number): Promise<boolean> {
    const w = Math.round(width), h = Math.round(height);
    if (this.isLinuxDesktop || !this.isLive() || !this.repository || !this.row || !this.pairToken || w <= 0 || h <= 0) {
      return false;
    }
    if (this.phoneScreenPhase !== 'off' &&
      phoneScreenAspectWithinTolerance(this.phoneScreenStartedW, this.phoneScreenStartedH, w, h)) {
      return this.phoneScreenPhase === 'on';
    }
    const attempt = this.attempt;
    this.phoneScreenStartedW = w;
    this.phoneScreenStartedH = h;
    this.phoneScreenPhase = 'starting';
    this.phoneScreenErrorKey = '';
    try {
      const rawText = await this.repository.transport.request(
        phoneScreenPath(this.row.id),
        'POST',
        JSON.stringify(buildPhoneScreenBody(this.pairToken, 'start', w, h))
      );
      if (!this.isCurrent(attempt)) return false;
      const reply = parsePhoneScreenReply(Wire.parse(rawText));
      if (!reply.display) {
        this.phoneScreenPhase = 'failed';
        this.phoneScreenErrorKey = phoneScreenErrorKey('');
        return false;
      }
      this.phoneScreenDisplay = reply.display;
      this.phoneScreenDisplays = reply.displays.length > 0 ? reply.displays : [reply.display];
      this.phoneScreenPhase = 'on';
      this.applyPhoneScreenDisplayCrop();
      this.syncVideoLink();
      return true;
    } catch (err) {
      if (!this.isCurrent(attempt)) return false;
      const code = err instanceof HttpFailure ? err.code : '';
      this.phoneScreenPhase = 'failed';
      this.phoneScreenErrorKey = phoneScreenErrorKey(code);
      return false;
    }
  }

  /** Lists Mac windows available for Phone Screen placement (`op: "windows"`). */
  async loadPhoneScreenWindows(): Promise<PhoneScreenWindow[]> {
    if (this.phoneScreenPhase !== 'on' || !this.repository || !this.row || !this.pairToken) {
      return [];
    }
    const attempt = this.attempt;
    this.phoneScreenLoadingWindows = true;
    this.phoneScreenErrorKey = '';
    try {
      const rawText = await this.repository.transport.request(
        phoneScreenPath(this.row.id),
        'POST',
        JSON.stringify(buildPhoneScreenBody(this.pairToken, 'windows'))
      );
      if (!this.isCurrent(attempt)) return [];
      const reply = parsePhoneScreenReply(Wire.parse(rawText));
      this.phoneScreenWindows = reply.windows;
      const currentPlaced = reply.windows.find((w: PhoneScreenWindow) => w.placed);
      if (currentPlaced) this.phoneScreenPlaced = currentPlaced;
      return reply.windows;
    } catch (err) {
      if (this.isCurrent(attempt)) {
        const code = err instanceof HttpFailure ? err.code : '';
        this.phoneScreenErrorKey = phoneScreenErrorKey(code);
      }
      return [];
    } finally {
      if (this.attempt === attempt) this.phoneScreenLoadingWindows = false;
    }
  }

  /** Places a Mac window onto the Phone Screen virtual display (`op: "place"`). */
  async placePhoneScreenWindow(win: PhoneScreenWindow): Promise<boolean> {
    if (this.phoneScreenPhase !== 'on' || !this.repository || !this.row || !this.pairToken) {
      return false;
    }
    const attempt = this.attempt;
    this.phoneScreenPlacingId = win.id;
    this.phoneScreenErrorKey = '';
    try {
      const rawText = await this.repository.transport.request(
        phoneScreenPath(this.row.id),
        'POST',
        JSON.stringify(buildPhoneScreenBody(this.pairToken, 'place', 0, 0, win.pid, win.window))
      );
      if (!this.isCurrent(attempt)) return false;
      const reply = parsePhoneScreenReply(Wire.parse(rawText));
      if (reply.displays.length > 0) {
        this.phoneScreenDisplays = reply.displays;
      } else if (reply.display) {
        this.phoneScreenDisplays = replacePhoneScreenDisplay(this.phoneScreenDisplays, reply.display);
      }
      if (reply.display) {
        this.phoneScreenDisplay = reply.display;
        this.applyPhoneScreenDisplayCrop();
      }
      this.phoneScreenPlaced = reply.placed || win;
      return true;
    } catch (err) {
      if (this.isCurrent(attempt)) {
        const code = err instanceof HttpFailure ? err.code : '';
        this.phoneScreenErrorKey = phoneScreenErrorKey(code);
      }
      return false;
    } finally {
      if (this.attempt === attempt) this.phoneScreenPlacingId = '';
    }
  }

  /** Stops Phone Screen mode (`op: "stop"`), returning Mac windows to their original display. */
  async stopPhoneScreen(): Promise<void> {
    const wasActive = this.phoneScreenPhase !== 'off';
    const pair = this.pairToken;
    const repo = this.repository;
    const row = this.row;
    this.phoneScreenPhase = 'off';
    this.phoneScreenDisplay = null;
    this.phoneScreenDisplays = [];
    this.phoneScreenPlaced = undefined;
    this.phoneScreenWindows = [];
    this.phoneScreenErrorKey = '';
    this.phoneScreenStartedW = 0;
    this.phoneScreenStartedH = 0;
    if (wasActive && this.isLive() && this.client && this.machineDisplayRows.length > 0) {
      const restored = ScreenDisplays.layout(this.remoteWidth, this.remoteHeight, [], this.machineDisplayRows);
      if (restored.length > 0) {
        this.displays = restored;
        this.selectedDisplay = restored[0].key;
        this.client.selectView(restored[0]);
      }
    }
    this.syncVideoLink();
    if (wasActive && pair && repo && row) {
      try {
        await repo.transport.request(
          phoneScreenPath(row.id),
          'POST',
          JSON.stringify(buildPhoneScreenBody(pair, 'stop'))
        );
      } catch (_) { /* Best effort cleanup; stream close also ends Phone Screen on the node. */ }
    }
  }

  presentationSource(): RFBFramebuffer | undefined {
    return this.hasFrame && this.isLive() ? this.client?.framebuffer : undefined;
  }

  presentationFailed(attempt: number): void {
    if (this.isCurrent(attempt) && this.isLive()) this.fail(attempt, 'computer_screen_frame_failed');
  }

  private async askForCredentials(attempt: number): Promise<RFBCredentials | undefined> {
    if (!this.isCurrent(attempt) || this.credentialAnswer) return undefined;
    if (this.loginStore && !this.skipSaved) {
      let saved: RFBCredentials | undefined;
      try { saved = await this.loginStore.load(); }
      catch (_) { if (this.isCurrent(attempt)) this.loginNotice = 'computer_screen_store_unavailable'; }
      if (!this.isCurrent(attempt)) return undefined;
      if (saved) {
        // The RFB client wipes the object it receives as soon as authentication bytes are sent.
        this.savedAttempt = new RFBCredentials(saved.account, saved.password);
        this.phase = 'authenticating';
        this.messageKey = 'computer_screen_authenticating';
        this.startResponseTimer(attempt, 'computer_screen_auth_timeout');
        return saved;
      }
    }
    this.phase = 'credentials';
    this.messageKey = 'computer_screen_enter_credentials';
    this.credentialsRequested = true;
    return new Promise<RFBCredentials | undefined>((resolve) => { this.credentialAnswer = resolve; });
  }

  submitCredentials(account: string, password: string, remember: boolean = false): boolean {
    if (!this.credentialsRequested) return false;
    const answer: ((value: RFBCredentials | undefined) => void) | undefined = this.credentialAnswer;
    if (!this.isCurrent(this.attempt) || !answer) {
      this.fail(this.attempt, 'computer_screen_connection_lost');
      return false;
    }
    const cleanAccount: string = account.trim();
    if (!canConnectVnc(cleanAccount, password, this.isLinuxDesktop)) return false;
    this.credentialAnswer = undefined;
    this.credentialsRequested = false;
    this.phase = 'authenticating';
    this.messageKey = 'computer_screen_authenticating';
    this.startResponseTimer(this.attempt, 'computer_screen_auth_timeout');
    const credentials = new RFBCredentials(cleanAccount, password);
    this.manualLogin = true;
    if (remember) this.rememberOnSuccess = new RFBCredentials(cleanAccount, password);
    answer(credentials);
    return true;
  }

  async forgetLogin(): Promise<void> {
    const store = this.loginStore, attempt = this.attempt;
    if (!store || !this.loginRemembered) return;
    try {
      await store.forget();
      if (this.isCurrent(attempt)) { this.loginRemembered = false; this.loginNotice = ''; }
    } catch (_) { if (this.isCurrent(attempt)) this.loginNotice = 'computer_screen_forget_failed'; }
  }

  private acceptedLogin(attempt: number): void {
    const newlyEntered = this.rememberOnSuccess;
    const manual = this.manualLogin;
    this.manualLogin = false;
    if (this.savedAttempt) this.loginRemembered = true;
    this.savedAttempt = undefined;
    this.rememberOnSuccess = undefined;
    this.loginNotice = '';
    if (!newlyEntered) {
      if (manual) this.loginStore?.forget().catch((): void => {
        if (this.isCurrent(attempt)) this.loginNotice = 'computer_screen_forget_failed';
      });
      return;
    }
    if (!this.loginStore) { this.loginNotice = 'computer_screen_save_failed'; return; }
    this.loginStore.save(newlyEntered).then((): void => {
      if (this.isCurrent(attempt)) this.loginRemembered = true;
    }).catch((): void => { if (this.isCurrent(attempt)) this.loginNotice = 'computer_screen_save_failed'; });
  }

  private protocolState(attempt: number, phase: string, code: string, detail: string): void {
    if (!this.isCurrent(attempt)) { if (attempt === this.attempt) this.close(); return; }
    if (this.phase === 'failed' || this.phase === 'auth_failed' || this.phase === 'sharing_off' || this.phase === 'closed') return;
    if (phase === 'live') {
      const wasLive = this.phase === 'live';
      if (!wasLive) {
        this.keysReadyAt = Date.now() + KEYBOARD_SETTLE_MS;
        this.acceptedLogin(attempt);
      }
      this.phase = 'live';
      this.waitForFrame(attempt);
      this.remoteWidth = this.client?.framebuffer.width || 0;
      this.remoteHeight = this.client?.framebuffer.height || 0;
      this.syncVideoLink();
      if (!wasLive && this.autoUnlockPending && !this.isLinuxDesktop) {
        this.autoUnlockPending = false;
        this.unlockWithKeptPassword().catch((): void => {});
      }
      return;
    }
    if (phase === 'credentials') {
      return;
    }
    if (phase === 'connecting') {
      this.phase = 'connecting';
      this.messageKey = 'computer_screen_waiting';
      return;
    }
    if (phase === 'closed' || phase === 'failed') {
      if (code === 'auth_failed' && this.savedAttempt && this.loginStore && this.parent && this.row) {
        this.loginStore.forget(this.savedAttempt).catch((): void => {});
        this.open(this.parent, this.row, true).catch((): void => {});
        return;
      }
      if (code === 'auth_failed') this.fail(attempt, 'computer_screen_auth_failed');
      else if (code === 'unsupported') {
        if (['rfb_size_limit','rfb_rect_limit','rfb_input_limit','rfb_zrle_limit','rfb_zrle_inflate','rfb_zrle_tile',
          'rfb_bad_rect','rfb_encoding','rfb_unknown_message','rfb_name_limit','rfb_clipboard_limit'].includes(detail)) this.failureDetail = detail;
        this.fail(attempt, 'computer_screen_unsupported');
      }
      else if (code === 'connection_lost') this.fail(attempt, 'computer_screen_connection_lost');
      else this.fail(attempt, 'computer_screen_connection_failed');
    }
  }

  private frameArrived(attempt: number): void {
    if (!this.isCurrent(attempt)) { if (attempt === this.attempt) this.close(); return; }
    this.clearResponseTimer();
    this.switchingDisplay = false;
    this.hasFrame = true;
    if (this.frameTimer !== -1) return;
    const wait = FRAME_INTERVAL_MS - (Date.now() - this.lastFrameAt);
    if (wait <= 0) { this.lastFrameAt = Date.now(); this.frameRevision++; return; }
    this.frameTimer = setTimeout((): void => {
      this.frameTimer = -1;
      if (this.isCurrent(attempt)) { this.lastFrameAt = Date.now(); this.frameRevision++; }
    }, wait);
  }

  private waitForFrame(attempt: number): void {
    this.hasFrame = false;
    this.messageKey = 'computer_screen_waiting_frame';
    this.startResponseTimer(attempt, 'computer_screen_frame_timeout');
  }

  private startResponseTimer(attempt: number, messageKey: string): void {
    this.clearResponseTimer();
    this.responseTimer = setTimeout((): void => this.fail(attempt, messageKey), SCREEN_RESPONSE_TIMEOUT_MS);
  }

  private clearResponseTimer(): void {
    if (this.responseTimer !== -1) { clearTimeout(this.responseTimer); this.responseTimer = -1; }
  }

  private fail(attempt: number, messageKey: string): void {
    if (attempt !== this.attempt) return;
    this.attempt++;
    this.rememberOnSuccess = undefined;
    this.savedAttempt = undefined;
    this.autoUnlockPending = false;
    this.clearResponseTimer();
    this.phase = messageKey === 'computer_screen_sharing_off' ? 'sharing_off' : messageKey === 'computer_screen_auth_failed' ? 'auth_failed' : 'failed';
    this.messageKey = messageKey;
    this.credentialsRequested = false;
    this.socketReady = false;
    this.lease?.revoke();
    if (this.frameTimer !== -1) { clearTimeout(this.frameTimer); this.frameTimer = -1; }
    this.remoteWidth = 0;
    this.remoteHeight = 0;
    this.displays = [];
    this.selectedDisplay = '';
    this.hasFrame = false;
    this.switchingDisplay = false;
    this.pointerActive = false;
    this.videoLink.close();
    this.videoShowing = false;
    this.videoFallback = 'none';
    this.videoFallbackMessageKey = '';
    this.cursor = undefined;
    this.clipboard = '';
    this.frameRevision++;
    const answer: ((value: RFBCredentials | undefined) => void) | undefined = this.credentialAnswer;
    this.credentialAnswer = undefined;
    answer?.(undefined);
    const client: RFBClient | undefined = this.client;
    this.client = undefined;
    client?.close();
    const stream: HubTransport | undefined = this.stream;
    this.stream = undefined;
    stream?.close();
    this.controlling = false;
  }

  private parentCurrent(attempt: number): boolean {
    const parent: ClientModel | undefined = this.parent;
    const row: ResourceRow | undefined = this.row;
    return attempt === this.attempt && this.visible && !!parent && !!row && row.key() === this.rowKey &&
      parent.connected && !parent.demo && parent.owns(this.parentGeneration, this.parentScope);
  }

  private isCurrent(attempt: number): boolean {
    if (!this.parentCurrent(attempt)) return false;
    const owner: ClientModel | undefined = this.owner;
    const row: ResourceRow | undefined = this.row;
    const repository: HubRepository | undefined = this.repository;
    if (!owner || !row || !repository || !owner.connected || owner.demo || !owner.owns(this.ownerGeneration, this.ownerScope)) return false;
    try {
      if (owner.repo() !== repository) return false;
    } catch (_) { return false; }
    const machine: ResourceRow | undefined = ResourceRow.ownedMachine(owner.machines, row.id, owner.profile.id, owner.profile.manager);
    return !!machine &&
      (machine.manager || owner.profile.manager) === this.machineManager &&
      Wire.text(machine.data(), 'machine_uid') === this.machineUID && this.machineCanConnect(machine);
  }

  private machineCanConnect(machine: ResourceRow): boolean {
    const data: Record<string, Object> = machine.data();
    const trust: string = Wire.text(data, 'trust');
    return Wire.bool(data, 'online') && !Wire.bool(data, 'pending') && !Wire.bool(data, 'pending_confirm') &&
      ['', 'confirmed', 'personal', 'work'].includes(trust);
  }

  private isMac(machine: ResourceRow): boolean {
    return isMacOs(machineOsFromData(machine.data()));
  }

  private isLinux(machine: ResourceRow): boolean {
    return isLinuxOs(machineOsFromData(machine.data()));
  }
}
