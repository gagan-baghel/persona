import {
  AbilityConstant,
  ShareExtensionAbility,
  UIExtensionContentSession,
  Want
} from '@kit.AbilityKit';
import { systemShare } from '@kit.ShareKit';
import type { ShareRecordInput } from '../core/SharePayload';
import { normalizeShareExtensionPayload } from '../core/ShareExtensionFlow';
import { Strings } from '../design/Strings';
import { Wire } from '../models/Wire';
import { ShareLaunchBridge } from '../platform/ShareExtensionPreFill';

/**
 * Out-of-process headless ShareExtensionAbility registered for HarmonyOS system share panel.
 * Normalizes incoming Want / ShareKit records into bounded LocalStorage state and loads
 * `pages/ShareSheetPage`. Never auto-sends on receive or extension creation.
 */
export default class PersonaShareExtensionAbility extends ShareExtensionAbility {
  private destroyed: boolean = false;
  private sessionBridges: Map<UIExtensionContentSession, ShareLaunchBridge> = new Map();

  onCreate(_launchParam: AbilityConstant.LaunchParam): void {
    this.destroyed = false;
    Strings.bind(this.context.resourceManager);
  }

  onSessionCreate(want: Want, session: UIExtensionContentSession): void {
    Strings.bind(this.context.resourceManager);
    const params = Wire.record(want?.parameters);
    const fallbackUri = want?.uri || '';
    const initialPayload = normalizeShareExtensionPayload([], fallbackUri, params);

    const bridge = new ShareLaunchBridge();
    bridge.payloadJson = JSON.stringify(initialPayload);
    this.sessionBridges.set(session, bridge);

    const storage = new LocalStorage();
    storage.setOrCreate('shareLaunchBridge', bridge);
    storage.setOrCreate('shareSession', session);
    storage.setOrCreate('sharePayloadJson', bridge.payloadJson);
    session.loadContent('pages/ShareSheetPage', storage);

    let hasSystemShare = false;
    try {
      hasSystemShare = canIUse('SystemCapability.Collaboration.SystemShare');
    } catch (_) {
      hasSystemShare = false;
    }

    if (hasSystemShare && want) {
      systemShare.getSharedData(want).then((sharedData: systemShare.SharedData): void => {
        if (this.destroyed || bridge.disposed) return;
        const rawRecords = sharedData.getRecords();
        const records: ShareRecordInput[] = [];
        for (let i = 0; i < rawRecords.length; i++) {
          const item = rawRecords[i];
          records.push({
            utd: item.utd,
            content: item.content,
            uri: item.uri,
            title: item.title,
            description: item.description
          });
        }
        const resolved = normalizeShareExtensionPayload(records, fallbackUri, params);
        const resolvedJson = JSON.stringify(resolved);
        storage.setOrCreate('sharePayloadJson', resolvedJson);
        bridge.publish(resolvedJson);
      }).catch((): void => {
        // Fallback Want parameters/URI already staged above.
      });
    }
  }

  onSessionDestroy(session: UIExtensionContentSession): void {
    const bridge = this.sessionBridges.get(session);
    if (bridge) {
      bridge.disposed = true;
      bridge.unsubscribe();
      this.sessionBridges.delete(session);
    }
  }

  onDestroy(): void {
    this.destroyed = true;
    this.sessionBridges.forEach((bridge: ShareLaunchBridge): void => {
      bridge.disposed = true;
      bridge.unsubscribe();
    });
    this.sessionBridges.clear();
  }
}
