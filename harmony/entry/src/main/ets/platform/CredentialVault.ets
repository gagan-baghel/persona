import { HubAccess } from '../core/HubAccess';
import { common } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import { ScreenCredentialStore } from './ScreenCredentialStore';
import {
  readScopedAssetSecret,
  removeScopedAssetSecret,
  upsertScopedAssetSecret
} from './AssetStoreUtil';

const PREFIX: string = 'persona.harmony.device-token.v1:';

export class CredentialVault {
  private readonly context: common.Context;
  constructor(context: common.Context) { this.context = context; }

  async get(hubId: string, receiveAccess?: (access: HubAccess | undefined) => void): Promise<string | null> {
    const secret = await readScopedAssetSecret(PREFIX, hubId);
    if (!secret) return null;
    try { return HubAccess.restore(util.TextDecoder.create('utf-8', { fatal: true }).decodeToString(secret), receiveAccess); }
    catch (_) { return null; }
  }

  async put(hubId: string, token: string, access?: HubAccess): Promise<void> {
    if (!this.context) throw new Error('storage_unavailable');
    if (!token || token.length > 8192 || /[\r\n\u0000]/.test(token)) throw new Error('invalid_credential');
    const encoded = new util.TextEncoder().encodeInto(access ? access.protect(token) : token);
    await upsertScopedAssetSecret(PREFIX, hubId, encoded);
  }

  async remove(hubId: string, forgetScreenLogins: boolean = false): Promise<void> {
    try { await removeScopedAssetSecret(PREFIX, hubId); }
    finally { if (forgetScreenLogins) await ScreenCredentialStore.forgetProfile(hubId); }
  }
}
