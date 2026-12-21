/**
 * Pure wire contract, framing, transcript joining, and dual-engine arbitration for
 * held-mic dictation on the hub speech service (`#33330`, `GET /api/v1/assistant/dictation`).
 * Mirrors `apple/Persona/Voice/HubDictationWire.swift` with ArkTS strict-mode types.
 */

export const HUB_DICTATION_PATH: string = '/api/v1/assistant/dictation';
export const HUB_DICTATION_SAMPLE_RATE: number = 16000;
/** 100 ms of mono 16 kHz PCM16 little-endian audio. */
export const HUB_DICTATION_FRAME_BYTES: number = (HUB_DICTATION_SAMPLE_RATE / 10) * 2;
/** Hub WebSocket read limit (64 KiB). */
export const HUB_DICTATION_FRAME_MOST: number = 64 << 10;
/** Maximum audio sent in one session (5 minutes, matching hub limit). */
export const HUB_DICTATION_SESSION_MOST: number = 5 * 60 * HUB_DICTATION_SAMPLE_RATE * 2;
/** Pre-`ready` audio cap (10 seconds); excess is dropped while on-device recognition still listens. */
export const HUB_DICTATION_BACKLOG_MOST: number = 10 * HUB_DICTATION_SAMPLE_RATE * 2;
export const HUB_DICTATION_READY_WAIT_MS: number = 5000;
export const HUB_DICTATION_FINAL_WAIT_MS: number = 6000;

/** No `lang` field so the hub speech service keeps automatic mixed-language detection. */
export const HUB_DICTATION_START: string = '{"type":"start"}';
export const HUB_DICTATION_STOP: string = '{"type":"stop"}';
export const HUB_DICTATION_CANCEL: string = '{"type":"cancel"}';

export type HubDictationEventKind = 'ready' | 'interim' | 'sentence' | 'done' | 'error' | 'other';

export interface HubDictationEvent {
  readonly kind: HubDictationEventKind;
  readonly text: string;
  readonly code: string;
}

export function isHubDictationAvailable(mode: string, ready: boolean): boolean {
  const clean = (mode || '').trim();
  return clean.length > 0 && clean !== 'device' && ready === true;
}

export function parseHubDictationEvent(raw: string): HubDictationEvent {
  let parsed: Object | null = null;
  try {
    parsed = JSON.parse(raw) as Object;
  } catch (_) {
    return { kind: 'other', text: '', code: '' };
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { kind: 'other', text: '', code: '' };
  }
  const rec = parsed as Record<string, Object>;
  const typeVal = typeof rec['type'] === 'string' ? (rec['type'] as string) : '';
  const textVal = typeof rec['text'] === 'string' ? (rec['text'] as string) : '';
  const codeVal = typeof rec['code'] === 'string' ? (rec['code'] as string).trim() : '';
  switch (typeVal) {
    case 'ready':
      return { kind: 'ready', text: '', code: '' };
    case 'interim':
      return { kind: 'interim', text: textVal, code: '' };
    case 'sentence':
      return { kind: 'sentence', text: textVal, code: '' };
    case 'done':
      return { kind: 'done', text: '', code: '' };
    case 'error':
      return { kind: 'error', text: '', code: codeVal || 'upstream_failed' };
    default:
      return { kind: 'other', text: '', code: '' };
  }
}

function isAsciiAlphaNum(ch: string): boolean {
  if (ch.length !== 1) return false;
  const code = ch.charCodeAt(0);
  return (code >= 48 && code <= 57) || (code >= 65 && code <= 90) || (code >= 97 && code <= 122);
}

/** Joins two transcript chunks, adding a space only between adjacent ASCII letters/digits. */
export function joinHubTranscript(a: string, b: string): string {
  if (!a) return b;
  if (!b) return a;
  const sep = isAsciiAlphaNum(a.charAt(a.length - 1)) && isAsciiAlphaNum(b.charAt(0)) ? ' ' : '';
  return a + sep + b;
}

export class HubDictationTranscript {
  private committedText: string = '';
  private interimText: string = '';

  text(): string {
    return joinHubTranscript(this.committedText, this.interimText);
  }

  committed(): string {
    return this.committedText;
  }

  interim(): string {
    return this.interimText;
  }

