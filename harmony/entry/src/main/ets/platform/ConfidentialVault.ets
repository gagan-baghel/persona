import { common } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import type { BusinessError, Callback, ErrorCallback } from '@kit.BasicServicesKit';
import { confidentialSpace } from '@kit.ConfidentialSpaceKit';
import { redactSecretsForLocalInference } from '../core/LocalRagEngine';
import type { SecretRedactionResult } from '../core/LocalRagEngine';
import {
  isAssetStoreCapabilityAvailable,
  readScopedAssetSecret,
  removeScopedAssetSecret,
  upsertScopedAssetSecret
} from './AssetStoreUtil';

const RAG_VAULT_PREFIX: string = 'persona.harmony.rag-vault.v1:';
const ENCLAVE_RUN_TIMEOUT_MS: number = 4000; // Hardware Confidential Space max runtime is 5s.
const MAX_ENCLAVE_APP_PATH_LEN: number = 256;
const MAX_ENCLAVE_PAYLOAD_BYTES: number = 1024 * 1024;

export type ConfidentialVaultMode = 'confidential_enclave' | 'asset_store_fallback';

export interface ConfidentialVaultStatus {
  readonly capability: string;
  readonly capabilitySupported: boolean;
  readonly enclaveAppConfigured: boolean;
  readonly assetStoreReady: boolean;
  readonly mode: ConfidentialVaultMode;
  readonly lastProbeError: string;
}

export interface ConfidentialRedactionResult extends SecretRedactionResult {
  readonly mode: ConfidentialVaultMode;
  readonly enclaveUsed: boolean;
  readonly fallbackReason: string;
}

export interface ConfidentialSpaceHandleLike {
  stop(): void;
  sendData(data: Uint8Array): Promise<void>;
  onReceiveData(callback: Callback<Uint8Array>): void;
  offReceiveData(callback?: Callback<Uint8Array>): void;
  onReceiveDataError(callback: ErrorCallback<BusinessError<confidentialSpace.DataAppErrorInfo>>): void;
  offReceiveDataError(callback?: ErrorCallback<BusinessError<confidentialSpace.DataAppErrorInfo>>): void;
}

export type ConfidentialSpaceRunner = (appPath: string, argv: string[]) => Promise<ConfidentialSpaceHandleLike>;

let testCapabilityOverride: ((syscap: string) => boolean) | undefined = undefined;
let testEnclaveRunner: ConfidentialSpaceRunner | undefined = undefined;

export function setConfidentialVaultProbeForTest(probe?: (syscap: string) => boolean): void {
  testCapabilityOverride = probe;
}

export function setConfidentialSpaceRunnerForTest(runner?: ConfidentialSpaceRunner): void {
  testEnclaveRunner = runner;
}

function checkSysCap(syscap: string): boolean {
  if (testCapabilityOverride) {
    try {
      return testCapabilityOverride(syscap);
    } catch (_) {
      return false;
    }
  }
  try {
    return typeof canIUse === 'function' ? canIUse(syscap) : false;
  } catch (_) {
    return false;
  }
}

function formatErrorMessage(error: Object | undefined | null): string {
  if (!error) return 'unknown_error';
  const rec = error as Record<string, Object>;
  const code = rec['code'];
  const msg = rec['message'];
  if (typeof code === 'number' && typeof msg === 'string' && msg) {
    return `${code}:${msg}`;
  }
  if (typeof msg === 'string' && msg) return msg;
  if (typeof code === 'number') return String(code);
  return 'enclave_error';
}

export class ConfidentialVault {
  private readonly context: common.Context | undefined;
  private enclaveAppPath: string = '';
  private lastProbeError: string = '';

  constructor(context?: common.Context, enclaveAppPath: string = '') {
    this.context = context;
    this.setEnclaveAppPath(enclaveAppPath);
  }

  setEnclaveAppPath(path: string): void {
    const clean = (path || '').trim();
    if (!clean || clean.length > MAX_ENCLAVE_APP_PATH_LEN || !clean.startsWith('/')) {
      this.enclaveAppPath = '';
      return;
    }
    this.enclaveAppPath = clean;
  }

  probeCapability(): ConfidentialVaultStatus {
    const syscap = 'SystemCapability.Security.ConfidentialSpace';
    const capabilitySupported = checkSysCap(syscap);
    const enclaveAppConfigured = this.enclaveAppPath.length > 0;
    const assetStoreReady = isAssetStoreCapabilityAvailable();
    const enclaveActive = capabilitySupported && (enclaveAppConfigured || testEnclaveRunner !== undefined);
    return {
      capability: syscap,
      capabilitySupported,
      enclaveAppConfigured,
      assetStoreReady,
      mode: enclaveActive ? 'confidential_enclave' : 'asset_store_fallback',
      lastProbeError: this.lastProbeError
    };
  }

  async getSecret(hubId: string): Promise<string | null> {
    const secret = await readScopedAssetSecret(RAG_VAULT_PREFIX, hubId);
    if (!secret) return null;
    try {
      return util.TextDecoder.create('utf-8', { fatal: true }).decodeToString(secret);
    } catch (_) {
      return null;
    }
  }

  async putSecret(hubId: string, secretValue: string): Promise<void> {
    if (!this.context) throw new Error('storage_unavailable');
    if (!secretValue || secretValue.length > 8192 || /[\r\n\u0000]/.test(secretValue)) {
      throw new Error('invalid_credential');
    }
    const encoded = new util.TextEncoder().encodeInto(secretValue);
    await upsertScopedAssetSecret(RAG_VAULT_PREFIX, hubId, encoded);
  }

