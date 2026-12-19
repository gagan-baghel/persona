import test from "node:test";
import assert from "node:assert/strict";
import "../lib/url-rules.js";

const rules = globalThis.PersonaUrlRules;

test("url rule matcher accepts bare domains, subdomains, paths and wildcards", () => {
  assert.ok(rules.urlMatchesRule("https://example.com/news", "example.com"));
  assert.ok(rules.urlMatchesRule("https://www.example.com/", "example.com"));
  assert.ok(rules.urlMatchesRule("http://example.com:8080/x", "example.com"));
  assert.ok(rules.urlMatchesRule("https://a.b.example.com/x", "*.example.com"));
  assert.ok(rules.urlMatchesRule("https://example.com/x", "*.example.com") === false);
  assert.ok(rules.urlMatchesRule("https://example.com/news/1", "example.com/news/*"));
  assert.equal(rules.urlMatchesRule("https://example.com/blog/1", "example.com/news/*"), false);
  assert.ok(rules.urlMatchesRule("https://shop123.example.com/", "*shop*.example.com"));
  assert.ok(rules.urlMatchesRule("https://example.com/search?q=persona", "example.com/search?q=*"));
});

test("url rule matcher is case-insensitive and ignores the hash fragment", () => {
  assert.ok(rules.urlMatchesRule("https://EXAMPLE.COM/News/1", "example.com/news/*"));
  assert.ok(rules.urlMatchesRule("https://example.com/page#selection", "example.com/page"));
  assert.equal(rules.urlMatchesRule("ftp://example.com/x", "example.com"), false);
  assert.equal(rules.urlMatchesRule("not a url", "example.com"), false);
  assert.equal(rules.urlMatchesRule("https://example.com/x", "chrome://settings/*"), false);
});

test("parseRules splits newline text and accepts arrays", () => {
  assert.deepEqual(rules.parseRules(" a.com\n\n  b.com  \n"), ["a.com", "b.com"]);
  assert.deepEqual(rules.parseRules(["a.com", " ", "b.com"]), ["a.com", "b.com"]);
  assert.deepEqual(rules.parseRules(null), []);
});

test("blacklist mode allows ordinary pages and hides exact rule hits", () => {
  const opts = { mode: "blacklist", rules: "*.example.com/*\nnews.site.org" };
  assert.equal(rules.isSelectionButtonAllowed("https://blog.example.com/post", opts), false);
  assert.equal(rules.isSelectionButtonAllowed("https://news.site.org/article/1", opts), false);
  assert.equal(rules.isSelectionButtonAllowed("https://other.org/page", opts), true);
  assert.equal(rules.isSelectionButtonAllowed("https://example.com/", { mode: "blacklist", rules: "example.com" }), false);
});

test("whitelist mode shows the button only on matching rules", () => {
  const opts = { mode: "whitelist", rules: "docs.example.com/*" };
  assert.equal(rules.isSelectionButtonAllowed("https://docs.example.com/start", opts), true);
  assert.equal(rules.isSelectionButtonAllowed("https://example.com/start", opts), false);
  assert.equal(rules.isSelectionButtonAllowed("https://other.org/", opts), false);
  // Empty whitelist means nowhere.
  assert.equal(rules.isSelectionButtonAllowed("https://anything.org/", { mode: "whitelist", rules: "" }), false);
});

test("connected hub origin is always blocked in either mode, including whitelist", () => {
  const hubUrl = "https://persona.mynet.work/base";
  // Blacklist default: hub blocked even with no user rules.
  assert.equal(rules.isSelectionButtonAllowed("https://persona.mynet.work/base/persona", { hubUrl, rules: "" }), false);
  // Whitelist whose wildcard would otherwise match the hub must still hide it.
  assert.equal(
    rules.isSelectionButtonAllowed("https://persona.mynet.work/x", {
      mode: "whitelist",
      rules: "*.mynet.work/*",
      hubUrl,
    }),
    false,
  );
  // A different port is a different origin and is not the hub.
  assert.equal(
    rules.isSelectionButtonAllowed("https://persona.mynet.work:8443/x", { hubUrl, rules: "" }),
    true,
  );
  // Other pages remain allowed with the hub set.
  assert.equal(
    rules.isSelectionButtonAllowed("https://article.example/news", { hubUrl, rules: "" }),
    true,
  );
});

