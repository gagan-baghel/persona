import { userAuth } from '@kit.UserAuthenticationKit';

export interface BiometricAuthResult {
  readonly authenticated: boolean;
  readonly reason: string;
}

type BiometricHandler = (title: string) => Promise<BiometricAuthResult>;

/**
 * Device biometric / PIN authentication guard for One-Tap Unlock (`@kit.UserAuthenticationKit`).
 * Safely guarded with `canIUse` + `try/catch` and an injectable test hook so headless/simulator
 * or Node host runs never crash.
 */
export class ScreenBiometricAuth {
  private static overrideHandler: BiometricHandler | undefined = undefined;

  static setTestHandler(handler: BiometricHandler | undefined): void {
    ScreenBiometricAuth.overrideHandler = handler;
  }

  static isAvailable(): boolean {
    if (ScreenBiometricAuth.overrideHandler) return true;
    try {
      if (typeof canIUse === 'function' && !canIUse('SystemCapability.UserIAM.UserAuth.Core')) {
        return false;
      }
      userAuth.getAvailableStatus(userAuth.UserAuthType.PIN, userAuth.AuthTrustLevel.ATL1);
      return true;
    } catch (_) {
      try {
        userAuth.getAvailableStatus(userAuth.UserAuthType.FACE, userAuth.AuthTrustLevel.ATL2);
        return true;
      } catch (_e) {
        try {
          userAuth.getAvailableStatus(userAuth.UserAuthType.FINGERPRINT, userAuth.AuthTrustLevel.ATL2);
          return true;
        } catch (_f) {
          return false;
        }
      }
    }
  }

  static async authenticate(title: string): Promise<BiometricAuthResult> {
    if (ScreenBiometricAuth.overrideHandler) {
      return ScreenBiometricAuth.overrideHandler(title);
    }
    try {
      if (typeof canIUse === 'function' && !canIUse('SystemCapability.UserIAM.UserAuth.Core')) {
        return { authenticated: false, reason: 'unavailable' };
      }
      const challenge = new Uint8Array(16);
      for (let i = 0; i < challenge.length; i++) {
        challenge[i] = Math.floor(Math.random() * 256);
      }
      const authTypes: userAuth.UserAuthType[] = [];
      for (const candidate of [userAuth.UserAuthType.FACE, userAuth.UserAuthType.FINGERPRINT, userAuth.UserAuthType.PIN]) {
        try {
          userAuth.getAvailableStatus(candidate, userAuth.AuthTrustLevel.ATL1);
          authTypes.push(candidate);
        } catch (_) { /* Not enrolled or unavailable on this device. */ }
      }
      if (authTypes.length === 0) {
        return { authenticated: false, reason: 'not_enrolled' };
      }
      const authParam: userAuth.AuthParam = {
        challenge: challenge,
        authType: authTypes,
        authTrustLevel: userAuth.AuthTrustLevel.ATL1
      };
      const widgetParam: userAuth.WidgetParam = {
        title: (title || 'Verify to unlock').slice(0, 120)
      };
      const instance: userAuth.UserAuthInstance = userAuth.getUserAuthInstance(authParam, widgetParam);
      return await new Promise<BiometricAuthResult>((resolve): void => {
        let settled = false;
        const finish = (ok: boolean, reason: string): void => {
          if (settled) return;
          settled = true;
          try { instance.off('result'); } catch (_) { /* ignore */ }
          resolve({ authenticated: ok, reason });
        };
        try {
          instance.on('result', {
            onResult(result: userAuth.UserAuthResult): void {
              if (result.result === userAuth.UserAuthResultCode.SUCCESS) {
                finish(true, 'ok');
              } else if (result.result === userAuth.UserAuthResultCode.CANCELED ||
                result.result === userAuth.UserAuthResultCode.CANCELED_FROM_WIDGET) {
                finish(false, 'canceled');
              } else {
                finish(false, 'failed');
              }
            }
          });
          instance.start();
        } catch (_) {
          finish(false, 'unavailable');
        }
      });
    } catch (_) {
      return { authenticated: false, reason: 'unavailable' };
    }
  }
}
