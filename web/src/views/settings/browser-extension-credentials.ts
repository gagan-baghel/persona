// Presentation only: these are the exact popupDeviceName values written by the official extension.
// This is not proof of where a credential came from and must not grant or restrict access.
const EXTENSION_NAMES = new Set([
  "Persona Browser Extension",
  "Persona 浏览器扩展", // i18n-ignore: exact stored device name, not UI copy
  "Persona ブラウザ拡張", // i18n-ignore: exact stored device name, not UI copy
]);

export function isBrowserExtensionToken(token: { kind: string; name: string }): boolean {
  return token.kind === "web" && EXTENSION_NAMES.has(token.name);
}
