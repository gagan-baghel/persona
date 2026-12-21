// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  anonymizeSpeaker,
  applyRedactionToElement,
  findSensitiveMatches,
  loadSavedRedactTerms,
  parseRedactTermsInput,
  redactHtmlString,
  redactPlainText,
  saveRedactTerms,
  SHARE_REDACT_TERMS_KEY,
  type RedactOptions,
} from "./share-redact";

const options: RedactOptions = {
  mode: "redact",
  categories: { secrets: true, pii: true, networkPaths: true, custom: true },
  customTerms: [],
};

// Assemble synthetic credentials so repository secret scanners don't mistake them for issued keys.
const apiKey = "sk-" + "SampleAlpha1234".repeat(2);
const jwt = ["eyJhbGciOiJub25lIn0", "eyJzdWIiOiJzYW1wbGUifQ", "fake-signature"].join(".");
const email = "sample+tag@example.test";
const phone = "138" + "0013" + "8000";
const ip = [198, 51, 100, 24].join(".");
const home = "/home/" + "sample-user";

describe("findSensitiveMatches", () => {
  it.each([
    ["OpenAI", apiKey, "sk-••••"],
    ["GitHub classic", "ghp_" + "x1".repeat(18), "<token>"],
    ["GitHub OAuth", "gho_" + "x2".repeat(18), "<token>"],
    ["GitHub fine-grained", "github_pat_" + "x3".repeat(20), "<token>"],
    ["AWS", "AKIA" + "X4".repeat(8), "<token>"],
    ["Slack", "xoxb-" + "1200-4800-fakeToken", "<token>"],
    ["Google", "AIza" + "x".repeat(35), "<token>"],
  ])("recognizes a synthetic %s API key", (_provider, key, replacement) => {
    const source = "Use (" + key + ").";
    const result = redactPlainText(source, options);
    expect(result.text).toBe("Use (" + replacement + ").");
    expect(result.matches).toMatchObject([
      { category: "secrets", kind: "apiKey", start: 5, end: 5 + key.length, length: key.length, replacement },
    ]);
  });

  it.each([
    ["Authorization: Bearer " + jwt, "Authorization: Bearer ••••", "bearer"],
    ["Bearer opaque-value-123.", "Bearer ••••.", "bearer"],
    ["Basic c2FtcGxlOnBhc3M=", "Basic ••••", "bearer"],
    ["Token demo-value", "Token ••••", "bearer"],
    [jwt, "••••", "jwt"],
    ['"api_key": "' + apiKey + '"', '"api_key": "••••"', "secretPair"],
    ["access_token=stub-value", "access_token=••••", "secretPair"],
    ['password: "quoted \\"sample\\" phrase"', 'password: "••••"', "secretPair"],
    ["passwd='two words'", "passwd='••••'", "secretPair"],
    ["pwd=short; status=ok", "pwd=••••; status=ok", "secretPair"],
    ["client_secret = example", "client_secret = ••••", "secretPair"],
    ['DATABASE_PASSWORD="sample passphrase"', 'DATABASE_PASSWORD="••••"', "secretPair"],
    ["cookie=session-value", "cookie=••••", "secretPair"],
    ["Cookie: sid=demo; login=another", "Cookie: ••••", "secretPair"],
    ["Authorization: Basic alphavalue", "Authorization: Basic ••••", "bearer"],
    ["Credential A8brFf0Kw2XsD1LeG4HpJ7LmN5QuT6Yz", "Credential <token>", "apiKey"],
  ])("handles %s and retains the surrounding syntax", (source, expected, kind) => {
    const result = redactPlainText(source, options);
    expect(result.text).toBe(expected);
    expect(result.matches).toMatchObject([{ category: "secrets", kind }]);
  });

  it.each([
    [email, "email", "[email]"],
    [phone, "phone", "[phone]"],
    ["+86 " + phone, "phone", "[phone]"],
    ["+1 (415) 555-0100", "phone", "[phone]"],
    ["+44 20 7946 0958", "phone", "[phone]"],
    ["+819012345678", "phone", "[phone]"],
    ["415-555-0100", "phone", "[phone]"],
    ["4111 1111 1111 1111", "card", "[card]"],
    [["110105", "19491231", "002X"].join(""), "id", "[ID]"],
    [["123", "45", "6789"].join("-"), "id", "[ID]"],
  ])("recognizes PII %s", (value, kind, replacement) => {
    const result = redactPlainText("Contact (" + value + ").", options);
    expect(result.text).toBe("Contact (" + replacement + ").");
    expect(result.matches).toMatchObject([{ category: "pii", kind }]);
  });

  it.each([
    [ip, "ip", "[IP]"],
    [[10, 0, 0, 14].join("."), "ip", "[IP]"],
    ["[2001:db8::1]:443", "ip", "[IP]:443"],
    ["2001:db8:0:1:2:3:4:5", "ip", "[IP]"],
    ["fe80::1%eth0", "ip", "[IP]"],
    ["::ffff:" + ip, "ip", "[IP]"],
    ["/Users/sample-user/report.md", "homePath", "~/report.md"],
    [home, "homePath", "~"],
    ["/data00" + home + "/notes", "homePath", "~/notes"],
    ["C:\\Users\\Sample User\\notes.txt", "homePath", "~/notes.txt"],
    ['"C:\\Users\\Sample User"', "homePath", '"~"'],
  ])("recognizes network and path data in %s", (value, kind, replacement) => {
    const result = redactPlainText(value, options);
    expect(result.text).toBe(replacement);
    expect(result.matches).toMatchObject([{ category: "networkPaths", kind }]);
  });

  it("redacts only sensitive query values, including repeated and encoded keys", () => {
    const source = "https://example.test/?token=abcd&limit=10&token=def&%73ig=aaa#password=fragment /view?ticket=ghi";
    const result = redactPlainText(source, options);
    expect(result.text).toBe("https://example.test/?token=••••&limit=10&token=••••&%73ig=••••#password=fragment /view?ticket=••••");
    expect(result.matches.map((match) => source.slice(match.start, match.end))).toEqual(["abcd", "def", "aaa", "ghi"]);
    expect(result.matches.every((match) => match.kind === "urlSecret" && match.category === "networkPaths")).toBe(true);
    expect(findSensitiveMatches(source, { ...options, categories: { ...options.categories, networkPaths: false } })).toEqual([]);
  });

  it("keeps common versions, timestamps, code and ordinary long URL paths", () => {
    const source = [
      "v1.2.3 v2.1.0.5 99.302.1.1 1.2.3.4.example.test",
      "12:34:56 2001:db8::1::2 std::vector ::before",
      "1700012345678 50138001380005 my" + phone + "suffix 4111 1111 1111 1112",
      "Some grouped numbers, 2026 1234 5670.",
      "Token distribution. Basic authentication. sk-short",
      "Supercalifragilisticexpialidocious OrdinaryLongDescriptiveMethod2026",
      "abcABC123abcABC123abcABC123abcABC123 https://example.test/docs/A8brFf0Kw2XsD1LeG4HpJ7LmN5QuT6Yz/",
    ].join("\n");
    expect(redactPlainText(source, options)).toEqual({
      text: source,
      matches: [],
      summary: { total: 0, active: 0, exempt: 0, byCategory: { secrets: 0, pii: 0, networkPaths: 0, custom: 0 } },
    });
  });

  it("matches literal custom terms, honors ASCII case folding, and accepts session-only selections", () => {
    const result = redactPlainText("Use (A+B), (aaab), A and PLAN-ALPHA beside Ａ and É.", {
      ...options,
      customTerms: ["  (a+b)  ", "a", "", "(A+B)", "é."],
      manualTerms: ["plan-alpha"],
    });
    expect(result.text).toBe("Use [redacted], (aaab), A and [redacted] beside Ａ and É.");
    expect(result.matches.map((match) => match.kind)).toEqual(["custom", "custom"]);
  });

  it("covers a whole manual selection even when it exceeds the remembered term length limit", () => {
    const selection = "a selected paragraph ".repeat(8) + "with a final detail";
    expect(redactPlainText("Before " + selection + " after", { ...options, manualTerms: [selection] }).text)
      .toBe("Before [redacted] after");
  });

  it("prioritizes categories without exposing the rest of an overlapping credential", () => {
    const source = apiKey + " password=" + email + " " + home + " " + email;
    const result = redactPlainText(source, { ...options, customTerms: ["SampleAlpha", "sample-user"] });
    expect(result.text).toBe("[redacted] password=•••• [redacted] [email]");
    expect(result.matches.map(({ category }) => category)).toEqual(["custom", "secrets", "custom", "pii"]);
    expect(result.matches.map(({ start, end }) => source.slice(start, end))).toEqual([apiKey, email, home, email]);
  });

  it("resolves crossing custom terms deterministically and keeps the full covered range", () => {
    const source = "abcdefg abcde " + email;
    const result = redactPlainText(source, { ...options, customTerms: ["abc", "bcdef", "cde"] });
    expect(result.text).toBe("[redacted]g [redacted] [email]");
    expect(findSensitiveMatches(source, { ...options, customTerms: ["bcdef", "cde", "abc"] })).toEqual(result.matches);
    expect(result.matches.every((match, i) => i === 0 || result.matches[i - 1].end <= match.start)).toBe(true);
    expect(redactPlainText("https://example.test/?token=" + apiKey, options).text).toBe("https://example.test/?token=sk-••••");
  });
});

