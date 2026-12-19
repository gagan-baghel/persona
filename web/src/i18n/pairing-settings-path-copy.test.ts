import { describe, expect, it } from "vitest";
import en from "./locales/en/login.json";
import ja from "./locales/ja/login.json";
import zhHans from "./locales/zh-Hans/login.json";

// The sign-in page has TWO Apple paths that must not be merged again (review of #26613, round 1):
//  - the Help panel's copy-a-link flow uses `path_apple_devices`: Settings › Devices & Persona Server › Devices &
//    Pairing › Devices › Connect New Device › Browser (link creation still lives on the Devices page);
//  - the QR scan hint uses `path_apple_scan_signin`: the one-tap "Scan to sign in on the web" row on the
//    Settings root (#26595), which opens BrowserLoginSheet directly.
// Web lists Devices at the top of Settings; Android nests it under Advanced (as its app names it); the Android QR
// instruction keeps its own app's button name.
describe("Pairing and browser sign-in settings path copy", () => {
  it("names the current web Devices path in en, zh-Hans, and ja", () => {
    expect(en.path_web_devices).toBe("Settings › Devices");
    expect(zhHans.path_web_devices).toBe("设置 › 设备");
    expect(ja.path_web_devices).toBe("設定 › デバイス");
    expect(en.credential_note).toContain(en.path_web_devices);
    expect(zhHans.credential_note).toContain(zhHans.path_web_devices);
    expect(ja.credential_note).toContain(ja.path_web_devices);
  });

  it("keeps the Apple Devices path for the Help copy-a-link flow in every language", () => {
    expect(en.path_apple_devices).toBe("Settings › Devices & Persona Server › Devices & Pairing › Devices");
    expect(zhHans.path_apple_devices).toBe("设置 › 设备与 Persona 服务器 › 设备与配对 › 设备");
    expect(ja.path_apple_devices).toBe("設定 › デバイスと Persona サーバー › デバイスとペアリング › デバイス");
  });

  it("names the Apple Settings-root scanner shortcut with the canonical row title in every language", () => {
    expect(en.path_apple_scan_signin).toBe("Settings › Scan to sign in on the web");
    expect(zhHans.path_apple_scan_signin).toBe("设置 › 扫码登录网页");
    expect(ja.path_apple_scan_signin).toBe("設定 › Webログインをスキャン");
  });

  it("names the current Android path under Advanced in every language", () => {
    expect(en.path_android_devices).toBe("Settings › Advanced › Devices");
    expect(zhHans.path_android_devices).toBe("设置 › 高级 › 设备");
    expect(ja.path_android_devices).toBe("設定 › 詳細 › デバイス");
  });

  it("writes the QR hint per platform with the scan key for Apple and the Devices key for Android", () => {
    // The template still composes the two path nodes through tRich placeholders.
    for (const cat of [en, zhHans, ja]) {
      expect(cat.qr_hint).toContain("{apple}");
      expect(cat.qr_hint).toContain("{android}");
      // The old shared frame sent iPhone users to the Devices screen to choose the scanner a second time;
      // the Apple branch now opens the root shortcut directly, so that frame must be gone in every language.
      expect(cat.qr_hint).not.toContain("Devices screen");
      expect(cat.qr_hint).not.toContain("「设备」页面");
      expect(cat.qr_hint).not.toContain("「デバイス」画面");
      // The Apple placeholder is the first platform clause and precedes the Android clause.
      expect(cat.qr_hint.indexOf("{apple}")).toBeLessThan(cat.qr_hint.indexOf("{android}"));
    }
    // The Android branch still names the Android app's own scanner command (its button is unchanged).
    expect(en.qr_hint).toContain("Scan browser sign-in code");
    expect(zhHans.qr_hint).toContain("扫描网页登录码");
    expect(ja.qr_hint).toContain("ブラウザのログインコードを読み取る");
  });

  it("mentions the one-tap Apple scanner in help_scan in every language", () => {
    expect(en.help_scan).toContain(en.path_apple_scan_signin);
    expect(zhHans.help_scan).toContain(zhHans.path_apple_scan_signin);
    expect(ja.help_scan).toContain(ja.path_apple_scan_signin);
  });

  it("gives the link errors distinct, actionable copy in every language", () => {
    for (const cat of [en, zhHans, ja]) {
      expect(cat.err_link_format).toContain("https://");
      expect(cat.err_link_not_persona).not.toBe(cat.invalid_link);
      expect(cat.invalid_link.length).toBeGreaterThan(20);
    }
  });
});
