// The pre-rename identities the extension still has to recognise (docs/protocol/rolling-upgrade-compatibility.md).
// This is the extension's only file that may spell them (scripts/compatibility-identifiers.json).
//
// No ESM exports, like url-rules.js: it is loaded as a classic content script (manifest content_scripts, before
// annotation-logic.js) and imported for its globalThis side effect by lib/context-xml.js and node:test.
(function installPersonaCompatibility(root) {
  root.PersonaCompatibility = Object.freeze({
    // A hub still reads context blocks under the pre-rename tag, so untrusted page text must not be able to open or
    // close one under it either: the context escaping covers both tags.
    legacyContextTag: "jarvis-context",
  });
})(typeof globalThis !== "undefined" ? globalThis : this);