describe("redactPlainText", () => {
  it("uses safe and localizable placeholders in both visual modes", () => {
    const source = [email, phone, ip, "private project"].join(" / ");
    const expected = "[mail] / [contact] / [address] / [hidden]";
    for (const mode of ["redact", "mask-solid", "mask-mosaic"] as const) {
      expect(redactPlainText(source, {
        ...options,
        mode,
        labels: { email: "[mail]", pii: "[contact]", ip: "[address]", custom: "[hidden]" },
        customTerms: ["private project"],
      }).text).toBe(expected);
    }
  });

  it("keeps stable occurrence IDs when exempting one repeated value and changing unrelated options", () => {
    const source = apiKey + " " + email + " and " + email;
    const original = findSensitiveMatches(source, options);
    const chosenId = original[2].id;
    expect(new Set(original.map((match) => match.id)).size).toBe(3);
    const exempt = redactPlainText(source, {
      ...options,
      mode: "mask-mosaic",
      categories: { ...options.categories, secrets: false },
      exemptIds: new Set([chosenId]),
    });
    expect(exempt.text).toBe(apiKey + " [email] and " + email);
    expect(exempt.matches.map(({ id, exempt }) => [id, exempt])).toEqual([[original[1].id, false], [chosenId, true]]);
    expect(exempt.summary).toEqual({
      total: 2, active: 1, exempt: 1, byCategory: { secrets: 0, pii: 2, networkPaths: 0, custom: 0 },
    });
  });

  it("leaves the source intact with the mode or categories disabled", () => {
    const source = apiKey + " " + email;
    for (const settings of [
      { ...options, mode: "off" } as const,
      { ...options, categories: { secrets: false, pii: false, networkPaths: false, custom: false } },
    ]) {
      expect(redactPlainText(source, settings)).toMatchObject({ text: source, matches: [], summary: { active: 0, total: 0 } });
    }
  });
});

