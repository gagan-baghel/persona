import { audio } from '@kit.AudioKit';
import { speechRecognizer } from '@kit.CoreSpeechKit';
import { util } from '@kit.ArkTS';
import { requestRecordingMicrophone } from './NativeRecording';
import {
  HUB_DICTATION_FINAL_WAIT_MS,
  HUB_DICTATION_SESSION_MOST,
  chooseKeptDictation,
  chooseShownDictation
} from '../core/HubDictationWire';
import { HubDictationSession } from '../core/HubDictationSession';
import type { HubDictationSocket } from '../core/HubDictationSession';

export interface DictationListener {
  listening: (locale?: string) => void;
  preview: (text: string) => void;
  completed: (text: string) => void;
  failed: (message: string) => void;
  cancelled: () => void;
}

// Core Speech consumes 20 ms of mono 16 kHz signed PCM in each 640-byte frame.
const FRAME_BYTES: number = 640;
const MAX_FRAMES: number = 60 * 50 - 2;
const DEVICE_LISTEN_TIMEOUT_MS: number = 65000;
const HUB_LISTEN_TIMEOUT_MS: number = 315000;

export function normalizeDictationAsrLocale(rawLocale?: string): string {
  const clean = (rawLocale || '').trim().replace(/_/g, '-');
  if (!clean || clean === 'default' || clean === 'auto' || clean === 'keyboard') return 'zh-CN';
  const lower = clean.toLowerCase();
  if (lower === 'zh' || lower.startsWith('zh-')) return 'zh-CN';
  if (lower === 'en' || lower.startsWith('en-')) return 'en-US';
  if (lower === 'ja' || lower.startsWith('ja-')) return 'ja-JP';
  if (/^[a-z]{2,3}-[a-z]{2}$/i.test(clean)) {
    const parts = clean.split('-');
    return parts[0].toLowerCase() + '-' + parts[1].toUpperCase();
  }
  return 'zh-CN';
}

export class NativeDictation {
  private static current: NativeDictation | undefined;
  private session: string = util.generateRandomUUID();
  private engine: speechRecognizer.SpeechRecognitionEngine | undefined;
  private input: audio.AudioCapturer | undefined;
  private listener: DictationListener;
  private frame: Uint8Array = new Uint8Array(FRAME_BYTES);
  private filled: number = 0;
  private frames: number = 0;
  private deadline: number = -1;
  private ending: boolean = false;
  private finalText: string = '';
  private pendingText: string = '';
  private confirmedText: string = '';
  private lastPreview: string = '';
  private owner: string;
  private activeLocale: string = 'zh-CN';
  private hubSocketFactory: (() => HubDictationSocket | undefined) | undefined;
  private hubSession: HubDictationSession | undefined;
  private deviceDone: boolean = false;
  private deviceFinishing: boolean = false;
  private deviceFailedKey: string = '';
  private listenStartedAt: number = 0;
  private deviceOnlyFinishTimer: number = -1;
  private hubDone: boolean = true;
  private settled: boolean = false;
  private read: (data: ArrayBuffer) => void = (data: ArrayBuffer): void => this.feed(data);

  constructor(
    listener: DictationListener,
    owner: string,
    hubSocketFactory?: () => HubDictationSocket | undefined
  ) {
    this.listener = listener;
    this.owner = owner;
    this.hubSocketFactory = hubSocketFactory;
  }

  resolvedLocale(): string { return this.activeLocale; }

  takeConfirmed(owner: string): string {
    const text = this.confirmedText;
    this.confirmedText = '';
    return owner === this.owner ? text : '';
  }

  static cancelActive(): void { NativeDictation.current?.cancel(); }

  private active(): boolean { return NativeDictation.current === this; }

  private timeout(ms: number): void {
    clearTimeout(this.deadline);
    this.deadline = setTimeout((): void => {
      if (!this.active() || this.settled) return;
      if (this.ending) {
        this.deviceDone = true;
        this.hubDone = true;
        this.deviceFailedKey = 'phone_dictation_unavailable';
        this.trySettleFinish();
        return;
      }
      if (
        this.hubSession?.isWorking() ||
        this.deviceDone ||
        (this.finalText + this.pendingText).trim().length > 0 ||
        (this.hubSession?.committedText().trim().length ?? 0) > 0
      ) {
        this.finish();
        return;
      }
      this.fail('phone_dictation_unavailable');
    }, ms);
  }

