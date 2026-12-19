// URL rules deciding whether the in-page "Ask Persona" selection button may appear.
//
// This file intentionally has no ESM `export` statements: it is loaded both as a classic
// content script (manifest content_scripts, before content.js) and imported for its
// globalThis side effect by node:test. background/popup read/write the raw strings and do
// not need the matcher. Keeping one implementation here avoids content.js drifting from
// the unit-tested rules in a no-build extension.
(function installPersonaUrlRules(root) {
  const MODE_BLACKLIST = "blacklist";
  const MODE_WHITELIST = "whitelist";

  function normalizeMode(mode) {
    return mode === MODE_WHITELIST ? MODE_WHITELIST : MODE_BLACKLIST;
  }

  // Splits the textarea value (one rule per line) or a string array into trimmed,
  // non-empty rules. An array is used as given; a string is split on line breaks.
  function parseRules(raw) {
    if (Array.isArray(raw)) {
      return raw.map((r) => String(r ?? "").trim()).filter(Boolean);
    }
    return String(raw ?? "")
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
  }

  function escapeRegExp(s) {
    return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  }

  function tryHttpUrl(raw) {
    try {
      const u = new URL(raw);
      return u.protocol === "http:" || u.protocol === "https:" ? u : null;
    } catch {
      return null;
    }
  }

  function withoutHash(u) {
    const href = u.href;
    const hashAt = href.indexOf("#");
    return hashAt >= 0 ? href.slice(0, hashAt) : href;
  }

  // Compiles one rule into an anchored RegExp tested against the normalized URL
  // (always http/https, trailing "/" present, hash removed). Returns null when empty.
  //
  // Accepted forms ("*" is the only wildcard):
  //   example.com                 host itself + every subdomain, any port/path
  //   *.example.com               any matching host (here: subdomains), any path
  //   example.com/news/*          host exactly example.com, path glob
  //   *shop*.example.com/p?x=*   wildcards in host, path and query
  //   https://example.com/x       explicit scheme (http:// or https://)
  function compileRule(ruleRaw) {
    let rule = String(ruleRaw ?? "").trim();
    if (!rule) return null;

    let schemeSource = "https?";
    const schemeMatch = /^([a-z][a-z0-9+.-]*|\*):\/\//i.exec(rule);
    if (schemeMatch) {
      const scheme = schemeMatch[1].toLowerCase();
      if (scheme === "*") schemeSource = "https?";
      else if (scheme === "http" || scheme === "https") schemeSource = scheme;
      else return null; // unsupported scheme rule (chrome://, about:, ...): ignore it
      rule = rule.slice(schemeMatch[0].length);
    }

    const slash = rule.indexOf("/");
    const hostPort = slash === -1 ? rule : rule.slice(0, slash);
    const pathPart = slash === -1 ? "" : rule.slice(slash); // begins with "/"
    if (!hostPort) return null;

    // Wildcards in the HOST must never cross a path separator: compiling them to ".*"
    // let "*.example.com" match "https://evil.net/path/allowed.example.com" because the
    // wildcard swallowed "/path/allowed". "[^/]*" still permits dots (multi-level
    // subdomains such as "a.b.example.com") but cannot leave the host segment.
    const hostHasWildcard = hostPort.includes("*");
    let hostPattern = escapeRegExp(hostPort).replace(/\\\*/g, "[^/]*");
    // A bare name without wildcards ("example.com") covers the host itself and every
    // subdomain ("www.example.com", "a.b.example.com") but not "evilexample.com":
    // the optional prefix must end in a dot.
    if (slash === -1 && !hostHasWildcard) {
      hostPattern = `(?:[a-z0-9-]+(?:\\.[a-z0-9-]+)*\\.)?${hostPattern}`;
    }

    let source = `^${schemeSource}://`;
    source += hostPattern;
    source += "(?::\\d+)?";
    if (slash === -1) {
      source += "(?:[/?].*)?$";
    } else {
      source += escapeRegExp(pathPart).replace(/\\\*/g, ".*") + "$";
    }

    try {
      return new RegExp(source, "i");
    } catch {
      return null;
    }
  }

  function urlMatchesRule(rawUrl, rule) {
    const u = tryHttpUrl(rawUrl);
    const re = compileRule(rule);
    if (!u || !re) return false;
    return re.test(withoutHash(u));
  }

  function urlMatchesAnyRule(rawUrl, rules) {
    const u = tryHttpUrl(rawUrl);
    if (!u) return false;
    const target = withoutHash(u);
    return parseRules(rules).some((rule) => {
      const re = compileRule(rule);
      return re ? re.test(target) : false;
    });
  }

  function originOf(rawUrl) {
    const u = tryHttpUrl(rawUrl);
    return u ? u.origin : "";
  }

  /**
   * The blacklist line used by "Disable on this site": the bare host. A bare
   * host rule already matches the host itself and every subdomain, any port and
   * path, so no "*." / "/*" decoration is needed. Returns "" for non-http(s).
   */
  function hostRuleForUrl(rawUrl) {
    const u = tryHttpUrl(rawUrl);
    return u ? u.hostname : "";
  }

  /**
   * Appends one rule to newline-separated rule text without duplicates, keeping
   * existing comments/order. Returns the new text. Empty input starts a list.
   */
  function appendRule(rulesText, rule) {
    const line = String(rule ?? "").trim();
    if (!line) return String(rulesText ?? "");
    const existing = parseRules(rulesText);
    if (existing.some((r) => r.toLowerCase() === line.toLowerCase())) {
      return String(rulesText ?? "").replace(/\s*$/, "");
    }
    const base = String(rulesText ?? "").replace(/\s+$/, "");
    return base ? `${base}\n${line}` : line;
  }

  /** Removes every line equal to `rule` (case-insensitive); preserves other lines. */
  function removeRule(rulesText, rule) {
    const line = String(rule ?? "").trim().toLowerCase();
    if (!line) return String(rulesText ?? "");
    return String(rulesText ?? "")
      .split(/\r?\n/)
      .filter((l) => l.trim().toLowerCase() !== line)
      .join("\n")
      .replace(/^\s+|\s+$/g, "");
  }

  /**
   * Detects a first-party Persona Web surface independently of which host the
   * hub is reached through. The stored hubUrl origin alone misses the same hub
   * opened over a different IP / LAN address / domain (127.0.0.1 vs
   * 10.x vs persona.example), which produced a duplicate Ask Persona pill next
   * to Persona Web's own selection toolbar.
   *
   * Signals collected by the content script from the live document:
   *  - hubOriginMatch: location origin equals the connected hubUrl/blockedOrigins
   *  - personaMeta:    apple-mobile-web-app-title/content == "Persona" (static index.html)
   *  - appShell:       rendered [data-app-shell] (signed-in application shell)
   */
  function isPersonaSurface(signals = {}) {
    if (signals.hubOriginMatch) return true;
    if (signals.personaMeta === true) return true;
    if (signals.appShell === true) return true;
    return false;
  }

  /**
   * Single decision for showing the selection button.
   *
   * opts.mode: "blacklist" (default; a matching rule hides the button) or
   *            "whitelist" (the button appears only on a matching rule).
   * opts.rules: string[] or newline-separated text.
   * opts.hubUrl / opts.blockedOrigins: connected Persona hub origins that are ALWAYS
   *            excluded, in either mode, because Persona Web already offers its own
   *            in-page selection comments and the two bubbles would overlap.
   * opts.personaMeta / opts.appShell: first-party page markers (see isPersonaSurface).
   */
  function isSelectionButtonAllowed(rawUrl, opts = {}) {
    const u = tryHttpUrl(rawUrl);
    if (!u) return false;

    const blocked = Array.isArray(opts.blockedOrigins) ? opts.blockedOrigins.slice() : [];
    if (opts.hubUrl) blocked.push(opts.hubUrl);
    let hubOriginMatch = false;
    for (const candidate of blocked) {
      const origin = originOf(candidate);
      if (origin && origin === u.origin) {
        hubOriginMatch = true;
        break;
      }
    }
    if (isPersonaSurface({ hubOriginMatch, personaMeta: opts.personaMeta, appShell: opts.appShell })) {
      return false;
    }

    const matched = urlMatchesAnyRule(u.href, opts.rules);
    return normalizeMode(opts.mode) === MODE_WHITELIST ? matched : !matched;
  }

  /**
   * Fail-closed gate used by the content script. Before the first settings read
   * resolves (`ready === false`) the button must stay hidden, otherwise a fast
   * selection could flash the button under the implicit empty-blacklist default.
   * A detected first-party Persona surface stays hidden even once ready.
   */
  function resolveSelectionGate({ ready = false, url, mode, rules, hubUrl, blockedOrigins, personaMeta, appShell } = {}) {
    if (!ready) return false;
    return isSelectionButtonAllowed(url, { mode, rules, hubUrl, blockedOrigins, personaMeta, appShell });
  }

  root.PersonaUrlRules = {
    MODE_BLACKLIST,
    MODE_WHITELIST,
    normalizeMode,
    parseRules,
    compileRule,
    urlMatchesRule,
    urlMatchesAnyRule,
    originOf,
    hostRuleForUrl,
    appendRule,
    removeRule,
    isPersonaSurface,
    isSelectionButtonAllowed,
    resolveSelectionGate,
  };
})(typeof globalThis !== "undefined" ? globalThis : this);