describe("DOM redaction", () => {
  const source = '<pre><code>Authorization: <b>Bearer</b> <i>' + jwt.slice(0, 20) + "</i>"
    + jwt.slice(20) + '</code></pre><table><tbody><tr><td><a href="mailto:' + email + '" title="' + email + '">'
    + email + '</a></td></tr></tbody></table><span class="katex"><math><mi>x</mi></math><span class="katex-html">x</span></span>'
    + '<a href="/download?token=hidden-link-value">Download</a>';

  it.each(["redact", "mask-solid", "mask-mosaic"] as const)("removes matched text and link metadata in %s mode", (mode) => {
    const root = document.createElement("section");
    root.innerHTML = source;
    const result = applyRedactionToElement(root, { ...options, mode, labels: { secrets: "Hidden credential" } });
    expect(result.matches.map(({ kind }) => kind)).toEqual(["bearer", "email"]);
    expect(result.summary).toMatchObject({ total: 2, active: 2, exempt: 0 });
    for (const raw of [jwt, jwt.slice(0, 20), jwt.slice(20), email, "hidden-link-value"]) {
      expect(root.innerHTML).not.toContain(raw);
      expect(root.textContent).not.toContain(raw);
      expect(JSON.stringify(result)).not.toContain(raw);
    }
    expect(root.querySelector("pre > code > i")).not.toBeNull();
    expect(root.querySelector("table td > a")?.getAttribute("href")).toBeNull();
    expect(root.querySelector(".katex math mi")?.textContent).toBe("x");
    expect(root.querySelector(".katex .katex-html")?.textContent).toBe("x");
    const span = root.querySelector<HTMLSpanElement>("pre [data-redact-id]")!;
    expect(span.dataset).toMatchObject({
      redactId: result.matches[0].id, redactCategory: "secrets", redactMode: mode, redactExempt: "false",
    });
    expect(span.title).toBe("");
    if (mode === "redact") {
      expect(span.textContent).toBe("••••");
      expect(root.querySelector("table [data-redact-id]")?.textContent).toBe("[email]");
    } else {
      expect(span.textContent).toBe("");
      expect(span.getAttribute("aria-label")).toBe("Hidden credential");
      expect(span.style.getPropertyValue("--redact-ch")).toBe("18");
      expect(span.style.display).toBe("inline-block");
      if (mode === "mask-mosaic") {
        expect(span.style.getPropertyValue("--redact-mosaic")).toContain("conic-gradient");
        expect(span.style.backgroundImage).toBe("var(--redact-mosaic)");
      } else {
        expect(span.style.backgroundColor.toLowerCase()).toBe("currentcolor");
      }
    }
  });

  it("keeps the picture addresses the app made itself and still removes sensitive ones (#31897)", () => {
    const sig = ["v1", "eyJwIjoiL2FwaS92MS9wZXJzb25hcyJ9", "Zm9vYmFyYmF6cXV4"].join(".");
    const kept = {
      face: `blob:http://${ip}:5180/6f1c1a52-2a7e-4c55-9a51-1b8f8c7f0f11`,
      signedFace: `/api/v1/personas/sample/avatar/64.png?rev=048f13266346dbcf&sig=${sig}`,
      attached: `/api/v1/machines/m/sessions/s/items/i%230/image?sig=${sig}&preview=320`,
    };
    const removed = {
      contentIP: `http://${ip}/chart.png`,
      contentSig: `https://cdn.example.test/chart.png?sig=${sig}`,
      serverHome: `/api/v1/files?path=${home}/chart.png&sig=${sig}`,
    };
    const root = document.createElement("section");
    root.innerHTML = Object.entries({ ...kept, ...removed }).map(([id, src]) => `<img id="${id}" alt="" src="${src}">`).join("");
    applyRedactionToElement(root, options);
    for (const [id, src] of Object.entries(kept)) expect(root.querySelector(`#${id}`)!.getAttribute("src")).toBe(src);
    for (const id of Object.keys(removed)) expect(root.querySelector(`#${id}`)!.hasAttribute("src")).toBe(false);
  });

  it("exempts and restores only the selected occurrence on fresh renders", () => {
    const html = "<p>" + email + "</p><p><b>" + email.slice(0, 6) + "</b>" + email.slice(6) + "</p>";
    const original = redactHtmlString(html, { ...options, mode: "mask-solid" });
    const chosenId = original.matches[1].id;
    const exempt = redactHtmlString(html, { ...options, mode: "mask-mosaic", exemptIds: new Set([chosenId]) });
    const root = document.createElement("div");
    root.innerHTML = exempt.html;
    const exemptSpans = [...root.querySelectorAll('[data-redact-exempt="true"]')];
    expect(exemptSpans.map((span) => span.getAttribute("data-redact-id"))).toEqual([chosenId, chosenId]);
    expect(root.textContent).toBe(email);
    expect(root.querySelector("p:first-child")?.textContent).toBe("");
    expect(exempt.summary).toMatchObject({ total: 2, active: 1, exempt: 1 });
    expect(applyRedactionToElement(root, options).matches).toEqual([]);
    expect(root.innerHTML).toBe(exempt.html);
    const restored = redactHtmlString(html, { ...options, mode: "mask-solid" });
    expect(restored).toEqual(original);
  });

  it("skips non-content and existing markers and keeps independent text blocks apart", () => {
    const skipped = "<script>" + email + "</script><style>/* " + email + " */</style><noscript>" + email + "</noscript>"
      + '<span data-redact-id="existing">' + email + "</span>";
    const html = skipped + "<p>sample@</p><p>example.test</p><p>sample@<br>example.test</p>"
      + '<p>sample@<span data-redact-id="empty"></span>example.test</p>';
    expect(redactHtmlString(html, options)).toMatchObject({
      html, matches: [], summary: { total: 0 },
    });
  });

  it("preserves native KaTeX MathML while removing sensitive content from both renderings", () => {
    const source = '<span class="katex"><span class="katex-mathml"><math><semantics><mtext>' + email
      + '</mtext><annotation encoding="application/x-tex">\\text{' + email + "}</annotation></semantics></math></span>"
      + '<span class="katex-html">' + email + "</span></span>";
    const result = redactHtmlString(source, { ...options, mode: "mask-solid" });
    const root = document.createElement("div");
    root.innerHTML = result.html;
    expect(result.html).not.toContain(email);
    expect(root.textContent?.includes(email)).toBe(false);
    expect(root.querySelector("math > semantics > mtext")?.namespaceURI).toBe("http://www.w3.org/1998/Math/MathML");
    expect(root.querySelector("math > semantics > annotation")?.getAttribute("encoding")).toBe("application/x-tex");
    expect(root.querySelector(".katex-html > [data-redact-id]")).not.toBeNull();
  });

  it("never interprets labels as HTML and leaves raw HTML untouched in off mode", () => {
    const source = "<p>" + apiKey + "</p><BR>";
    expect(redactHtmlString(source, { ...options, mode: "off" })).toMatchObject({ html: source, matches: [] });
    const html = redactHtmlString("<p>project</p>", {
      ...options, customTerms: ["project"], labels: { custom: "<img>" },
    }).html;
    expect(html).toContain("&lt;img&gt;");
    expect(html).not.toContain("<img>");
    expect(redactHtmlString("Ax", { ...options, mode: "mask-solid", customTerms: ["Ax"] }).html).toContain("--redact-ch: 3");
  });
});

