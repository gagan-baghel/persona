import { pushService } from '@kit.PushKit';
import type { pushCommon } from '@kit.PushKit';
import type { UIAbility } from '@kit.AbilityKit';
import { buildPushKitDiagnosticsSnapshot } from '../core/PushKitDiagnostics';
import type { PushKitDiagnosticsSnapshot } from '../core/PushKitDiagnostics';
import {
  extractMeetingGuardRecordingId,
  extractPushNotificationCategory
} from '../core/MeetingGuard';

export type PushChannelType = 'DEFAULT' | 'IM' | 'VoIP' | 'BACKGROUND';

export interface ParsedPushMessage {
  channel: PushChannelType;
  kind: string;
  rawData: string;
  title: string;
  body: string;
  profile: string;
  manager: string;
  machine: string;
  session: string;
  fleet: Record<string, Object> | undefined;
  category?: string;
  recordingId?: string;
  relatedKey?: string;
  link?: string;
}

export interface PushKitCallbacks {
  registerToken?: (token: string) => Promise<boolean>;
  onRegistrationChange?: (registered: boolean, token: string) => void;
  onMessage?: (message: ParsedPushMessage) => void;
}

const MAX_PUSH_DATA_BYTES: number = 64 * 1024;
const CHANNELS: PushChannelType[] = ['IM', 'VoIP', 'BACKGROUND', 'DEFAULT'];

function readStringField(obj: Record<string, Object>, key: string): string {
  const value = obj[key];
  return typeof value === 'string' ? value : '';
}

function readObjectField(obj: Record<string, Object>, key: string): Record<string, Object> | undefined {
  const value = obj[key];
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, Object> : undefined;
}

export function parsePushPayload(channel: PushChannelType, payload: pushCommon.PushPayload | undefined): ParsedPushMessage {
  const raw = typeof payload?.data === 'string' ? payload.data.slice(0, MAX_PUSH_DATA_BYTES) : '';
  let parsed: Record<string, Object> = {};
  if (raw.trim().startsWith('{')) {
    try {
      const value = JSON.parse(raw) as Object;
      if (value && typeof value === 'object' && !Array.isArray(value)) {
        parsed = value as Record<string, Object>;
      }
    } catch (_) {}
  }
  const nestedData = readObjectField(parsed, 'data') || parsed;
  const fleet = readObjectField(parsed, 'fleet') || readObjectField(nestedData, 'fleet');
  const kind = readStringField(parsed, 'type') || readStringField(nestedData, 'type') || (fleet ? 'fleet' : channel.toLowerCase());
  const category = extractPushNotificationCategory(parsed);
  const recordingId = extractMeetingGuardRecordingId(parsed);
  const relatedKey = readStringField(parsed, 'related_key') || readStringField(nestedData, 'related_key');
  const link = readStringField(parsed, 'link') || readStringField(nestedData, 'link');
  return {
    channel: channel,
    kind: kind,
    rawData: raw,
    title: readStringField(parsed, 'title') || readStringField(nestedData, 'title'),
    body: readStringField(parsed, 'body') || readStringField(nestedData, 'body') || readStringField(nestedData, 'text'),
    profile: readStringField(parsed, 'profile') || readStringField(nestedData, 'profile'),
    manager: readStringField(parsed, 'manager') || readStringField(nestedData, 'manager'),
    machine: readStringField(parsed, 'machine') || readStringField(nestedData, 'machine') || readStringField(nestedData, 'machine_id'),
    session: readStringField(parsed, 'session') || readStringField(nestedData, 'session') || readStringField(nestedData, 'session_id'),
    fleet: fleet,
    category: category || undefined,
    recordingId: recordingId || undefined,
    relatedKey: relatedKey || undefined,
    link: link || undefined
  };
}

/**
 * Integrates HarmonyOS `@kit.PushKit` (`pushService.getToken`, `tokenUpdate`, and `receiveMessage`
 * for `IM`, `VoIP`, `BACKGROUND`, and `DEFAULT` channels).
 * Gracefully falls back (`registered = false`) on unsigned or emulator builds where Push Kit tokens
 * cannot be provisioned, so `ClientModel.hasPushRoute()` remains accurate and safe.
 */
@ObservedV2
export class NativePushKit {
  @Trace token: string = '';
  @Trace registered: boolean = false;
  @Trace status: string = 'idle';
  @Trace messageCount: number = 0;
  @Trace lastCheckedAtMs: number = 0;

  private callbacks: PushKitCallbacks | undefined;
  private tokenListener: ((token: string) => void) | undefined;
  private initialized: boolean = false;

  async initialize(ability: UIAbility, callbacks?: PushKitCallbacks): Promise<boolean> {
    this.callbacks = callbacks;
    if (!this.initialized) {
      this.initialized = true;
      this.registerMessageReceivers(ability);
      this.registerTokenUpdates(ability);
    }
    return this.refreshToken();
  }

