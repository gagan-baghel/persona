// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { languagePreference } from "../../i18n";
import { devicePrefReceiver } from "./device-prefs";
import { devicePrefCallID, type DevicePrefKey, type DevicePrefReceipt, type DevicePrefRequest } from "./device-prefs-wire";
import { readSettingsScrollMode } from "./scroll-mode";

const callID = devicePrefCallID("0123456789abcdef01234567");
function command(key: DevicePrefKey, change?: DevicePrefRequest["query"]["change"]): DevicePrefRequest {
  return { type: "device_pref_request", call_id: callID, query: { key, change } };
}

function client() {
  let theme = "system";
  let textSize = "standard";
  const writeTheme = vi.fn((value: string) => { theme = value; });
  const writeTextSize = vi.fn((value: string) => { textSize = value; });
  const send = vi.fn<(value: DevicePrefReceipt) => void>();
  const followLanguage = vi.fn();
  const receive = devicePrefReceiver({
    theme: { read: () => theme, write: writeTheme },
    textSize: { read: () => textSize, write: writeTextSize },
    followLanguage,
  }, send);
  return { receive, send, writeTheme, writeTextSize, followLanguage };
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

it.each([
  ["device.theme", "system"],
  ["device.text_size", "standard"],
  ["device.language", "system"],
  ["device.settings_scroll_mode", "off"],
] as const)("reports the original default for %s on a fresh browser", (key, value) => {
  const { receive, send } = client();
  receive(command(key));
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "ok", value, default: value });
});

it("reads, changes, and resets only the requested preference", () => {
  const { receive, send, writeTheme, writeTextSize } = client();
  receive(command("device.theme"));
  expect(send).toHaveBeenLastCalledWith({
    type: "device_pref_receipt", call_id: callID, result: { status: "ok", value: "system", default: "system" },
  });
  expect(writeTheme).not.toHaveBeenCalled();
  receive(command("device.theme", { before: "system", after: "dark" }));
  receive(command("device.text_size", { before: "standard", after: "large" }));
  receive(command("device.theme", { before: "dark", after: "system" }));
  expect(send.mock.calls.slice(1).map(([r]) => r.result)).toEqual([
    { status: "ok", value: "dark" }, { status: "ok", value: "large" }, { status: "ok", value: "system" },
  ]);
  expect(writeTheme.mock.calls).toEqual([["dark"], ["system"]]);
  expect(writeTextSize.mock.calls).toEqual([["large"]]);
});

it("reports conflicts and failed read-back without echoing unsupported input", () => {
  const { receive, send, writeTheme } = client();
  receive(command("device.theme", { before: "light", after: "dark" }));
  receive(command("device.theme", { before: "system", after: "large" }));
  receive({ ...command("device.theme"), query: { key: "device.password", change: { after: "untrusted text" } } });
  expect(send.mock.calls.map(([r]) => r.result)).toEqual([{ status: "conflict" }, { status: "invalid" }, { status: "invalid" }]);
  expect(writeTheme).not.toHaveBeenCalled();
  writeTheme.mockImplementation(() => {});
  receive(command("device.theme", { before: "system", after: "dark" }));
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "unconfirmed" });
  receive({ ...command("device.theme"), call_id: "invalid" });
  expect(send).toHaveBeenCalledTimes(4);
});

it("uses the browser's scroll setting and reports storage failure", () => {
  const { receive, send } = client();
  receive(command("device.settings_scroll_mode", { before: "off", after: "on" }));
  expect(readSettingsScrollMode()).toBe(true);
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "ok", value: "on" });
  vi.spyOn(Storage.prototype, "removeItem").mockImplementationOnce(() => { throw new Error("blocked"); });
  receive(command("device.settings_scroll_mode", { before: "on", after: "off" }));
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "unconfirmed" });
  receive(command("device.settings_scroll_mode", { before: "on", after: "off" }));
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "ok", value: "off" });
  expect(localStorage.getItem("persona.settings.scroll-mode")).toBeNull();
});

it("reads back the saved language and queues its receipt before reloading", () => {
  const { receive, send, followLanguage } = client();
  receive(command("device.language", { before: "system", after: "ja" }));
  expect(languagePreference()).toBe("ja");
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "ok", value: "ja" });
  expect(followLanguage).toHaveBeenCalledOnce();
  expect(send.mock.invocationCallOrder[0]).toBeLessThan(followLanguage.mock.invocationCallOrder[0]);
});

it.each(["device.pwa_install", "device.notification_permission"] as const)("reports that %s needs a local gesture", (key) => {
  const { receive, send, writeTheme, writeTextSize, followLanguage } = client();
  receive(command(key, { before: "off", after: "on" }));
  expect(send.mock.lastCall?.[0].result).toEqual({ status: "user_gesture_required" });
  expect(writeTheme).not.toHaveBeenCalled();
  expect(writeTextSize).not.toHaveBeenCalled();
  expect(followLanguage).not.toHaveBeenCalled();
});