  async ensureProtectionKey(hubId: string): Promise<string> {
    if (!this.context) return '';
    const existing = await this.getSecret(hubId);
    if (existing) return existing;
    return this.rotateProtectionKey(hubId);
  }

  async rotateProtectionKey(hubId: string): Promise<string> {
    if (!this.context) throw new Error('storage_unavailable');
    const generated = util.generateRandomUUID(true);
    await this.putSecret(hubId, generated);
    return generated;
  }

  async remove(hubId: string): Promise<void> {
    const clean = (hubId || '').trim();
    if (!clean) return;
    await removeScopedAssetSecret(RAG_VAULT_PREFIX, clean);
  }

  private async runEnclaveRedaction(hubId: string, text: string): Promise<string> {
    const appPath = this.enclaveAppPath || '/data/storage/el1/bundle/enclave_redact.bin';
    const runner: ConfidentialSpaceRunner = testEnclaveRunner
      ? testEnclaveRunner
      : (path: string, argv: string[]): Promise<ConfidentialSpaceHandleLike> =>
        confidentialSpace.runApp(path, argv) as Promise<ConfidentialSpaceHandleLike>;

    const encoder = new util.TextEncoder();
    const payload = encoder.encodeInto(text);
    if (payload.byteLength > MAX_ENCLAVE_PAYLOAD_BYTES) {
      throw new Error('payload_too_large');
    }

    const handle = await runner(appPath, ['redact', hubId || 'default']);
    let timerId: number = -1;
    let dataHandler: Callback<Uint8Array> | undefined = undefined;
    let errHandler: ErrorCallback<BusinessError<confidentialSpace.DataAppErrorInfo>> | undefined = undefined;

    try {
      const outputBytes = await new Promise<Uint8Array>((resolve, reject) => {
        let settled = false;
        const finishResolve = (bytes: Uint8Array): void => {
          if (settled) return;
          settled = true;
          if (timerId >= 0) {
            clearTimeout(timerId);
            timerId = -1;
          }
          resolve(bytes);
        };
        const finishReject = (err: Error): void => {
          if (settled) return;
          settled = true;
          if (timerId >= 0) {
            clearTimeout(timerId);
            timerId = -1;
          }
          reject(err);
        };

        dataHandler = (received: Uint8Array): void => {
          finishResolve(received);
        };
        errHandler = (err: BusinessError<confidentialSpace.DataAppErrorInfo>): void => {
          finishReject(new Error(formatErrorMessage(err)));
        };

        handle.onReceiveData(dataHandler);
        handle.onReceiveDataError(errHandler);
        timerId = setTimeout(() => {
          finishReject(new Error('confidential_space_timeout'));
        }, ENCLAVE_RUN_TIMEOUT_MS) as Object as number;

        handle.sendData(payload).catch((err: Object) => {
          finishReject(new Error(formatErrorMessage(err)));
        });
      });

      const decoder = util.TextDecoder.create('utf-8', { fatal: false });
      return decoder.decodeToString(outputBytes);
    } finally {
      if (timerId >= 0) clearTimeout(timerId);
      try { handle.offReceiveData(dataHandler); } catch (_) {}
      try { handle.offReceiveDataError(errHandler); } catch (_) {}
      try { handle.stop(); } catch (_) {}
    }
  }

  async redactForLocalInference(hubId: string, text: string): Promise<ConfidentialRedactionResult> {
    const input = typeof text === 'string' ? text : '';
    const status = this.probeCapability();
    if (!input) {
      return {
        redactedText: '',
        redactionCount: 0,
        categories: [],
        mode: status.mode,
        enclaveUsed: false,
        fallbackReason: status.mode === 'asset_store_fallback' ? 'syscap_or_enclave_unavailable' : ''
      };
    }

    if (status.mode === 'confidential_enclave') {
      try {
        const enclaveOutput = await this.runEnclaveRedaction(hubId, input);
        const scrubbed = redactSecretsForLocalInference(enclaveOutput);
        this.lastProbeError = '';
        return {
          redactedText: scrubbed.redactedText,
          redactionCount: scrubbed.redactionCount + (enclaveOutput !== input && scrubbed.redactionCount === 0 ? 1 : 0),
          categories: scrubbed.categories.length > 0 ? scrubbed.categories : (enclaveOutput !== input ? ['enclave'] : []),
          mode: 'confidential_enclave',
          enclaveUsed: true,
          fallbackReason: ''
        };
      } catch (err) {
        this.lastProbeError = formatErrorMessage(err as Object);
        const localFallback = redactSecretsForLocalInference(input);
        return {
          redactedText: localFallback.redactedText,
          redactionCount: localFallback.redactionCount,
          categories: localFallback.categories,
          mode: 'asset_store_fallback',
          enclaveUsed: false,
          fallbackReason: this.lastProbeError
        };
      }
    }

    const localFallback = redactSecretsForLocalInference(input);
    return {
      redactedText: localFallback.redactedText,
      redactionCount: localFallback.redactionCount,
      categories: localFallback.categories,
      mode: 'asset_store_fallback',
      enclaveUsed: false,
      fallbackReason: status.capabilitySupported ? 'enclave_binary_unconfigured' : 'confidential_space_unavailable'
    };
  }
}