  private clearDeviceOnlyFinishTimer(): void {
    if (this.deviceOnlyFinishTimer !== -1) {
      clearTimeout(this.deviceOnlyFinishTimer);
      this.deviceOnlyFinishTimer = -1;
    }
  }

  private async createEngineWithFallback(preferredLocale?: string): Promise<speechRecognizer.SpeechRecognitionEngine> {
    const requested = normalizeDictationAsrLocale(preferredLocale);
    const locate = requested === 'zh-CN' ? 'CN' : requested.split('-')[1] || 'CN';
    try {
      const engine = await speechRecognizer.createEngine({
        language: requested,
        online: 1,
        extraParams: { locate: locate, recognizerMode: 'long' }
      });
      this.activeLocale = requested;
      return engine;
    } catch (primaryError) {
      if (requested === 'zh-CN') throw primaryError as Error;
      const fallbackEngine = await speechRecognizer.createEngine({
        language: 'zh-CN',
        online: 1,
        extraParams: { locate: 'CN', recognizerMode: 'long' }
      });
      this.activeLocale = 'zh-CN';
      return fallbackEngine;
    }
  }

  async start(context: Object, preferredLocale?: string): Promise<void> {
    NativeDictation.cancelActive();
    NativeDictation.current = this;
    try {
      await requestRecordingMicrophone(context);
      if (!this.active()) return;
      this.timeout(12000);
      const engine = await this.createEngineWithFallback(preferredLocale);
      if (!this.active()) { engine.shutdown(); return; }
      this.engine = engine;
      engine.setListener({
        onStart: (id: string): void => { if (id === this.session && this.active()) this.startInput(); },
        onEvent: (_id: string, _code: number, _message: string): void => {},
        onResult: (id: string, result: speechRecognizer.SpeechRecognitionResult): void => {
          if (id !== this.session || !this.active() || this.settled || !result.result.trim()) return;
          if (result.isFinal) { this.finalText += result.result.trim(); this.pendingText = ''; }
          else this.pendingText = result.result.trim();
          this.publishPreview();
        },
        onComplete: (id: string): void => {
          if (id !== this.session || !this.active() || this.settled) return;
          this.clearDeviceOnlyFinishTimer();
          this.deviceDone = true;
          if (this.ending) {
            this.trySettleFinish();
          } else if (this.hubSession?.isWorking()) {
            const eng = this.engine;
            this.engine = undefined;
            if (eng) { try { eng.shutdown(); } catch (_) {} }
          } else {
            this.ending = true;
            this.releaseInput();
            this.trySettleFinish();
          }
        },
        onError: (id: string, code: number): void => {
          if (id !== this.session || !this.active() || this.settled) return;
          if (code === 1002200012) {
            this.clearDeviceOnlyFinishTimer();
            this.fail('knowledge_recording_microphone_denied');
            return;
          }
          this.handleDeviceNonMicFailure('phone_dictation_unavailable');
        }
      });
      engine.startListening({sessionId: this.session, audioInfo: {audioType: 'pcm', sampleRate: 16000,
        soundChannel: 1, sampleBit: 16}, extraParams: {recognitionMode: 1, maxAudioDuration: 60000}});
    } catch (error) {
      this.fail(error instanceof Error && error.message === 'knowledge_recording_microphone_denied' ?
        'knowledge_recording_microphone_denied' : 'phone_dictation_unavailable');
    }
  }