describe("anonymizeSpeaker", () => {
  it("uses a generic role label without leaking the original name", () => {
    expect(anonymizeSpeaker({ role: "user", name: "Sample Name", anonymous: true })).toBe("User");
    expect(anonymizeSpeaker({ role: "assistant", name: "Private Nickname", anonymous: true })).toBe("Persona");
    expect(anonymizeSpeaker({
      role: "user", name: "Sample Name", anonymous: true, labels: { user: "Participant" },
    })).toBe("Participant");
  });

  it("retains a named speaker when requested and falls back for unnamed speakers", () => {
    expect(anonymizeSpeaker({ role: "assistant", name: "Custom Assistant", anonymous: false })).toBe("Custom Assistant");
    expect(anonymizeSpeaker({ role: "assistant", name: " ", anonymous: false })).toBe("Persona");
  });
});

describe("custom term storage", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it("parses, deduplicates and bounds custom terms", () => {
    expect(parseRedactTermsInput(" alpha,ALPHA，beta; gamma；delta、epsilon\nzeta\r\nq  ")).toEqual([
      "alpha", "beta", "gamma", "delta", "epsilon", "zeta",
    ]);
    const many = Array.from({ length: 55 }, (_, i) => "Term " + i);
    expect(parseRedactTermsInput(many.join(","))).toEqual(many.slice(0, 50));
    expect(parseRedactTermsInput("水".repeat(104))).toEqual(["水".repeat(100)]);
    expect(parseRedactTermsInput("A" + " ".repeat(100) + "B")).toEqual([]);
  });

  it("round trips normalized terms and handles empty or malformed persisted values", () => {
    expect(loadSavedRedactTerms()).toEqual([]);
    saveRedactTerms(["  alpha  ", "ALPHA", " beta", "x", ""]);
    expect(JSON.parse(localStorage.getItem(SHARE_REDACT_TERMS_KEY)!)).toEqual(["alpha", "beta"]);
    expect(loadSavedRedactTerms()).toEqual(["alpha", "beta"]);
    localStorage.setItem(SHARE_REDACT_TERMS_KEY, '[" alpha ",null,1,"ALPHA"]');
    expect(loadSavedRedactTerms()).toEqual(["alpha"]);
    localStorage.setItem(SHARE_REDACT_TERMS_KEY, '{"terms":[]}');
    expect(loadSavedRedactTerms()).toEqual([]);
    localStorage.setItem(SHARE_REDACT_TERMS_KEY, "{oops");
    expect(loadSavedRedactTerms()).toEqual([]);
    saveRedactTerms([]);
    expect(loadSavedRedactTerms()).toEqual([]);
  });

  it("quietly degrades when storage access, reads or writes fail", () => {
    const deny = () => { throw new Error("Storage denied"); };
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(deny);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(deny);
    expect(loadSavedRedactTerms()).toEqual([]);
    expect(() => saveRedactTerms(["alpha"])).not.toThrow();
    vi.restoreAllMocks();
    vi.spyOn(globalThis, "localStorage", "get").mockImplementation(deny);
    expect(loadSavedRedactTerms()).toEqual([]);
    expect(() => saveRedactTerms(["alpha"])).not.toThrow();
  });
});