  take(event: HubDictationEvent): boolean {
    const before = this.text();
    if (event.kind === 'interim') {
      this.interimText = event.text.trim();
    } else if (event.kind === 'sentence') {
      const clean = event.text.trim();
      if (clean.length > 0) {
        this.committedText = joinHubTranscript(this.committedText, clean);
      }
      this.interimText = '';
    } else {
      return false;
    }
    return this.text() !== before;
  }

  reset(): void {
    this.committedText = '';
    this.interimText = '';
  }
}

/** While listening: show the hub's words once it has any and is still working; otherwise show the device's. */
export function chooseShownDictation(hub: string, hubWorking: boolean, device: string): string {
  return hubWorking && hub.length > 0 ? hub : device;
}

/**
 * Once stopped: keep the hub's words when it finished (`done`) with text; otherwise keep the device's.
 * When the hub failed and the device heard nothing, allow only already-confirmed `sentence` text
 * (`hubCommitted`), never unconfirmed `interim` hypotheses.
 */
export function chooseKeptDictation(
  hub: string,
  hubFinished: boolean,
  device: string,
  hubCommitted: string = ''
): string {
  const cleanHub = hub.trim();
  if (hubFinished && cleanHub.length > 0) return cleanHub;
  if (device.trim().length > 0) return device;
  return hubCommitted.trim();
}

/**
 * Buffers PCM16 audio before the hub reports `ready` (capped at `HUB_DICTATION_BACKLOG_MOST`),
 * flushes it in large even-aligned frames (<= 64 KiB), then emits 100 ms frames up to 5 minutes.
 */
export class HubDictationFrames {
  private chunks: Uint8Array[] = [];
  private headOffset: number = 0;
  private pendingBytes: number = 0;
  private openFlag: boolean = false;
  private sentTotal: number = 0;

  isOpen(): boolean {
    return this.openFlag;
  }

  sentBytes(): number {
    return this.sentTotal;
  }

  clear(): void {
    this.chunks = [];
    this.headOffset = 0;
    this.pendingBytes = 0;
  }

  take(pcm: Uint8Array): Uint8Array[] {
    if (pcm.length === 0 || this.sentTotal >= HUB_DICTATION_SESSION_MOST) return [];
    if (!this.openFlag) {
      const room = HUB_DICTATION_BACKLOG_MOST - this.pendingBytes;
      if (room > 0) {
        const takeLen = Math.min(room, pcm.length);
        this.appendBytes(pcm.subarray(0, takeLen));
      }
      return [];
    }
    this.appendBytes(pcm);
    return this.cut(HUB_DICTATION_FRAME_BYTES, false);
  }

  open(): Uint8Array[] {
    if (this.openFlag) return [];
    this.openFlag = true;
    return this.cut(HUB_DICTATION_FRAME_MOST, true);
  }

  drain(): Uint8Array[] {
    if (!this.openFlag) return [];
    return this.cut(HUB_DICTATION_FRAME_BYTES, true);
  }

  private appendBytes(slice: Uint8Array): void {
    const copy = new Uint8Array(slice.length);
    copy.set(slice);
    this.chunks.push(copy);
    this.pendingBytes += copy.length;
  }

  private dequeueBytes(count: number): Uint8Array {
    const out = new Uint8Array(count);
    let written = 0;
    while (written < count && this.chunks.length > 0) {
      const head = this.chunks[0];
      const available = head.length - this.headOffset;
      const take = Math.min(count - written, available);
      out.set(head.subarray(this.headOffset, this.headOffset + take), written);
      written += take;
      this.headOffset += take;
      this.pendingBytes -= take;
      if (this.headOffset >= head.length) {
        this.chunks.shift();
        this.headOffset = 0;
      }
    }
    return out;
  }

  private cut(size: number, all: boolean): Uint8Array[] {
    const out: Uint8Array[] = [];
    const minNeeded = all ? 2 : size;
    while (this.pendingBytes >= minNeeded) {
      const room = HUB_DICTATION_SESSION_MOST - this.sentTotal;
      if (room < 2) {
        this.clear();
        break;
      }
      let n = Math.min(size, this.pendingBytes, room);
      n -= n % 2; // Whole PCM16 samples only: hub rejects odd frame lengths.
      if (n < 2) break;
      const frame = this.dequeueBytes(n);
      this.sentTotal += n;
      out.push(frame);
    }
    return out;
  }
}