test("host wildcard can never cross a path separator (deploy review regression)", () => {
  // Reproduced in deployment review: "*" compiled to ".*" let the wildcard swallow
  // "/path/allowed", so a foreign host ending in a matching path fooled the rule.
  const smuggled = "https://unlisted.example.net/path/allowed.example.com";
  assert.equal(rules.urlMatchesRule(smuggled, "*.example.com"), false);
  assert.equal(rules.urlMatchesRule(smuggled, "*.example.com/*"), false);
  assert.equal(
    rules.isSelectionButtonAllowed(smuggled, { mode: "whitelist", rules: "*.example.com" }),
    false,
  );
  // A path-bearing rule must still match a genuinely matching host + path.
  assert.equal(rules.urlMatchesRule("https://a.example.com/path/x", "*.example.com/path/*"), true);
  // Wildcard still spans dots for multi-level subdomains, just not slashes.
  assert.equal(rules.urlMatchesRule("https://a.b.example.com/", "*.example.com"), true);
});

test("resolveSelectionGate stays fail-closed until settings are ready", () => {
  assert.equal(rules.resolveSelectionGate({ ready: false, url: "https://anything.org/" }), false);
  assert.equal(
    rules.resolveSelectionGate({ ready: true, url: "https://anything.org/", mode: "blacklist", rules: "" }),
    true,
  );
  assert.equal(
    rules.resolveSelectionGate({ ready: true, url: "https://hub.test/x", hubUrl: "https://hub.test" }),
    false,
  );
  // Even a whitelist that would match cannot open the gate before readiness.
  assert.equal(
    rules.resolveSelectionGate({ ready: false, url: "https://d.example.com/", mode: "whitelist", rules: "*.example.com" }),
    false,
  );
});

test("appendRule/removeRule/hostRuleForUrl power one-click disable and the settings list", () => {
  assert.equal(rules.hostRuleForUrl("https://www.example.com/a?b=1"), "www.example.com");
  assert.equal(rules.hostRuleForUrl("not a url"), "");

  let text = rules.appendRule("", "example.com");
  assert.equal(text, "example.com");
  // Dedup is case-insensitive and does not duplicate.
  assert.equal(rules.appendRule(text, "EXAMPLE.com"), "example.com");
  text = rules.appendRule(text, "*.other.org/*");
  assert.equal(text, "example.com\n*.other.org/*");

  text = rules.removeRule(text, "example.com");
  assert.equal(text, "*.other.org/*");
  assert.equal(rules.removeRule(text, "missing.net"), "*.other.org/*");

  // The appended bare host actually hides that site and its subdomains.
  const blocked = rules.appendRule("", rules.hostRuleForUrl("https://news.dwork.test/x"));
  assert.equal(rules.isSelectionButtonAllowed("https://news.dwork.test/a", { rules: blocked }), false);
  assert.equal(rules.isSelectionButtonAllowed("https://other.test/a", { rules: blocked }), true);
});

test("first-party Persona page markers hide the button even on an unconfigured origin (duplicate pill regression)", () => {
  // User pairs via one loopback/host but opens the same hub over another host or
  // address: origin mismatch must not let Ask Persona duplicate Persona Web's own toolbar.
  const aliasUrl = "https://persona.lan.example:18660/persona/abc";
  const opts = { ready: true, hubUrl: "http://127.0.0.1:18660", rules: "" };
  assert.equal(rules.isSelectionButtonAllowed(aliasUrl, opts), true, "origin-only detection misses cross-host access");
  assert.equal(rules.isSelectionButtonAllowed(aliasUrl, { ...opts, appShell: true }), false);
  assert.equal(rules.isSelectionButtonAllowed(aliasUrl, { ...opts, personaMeta: true }), false);
  // Markers win even in whitelist mode with a matching wildcard.
  assert.equal(
    rules.isSelectionButtonAllowed(aliasUrl, { mode: "whitelist", rules: "persona.lan.example/*", appShell: true }),
    false,
  );
  assert.equal(rules.isPersonaSurface({ appShell: true }), true);
  assert.equal(rules.isPersonaSurface({ personaMeta: true }), true);
  assert.equal(rules.isPersonaSurface({ hubOriginMatch: true }), true);
  assert.equal(rules.isPersonaSurface({}), false);
});

test("blockedOrigins accepts multiple hub origins and non-http pages are never allowed", () => {
  assert.equal(
    rules.isSelectionButtonAllowed("https://hub-a.test/x", { blockedOrigins: ["https://hub-a.test", "https://hub-b.test"] }),
    false,
  );
  assert.equal(
    rules.isSelectionButtonAllowed("https://hub-b.test/y", { blockedOrigins: ["https://hub-a.test", "https://hub-b.test"] }),
    false,
  );
  assert.equal(rules.isSelectionButtonAllowed("chrome://extensions/", { rules: "" }), false);
  assert.equal(rules.isSelectionButtonAllowed("about:blank", { rules: "" }), false);
});
