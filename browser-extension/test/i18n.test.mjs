import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const locales = ["en", "zh_CN", "ja"];

test("each locale tells users which part of Persona to update, including on sign-out", () => {
  const targets = {
    en: ["browser extension", "server"],
    zh_CN: ["浏览器扩展", "服务端"],
    ja: ["ブラウザ拡張機能", "サーバー"],
  };
  for (const loc of locales) {
    const messages = JSON.parse(readFileSync(join(root, "_locales", loc, "messages.json"), "utf8"));
    const [extension, server] = targets[loc];
    assert.ok(messages.errorUpdateExtension.message.includes(extension), loc);
    assert.ok(messages.errorUpdateServer.message.includes(server), loc);
    assert.ok(messages.popupSignOutUpgrade.message.includes("$UPDATE$"), loc);
    assert.equal(messages.popupSignOutUpgrade.placeholders.update.content, "$1");
  }
});

test("all browser extension locales (en, zh_CN, ja) define the exact same non-empty keys", () => {
  const loaded = Object.fromEntries(
    locales.map((loc) => [loc, JSON.parse(readFileSync(join(root, "_locales", loc, "messages.json"), "utf8"))]),
  );
  const enKeys = Object.keys(loaded.en).sort();
  assert.ok(enKeys.length > 0);
  const popup = readFileSync(join(root, "popup.html"), "utf8");
  for (const [, key] of popup.matchAll(/data-i18n="([^"]+)"/g)) {
    assert.ok(loaded.en[key], `popup label ${key} needs a translation`);
  }
  for (const loc of locales) {
    const keys = Object.keys(loaded[loc]).sort();
    assert.deepEqual(keys, enKeys, `locale ${loc} keys differ from en`);
    for (const k of keys) {
      assert.equal(typeof loaded[loc][k]?.message, "string", `${loc}.${k} missing message`);
      assert.ok(loaded[loc][k].message.trim().length > 0, `${loc}.${k} message is empty`);
    }
  }
});

test("every content.js built-in fallback i18n key is shipped and translated in all locales", () => {
  // The in-file I18N_FALLBACK_EN map keeps old invalidated tabs readable, but a
  // key that exists only there renders English even after i18n comes back. Pin
  // that every fallback key also exists (non-empty) in all three message files;
  // the parity test above only compares keys already present in messages.json.
  const content = readFileSync(join(root, "content.js"), "utf8");
  const mapStart = content.indexOf("I18N_FALLBACK_EN = {");
  assert.ok(mapStart >= 0, "I18N_FALLBACK_EN map must exist");
  const mapBody = content.slice(mapStart, content.indexOf("};", mapStart));
  const fallbackKeys = [...mapBody.matchAll(/^\s{2,4}([a-zA-Z0-9_]+):/gm)].map((m) => m[1]);
  assert.ok(fallbackKeys.includes("errorContextInvalidated"), "sanity: fallback key parsed");
  const loaded = Object.fromEntries(
    locales.map((loc) => [loc, JSON.parse(readFileSync(join(root, "_locales", loc, "messages.json"), "utf8"))]),
  );
  for (const key of fallbackKeys) {
    for (const loc of locales) {
      const msg = loaded[loc][key]?.message;
      assert.equal(typeof msg, "string", `${key} missing in ${loc}`);
      assert.ok(msg.trim().length > 0, `${key} empty in ${loc}`);
    }
  }
});

test("manifest.json is valid Manifest V3 and references existing locale messages and icons", () => {
  const manifest = JSON.parse(readFileSync(join(root, "manifest.json"), "utf8"));
  const en = JSON.parse(readFileSync(join(root, "_locales/en/messages.json"), "utf8"));
  assert.equal(manifest.manifest_version, 3);
  assert.equal(manifest.background?.type, "module");
  for (const field of [manifest.name, manifest.description, manifest.action?.default_title]) {
    const m = /^__MSG_(.+)__$/.exec(field || "");
    assert.ok(m && en[m[1]], `manifest message ${field} missing in en`);
  }
  for (const rel of Object.values(manifest.icons || {})) {
    const bytes = readFileSync(join(root, rel));
    assert.ok(bytes.length > 0, `icon ${rel} is empty`);
  }
});