  private async startInput(): Promise<void> {
    try {
      const input = await audio.createAudioCapturer({
        streamInfo: {samplingRate: audio.AudioSamplingRate.SAMPLE_RATE_16000, channels: audio.AudioChannel.CHANNEL_1,
          sampleFormat: audio.AudioSampleFormat.SAMPLE_FORMAT_S16LE, encodingType: audio.AudioEncodingType.ENCODING_TYPE_RAW},
        capturerInfo: {source: audio.SourceType.SOURCE_TYPE_MIC, capturerFlags: 0}
      });
      if (!this.active() || this.ending) { await input.release(); return; }
      this.input = input;
      if (this.hubSocketFactory) {
        let socket: HubDictationSocket | undefined = undefined;
        try {
          socket = this.hubSocketFactory();
        } catch (_) {
          socket = undefined;
        }
        if (socket) {
          const session = new HubDictationSession(socket, (): void => this.onHubChanged(session));
          this.hubSession = session;
          this.hubDone = false;
          session.open();
        }
      }
      input.on('readData', this.read);
      await input.start();
      if (!this.active() || this.ending) return;
      this.listenStartedAt = Date.now();
      this.timeout(this.hubSession?.isWorking() === true ? HUB_LISTEN_TIMEOUT_MS : DEVICE_LISTEN_TIMEOUT_MS);
      this.listener.listening(this.activeLocale);
    } catch (_) { this.fail('phone_dictation_unavailable'); }
  }

  private publishPreview(): void {
    const deviceText = this.finalText + this.pendingText;
    const hub = this.hubSession;
    const hubAuthoritative = hub !== undefined && (hub.isWorking() || hub.isFinished());
    const hubText = hub ? hub.text() : '';
    const shown = chooseShownDictation(hubText, hubAuthoritative, deviceText);
    if (shown !== this.lastPreview) {
      this.lastPreview = shown;
      this.listener.preview(shown);
    }
  }

  private onHubChanged(session: HubDictationSession): void {
    if (!this.active() || this.settled || this.hubSession !== session) return;
    if (!session.isWorking()) {
      this.hubDone = true;
      if (!session.isFinished()) {
        this.publishPreview();
      }
      if (this.ending) {
        this.trySettleFinish();
      } else if (this.deviceDone) {
        this.ending = true;
        this.releaseInput();
        this.trySettleFinish();
      } else {
        const elapsed = this.listenStartedAt > 0 ? Math.max(0, Date.now() - this.listenStartedAt) : 0;
        this.timeout(Math.max(1000, DEVICE_LISTEN_TIMEOUT_MS - elapsed));
      }
      return;
    }
    this.publishPreview();
  }

  private finishDeviceOnly(): void {
    if (!this.active() || this.deviceDone || this.deviceFinishing || !this.engine) return;
    this.deviceFinishing = true;
    this.clearDeviceOnlyFinishTimer();
    this.deviceOnlyFinishTimer = setTimeout((): void => {
      this.deviceOnlyFinishTimer = -1;
      if (!this.active() || this.settled || this.deviceDone) return;
      this.deviceDone = true;
      this.deviceFailedKey = 'phone_dictation_unavailable';
      const eng = this.engine;
      this.engine = undefined;
      if (eng) { try { eng.shutdown(); } catch (_) {} }
      if (this.ending) this.trySettleFinish();
    }, 7000);
    try {
      if (this.filled > 0) this.engine.writeAudio(this.session, this.frame);
      this.engine.finish(this.session);
    } catch (_) {
      this.clearDeviceOnlyFinishTimer();
      this.deviceDone = true;
      this.deviceFailedKey = 'phone_dictation_unavailable';
      const eng = this.engine;
      this.engine = undefined;
      if (eng) { try { eng.shutdown(); } catch (_) {} }
    }
  }

  private handleDeviceNonMicFailure(errKey: string): void {
    this.clearDeviceOnlyFinishTimer();
    if (this.ending) {
      this.deviceDone = true;
      this.deviceFailedKey = errKey;
      this.trySettleFinish();
      return;
    }
    if (this.hubSession?.isWorking()) {
      this.deviceDone = true;
      this.deviceFailedKey = errKey;
      const eng = this.engine;
      this.engine = undefined;
      if (eng) { try { eng.shutdown(); } catch (_) {} }
      return;
    }
    if ((this.hubSession?.committedText().trim().length ?? 0) > 0) {
      this.ending = true;
      this.releaseInput();
      this.deviceDone = true;
      this.deviceFailedKey = errKey;
      this.trySettleFinish();
      return;
    }
    this.fail(errKey);
  }