  async refreshToken(): Promise<boolean> {
    this.lastCheckedAtMs = Date.now();
    try {
      const raw = await pushService.getToken();
      const token = typeof raw === 'string' ? raw.trim() : '';
      if (!token) {
        this.setUnavailable();
        return false;
      }
      return await this.applyToken(token);
    } catch (_) {
      this.setUnavailable();
      return false;
    }
  }

  /**
   * On-demand local PushKit token inspection for Diagnostics UI.
   * Calls `pushService.getToken()` locally and updates local diagnostics state only:
   * never forwards the raw token to Hub and never logs it.
   */
  async inspectToken(): Promise<PushKitDiagnosticsSnapshot> {
    this.lastCheckedAtMs = Date.now();
    try {
      const raw = await pushService.getToken();
      const next = typeof raw === 'string' ? raw.trim() : '';
      if (!next) {
        if (!this.token && !this.registered) {
          this.token = '';
          this.registered = false;
          this.status = 'unavailable';
        } else {
          this.status = this.registered ? 'registered' : 'token_ready';
        }
      } else if (next !== this.token) {
        const wasRegistered = this.registered;
        this.token = next;
        this.registered = false;
        this.status = 'token_ready';
        if (wasRegistered) {
          try {
            this.callbacks?.onRegistrationChange?.(false, next);
          } catch (_) {}
        }
      } else {
        this.status = this.registered ? 'registered' : 'token_ready';
      }
    } catch (_) {
      if (!this.token && !this.registered) {
        this.token = '';
        this.registered = false;
        this.status = 'unavailable';
      } else {
        this.status = this.registered ? 'registered' : 'token_ready';
      }
    }
    return this.diagnosticsSnapshot();
  }

  diagnosticsSnapshot(): PushKitDiagnosticsSnapshot {
    return buildPushKitDiagnosticsSnapshot({
      status: this.status,
      registered: this.registered,
      token: this.token,
      lastCheckedAtMs: this.lastCheckedAtMs,
      messageCount: this.messageCount
    });
  }

  /** Returns the local PushKit token ONLY for explicit user-initiated clipboard copy. */
  getTokenForCopy(): string {
    return typeof this.token === 'string' ? this.token.trim() : '';
  }

  /**
   * Binds a Hub push-token registration handler after a Hub profile connects.
   * Only when `registerToken(token)` resolves `true` does `registered` become `true`.
   */
  async registerWithHub(registerToken: (token: string) => Promise<boolean>): Promise<boolean> {
    if (!this.callbacks) this.callbacks = {};
    this.callbacks.registerToken = registerToken;
    if (!this.token) return false;
    return this.applyToken(this.token);
  }

  private async applyToken(token: string): Promise<boolean> {
    this.token = token;
    this.status = 'token_ready';
    let registered = false;
    if (this.callbacks?.registerToken) {
      try {
        registered = (await this.callbacks.registerToken(token)) === true;
      } catch (_) {
        registered = false;
      }
    }
    this.registered = registered;
    this.status = registered ? 'registered' : 'token_ready';
    try {
      this.callbacks?.onRegistrationChange?.(registered, token);
    } catch (_) {}
    return registered;
  }

  private setUnavailable(): void {
    this.token = '';
    this.registered = false;
    this.status = 'unavailable';
    try {
      this.callbacks?.onRegistrationChange?.(false, '');
    } catch (_) {}
  }

  private registerTokenUpdates(ability: UIAbility): void {
    try {
      const listener = (nextToken: string): void => {
        const trimmed = typeof nextToken === 'string' ? nextToken.trim() : '';
        if (!trimmed) {
          this.setUnavailable();
          return;
        }
        this.applyToken(trimmed).catch(() => {});
      };
      this.tokenListener = listener;
      pushService.on('tokenUpdate', ability, listener);
    } catch (_) {
      this.tokenListener = undefined;
    }
  }

  private registerMessageReceivers(ability: UIAbility): void {
    for (const channel of CHANNELS) {
      try {
        pushService.receiveMessage(channel, ability, (payload: pushCommon.PushPayload): void => {
          this.handleIncoming(channel, payload);
        });
      } catch (_) {
        // Channel unsupported or entitlement missing on this build — skip cleanly.
      }
    }
  }

  /** Public for deterministic host testing of PushKit message dispatch. */
  handleIncoming(channel: PushChannelType, payload: pushCommon.PushPayload | undefined): ParsedPushMessage {
    const parsed = parsePushPayload(channel, payload);
    this.messageCount++;
    try {
      this.callbacks?.onMessage?.(parsed);
    } catch (_) {}
    return parsed;
  }

  shutdown(): void {
    this.initialized = false;
    if (this.tokenListener) {
      const listener = this.tokenListener;
      this.tokenListener = undefined;
      try {
        pushService.off('tokenUpdate', listener);
      } catch (_) {}
    }
    this.callbacks = undefined;
  }
}

export const nativePushKit: NativePushKit = new NativePushKit();