  private feed(data: ArrayBuffer): void {
    if (!this.active() || this.ending || this.settled) return;
    const bytes = new Uint8Array(data);
    const hub = this.hubSession;
    if (hub?.isWorking()) {
      hub.pushAudio(bytes);
      if (!this.active() || this.ending || this.settled || this.hubSession !== hub) {
        return;
      }
      if (hub.isWorking() && hub.sentBytes() >= HUB_DICTATION_SESSION_MOST) {
        this.finish();
        return;
      }
    }
    if (this.deviceDone || this.deviceFinishing || !this.engine) return;
    try {
      let offset = 0;
      while (offset < bytes.length && this.active() && !this.ending && !this.deviceDone && !this.deviceFinishing) {
        const take = Math.min(FRAME_BYTES - this.filled, bytes.length - offset);
        this.frame.set(bytes.subarray(offset, offset + take), this.filled);
        this.filled += take;
        offset += take;
        if (this.filled === FRAME_BYTES) {
          this.engine.writeAudio(this.session, this.frame);
          this.frame = new Uint8Array(FRAME_BYTES);
          this.filled = 0;
          if (++this.frames >= MAX_FRAMES) {
            if (this.hubSession?.isWorking()) {
              this.finishDeviceOnly();
            } else {
              this.finish();
            }
          }
        }
      }
    } catch (_) {
      this.handleDeviceNonMicFailure('phone_dictation_unavailable');
    }
  }

  finish(): void {
    if (!this.active() || this.ending || this.settled) return;
    if (!this.engine && !this.hubSession) return;
    this.ending = true;
    this.releaseInput();
    const hub = this.hubSession;
    const waitHub = hub !== undefined && hub.isWorking();
    this.timeout(waitHub ? Math.max(7000, HUB_DICTATION_FINAL_WAIT_MS + 2000) : 7000);
    if (!this.deviceDone && !this.deviceFinishing && this.engine) {
      this.deviceFinishing = true;
      try {
        if (this.filled) this.engine.writeAudio(this.session, this.frame);
        this.engine.finish(this.session);
      } catch (_) {
        this.deviceDone = true;
        this.deviceFailedKey = 'phone_dictation_unavailable';
      }
    } else if (!this.engine) {
      this.deviceDone = true;
    }
    if (waitHub && hub) {
      this.hubDone = false;
      hub.stop(HUB_DICTATION_FINAL_WAIT_MS).then((): void => {
        if (!this.active() || this.settled || this.hubSession !== hub) return;
        this.hubDone = true;
        this.trySettleFinish();
      }).catch((): void => {
        if (!this.active() || this.settled || this.hubSession !== hub) return;
        this.hubDone = true;
        this.trySettleFinish();
      });
    } else {
      this.hubDone = true;
    }
    this.trySettleFinish();
  }

  private trySettleFinish(): void {
    if (!this.active() || this.settled || !this.deviceDone || !this.hubDone) return;
    this.settled = true;
    const deviceText = this.finalText + this.pendingText;
    const hub = this.hubSession;
    const hubFinished = hub?.isFinished() === true;
    const hubText = hub ? hub.text() : '';
    const hubCommitted = hub ? hub.committedText() : '';
    const text = chooseKeptDictation(hubText, hubFinished, deviceText, hubCommitted);
    this.confirmedText = text;
    const failKey = !text && this.deviceFailedKey ? this.deviceFailedKey : 'phone_dictation_empty';
    this.release();
    if (text) this.listener.completed(text);
    else this.listener.failed(failKey);
  }

  cancel(): void {
    this.confirmedText = '';
    if (!this.active()) return;
    this.release(true);
    this.listener.cancelled();
  }

  private fail(key: string): void {
    if (!this.active()) return;
    this.release(true);
    this.listener.failed(key);
  }

  private releaseInput(): void {
    const input = this.input;
    this.input = undefined;
    if (!input) return;
    try { input.off('readData', this.read); } catch (_) {}
    input.release().catch(() => {});
  }

  private release(cancel: boolean = false): void {
    NativeDictation.current = undefined;
    clearTimeout(this.deadline);
    this.clearDeviceOnlyFinishTimer();
    this.releaseInput();
    const hub = this.hubSession;
    this.hubSession = undefined;
    if (hub && hub.isWorking()) {
      try { hub.cancel(); } catch (_) {}
    }
    const engine = this.engine;
    this.engine = undefined;
    if (cancel && engine) { try { engine.cancel(this.session); } catch (_) {} }
    if (engine) { try { engine.shutdown(); } catch (_) {} }
  }
}
