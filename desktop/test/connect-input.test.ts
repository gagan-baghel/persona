import assert from "node:assert/strict";
import test from "node:test";
import { extractPersonaLinkURL, isLoopbackHost, parseConnectInput, parsePairCodeReply, usesViaPairing } from "../src/connect-input.js";

const SAMPLE_FP = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";

test("persona://pair link extracts Hub URL, #token fragment for 1-step login, and SPKI pin for direct TLS", () => {
  const raw = `persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660&tls=18662&fp=${SAMPLE_FP}&token=jp_one_step`;
  const parsed = parseConnectInput(raw);
  assert.equal(parsed.kind, "hub");
  assert.equal(parsed.autoSignIn, true);
  assert.equal(parsed.hub.url.href, "https://192.0.2.10:18662/");
  assert.equal(parsed.initialURL, "https://192.0.2.10:18662/#token=jp_one_step");
  assert.deepEqual(parsed.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });

  const subpath = parseConnectInput(`persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660%2Fpersona&tls=18662&fp=${SAMPLE_FP}&token=jp_subpath`);
  assert.equal(subpath.kind, "hub");
  assert.equal(subpath.hub.url.href, "https://192.0.2.10:18662/persona/");
  assert.equal(subpath.hub.prefix, "/persona/");
  assert.equal(subpath.initialURL, "https://192.0.2.10:18662/persona/#token=jp_subpath");
  assert.deepEqual(subpath.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });
});

test("persona://pair behind HTTPS reverse proxy uses system trust without pinning", () => {
  const raw = `persona://pair?url=https%3A%2F%2Fhub.example.com%2Fpersona&tls=18662&fp=${SAMPLE_FP}&token=jp_proxy`;
  const parsed = parseConnectInput(raw);
  assert.equal(parsed.kind, "hub");
  assert.equal(parsed.autoSignIn, true);
  assert.equal(parsed.hub.url.href, "https://hub.example.com/persona/");
  assert.equal(parsed.initialURL, "https://hub.example.com/persona/#token=jp_proxy");
  assert.equal(parsed.pin, undefined);
});

test("HTTP(S) URL carrying #token or ?token preserves auto-sign-in and normalizes hub origin", () => {
  const withHash = parseConnectInput("https://hub.example.com/persona/#token=jp_hash_tok");
  assert.equal(withHash.kind, "hub");
  assert.equal(withHash.autoSignIn, true);
  assert.equal(withHash.hub.url.href, "https://hub.example.com/persona/");
  assert.equal(withHash.initialURL, "https://hub.example.com/persona/#token=jp_hash_tok");

  const withQuery = parseConnectInput("https://hub.example.com/?token=jp_query_tok");
  assert.equal(withQuery.kind, "hub");
  assert.equal(withQuery.autoSignIn, true);
  assert.equal(withQuery.hub.url.href, "https://hub.example.com/");
  assert.equal(withQuery.initialURL, "https://hub.example.com/#token=jp_query_tok");
});

test("persona://link or pasted CLI command is recognized as link-pair with suggestedHub and pin", () => {
  const cmd = `persona-link pair 'persona://link?url=http%3A%2F%2F192.0.2.10%3A18660&tls=18662&fp=${SAMPLE_FP}&machine=laptop&token=jp_link'`;
  assert.equal(
    extractPersonaLinkURL(cmd),
    `persona://link?url=http%3A%2F%2F192.0.2.10%3A18660&tls=18662&fp=${SAMPLE_FP}&machine=laptop&token=jp_link`,
  );
  const parsed = parseConnectInput(cmd);
  assert.equal(parsed.kind, "link-pair");
  assert.equal(parsed.suggestedHub?.url.href, "https://192.0.2.10:18662/");
  assert.deepEqual(parsed.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });
});

test("plain Hub addresses parse without autoSignIn and reject malformed links", () => {
  const plain = parseConnectInput("hub.example.com/persona");
  assert.equal(plain.kind, "hub");
  assert.equal(plain.autoSignIn, false);
  assert.equal(plain.hub.url.href, "https://hub.example.com/persona/");
  assert.throws(() => parseConnectInput(""));
  assert.throws(() => parseConnectInput("persona://pair?url=https%3A%2F%2Fhub.example.com"));
});

test("parseConnectInput accepts schemeless host:port and preserves direct-TLS pin on HTTP(S) token URLs", () => {
  const hostPort = parseConnectInput("hub.example.com:8443/persona");
  assert.equal(hostPort.kind, "hub");
  assert.equal(hostPort.autoSignIn, false);
  assert.equal(hostPort.hub.url.href, "https://hub.example.com:8443/persona/");

  const httpTokenTls = parseConnectInput(`http://192.0.2.10:18660/persona?tls=18662&fp=${SAMPLE_FP}&token=jp_http_tls`);
  assert.equal(httpTokenTls.kind, "hub");
  assert.equal(httpTokenTls.autoSignIn, true);
  assert.equal(httpTokenTls.hub.url.href, "https://192.0.2.10:18662/persona/");
  assert.equal(httpTokenTls.initialURL, "https://192.0.2.10:18662/persona/#token=jp_http_tls");
  assert.deepEqual(httpTokenTls.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });

  const httpsHashPin = parseConnectInput(`https://192.0.2.10:18662/?fp=${SAMPLE_FP}#token=jp_https_pin`);
  assert.equal(httpsHashPin.kind, "hub");
  assert.equal(httpsHashPin.autoSignIn, true);
  assert.equal(httpsHashPin.hub.url.href, "https://192.0.2.10:18662/");
  assert.equal(httpsHashPin.initialURL, "https://192.0.2.10:18662/#token=jp_https_pin");
  assert.deepEqual(httpsHashPin.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });
});

test("parseConnectInput accepts trailing-slash pair links, rejects malformed link URIs, and falls back past empty token/TLS params", () => {
  const slashPair = parseConnectInput("persona://pair/?url=https%3A%2F%2Fhub.example.com%2Fpersona&token=jp_slash");
  assert.equal(slashPair.kind, "hub");
  assert.equal(slashPair.autoSignIn, true);
  assert.equal(slashPair.hub.url.href, "https://hub.example.com/persona/");
  assert.equal(slashPair.initialURL, "https://hub.example.com/persona/#token=jp_slash");

  assert.throws(() => parseConnectInput("persona://pair/extra?url=https%3A%2F%2Fhub.example.com&token=jp_extra"));
  assert.equal(extractPersonaLinkURL("persona://link?token=jp_link#frag"), undefined);
  assert.equal(extractPersonaLinkURL("persona://link?token=jp_link\u0000"), undefined);
  assert.equal(extractPersonaLinkURL("persona://link?token=jp_link\nextra"), undefined);
  assert.throws(() => parseConnectInput("persona://link?token=jp_link#frag"));

  const emptyHashToken = parseConnectInput("https://hub.example.com/persona/?token=jp_query#token=");
  assert.equal(emptyHashToken.kind, "hub");
  assert.equal(emptyHashToken.autoSignIn, true);
  assert.equal(emptyHashToken.hub.url.href, "https://hub.example.com/persona/");
  assert.equal(emptyHashToken.initialURL, "https://hub.example.com/persona/#token=jp_query");

  const emptyQueryPin = parseConnectInput(`http://192.0.2.10:18660/?tls=&fp=&token=jp_pin#tls=18662&fp=${SAMPLE_FP}`);
  assert.equal(emptyQueryPin.kind, "hub");
  assert.equal(emptyQueryPin.autoSignIn, true);
  assert.equal(emptyQueryPin.hub.url.href, "https://192.0.2.10:18662/");
  assert.equal(emptyQueryPin.initialURL, "https://192.0.2.10:18662/#token=jp_pin");
  assert.deepEqual(emptyQueryPin.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });
});

test("persona://pair parses hub, repeatable alt, and repeatable via with validation, dedupe, and 8-entry caps", () => {
  const raw = [
    "persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660",
    "token=jp_mesh",
    "hub=hub-center",
    `fp=${SAMPLE_FP}`,
    "tls=18662",
    "alt=https%3A%2F%2F192.0.2.10%3A18662", // duplicate of upgraded primary
    "alt=https%3A%2F%2F198.51.100.2%3A18662",
    "alt=https%3A%2F%2Fcenter.example.com%2Fpersona",
    "alt=http%3A%2F%2F192.0.2.11%3A18660",
    "alt=ftp%3A%2F%2Fbad.example.com",
    "alt=https%3A%2F%2Fbad.example.com%2F%3Fq%3D1",
    "via=https%3A%2F%2Fmember1.example.com",
    "via=https%3A%2F%2FMEMBER1.EXAMPLE.COM%3A443%2F", // duplicate
    "via=https%3A%2F%2Fmember2.example.com%3A8443%2Fsub",
    "via=http%3A%2F%2Fmember-plain.example.com", // non-HTTPS rejected
    "via=http%3A%2F%2F127.0.0.1%3A18660", // loopback HTTP rejected by default
    "via=https%3A%2F%2Fuser%3Apass%40member3.example.com", // credentials rejected
    "via=https%3A%2F%2Fmember4.example.com%2F%23frag", // fragment rejected
  ].join("&");

  const parsed = parseConnectInput(raw);
  assert.equal(parsed.kind, "hub");
  assert.equal(parsed.hubId, "hub-center");
  assert.equal(usesViaPairing(parsed), true);
  assert.deepEqual(
    (parsed.alt ?? []).map(a => a.url.href),
    [
      "https://198.51.100.2:18662/",
      "https://center.example.com/persona/",
      "http://192.0.2.11:18660/",
    ],
  );
  assert.deepEqual(
    (parsed.via ?? []).map(v => v.url.href),
    [
      "https://member1.example.com/",
      "https://member2.example.com:8443/sub/",
    ],
  );
  // Direct TLS center alt keeps the center's SPKI pin; reverse-proxy alt and via members never inherit it.
  assert.deepEqual(parsed.altPins, { "https://198.51.100.2:18662": SAMPLE_FP });

  // Debug loopback option accepts loopback http:// via only, never non-loopback http://.
  const debugParsed = parseConnectInput(raw, { allowLoopbackHTTP: true });
  assert.equal(debugParsed.kind, "hub");
  assert.deepEqual(
    (debugParsed.via ?? []).map(v => v.url.href),
    [
      "https://member1.example.com/",
      "https://member2.example.com:8443/sub/",
      "http://127.0.0.1:18660/",
    ],
  );

  // Loopback host classification matches iOS HubAddressScope.isLoopback.
  assert.equal(isLoopbackHost("localhost"), true);
  assert.equal(isLoopbackHost("127.0.0.1"), true);
  assert.equal(isLoopbackHost("127.9.8.7"), true);
  assert.equal(isLoopbackHost("::1"), true);
  assert.equal(isLoopbackHost("[::1]"), true);
  assert.equal(isLoopbackHost("::ffff:127.0.0.1"), true);
  assert.equal(isLoopbackHost("::ffff:7f00:1"), true);
  assert.equal(isLoopbackHost("192.0.2.1"), false);
  assert.equal(isLoopbackHost("localhost.evil.test"), false);
  assert.equal(isLoopbackHost("127.0.0.1.evil.test"), false);

  // Legacy links without via or without hub keep usesViaPairing == false.
  assert.equal(usesViaPairing(parseConnectInput("persona://pair?url=https%3A%2F%2Fhub.example.com&token=jp_1")), false);
  assert.equal(usesViaPairing(parseConnectInput("persona://pair?url=https%3A%2F%2Fhub.example.com&token=jp_1&hub=hub-center&alt=https%3A%2F%2Falt.example.com")), false);
  assert.equal(usesViaPairing(parseConnectInput("persona://pair?url=https%3A%2F%2Fhub.example.com&token=jp_1&via=https%3A%2F%2Fmember.example.com")), false);

  // Caps alt and via at 8 unique entries each.
  const manyParams = new URLSearchParams({
    url: "https://center.example.com",
    token: "jp_cap",
    hub: "hub-center",
  });
  for (let i = 1; i <= 12; i++) {
    manyParams.append("alt", `https://alt-${i}.example.com`);
    manyParams.append("via", `https://via-${i}.example.com`);
  }
  const capped = parseConnectInput(`persona://pair?${manyParams.toString()}`);
  assert.equal(capped.kind, "hub");
  assert.equal((capped.alt ?? []).length, 8);
  assert.equal((capped.via ?? []).length, 8);
});

test("parseConnectInput and parsePairCodeReply parse pair-code JSON replies including via array and legacy replies", () => {
  const replyObj = {
    token: "jp_json_token",
    expires_at: "2026-12-04T15:00:00Z",
    url: "http://192.0.2.10:18660",
    hub_id: "hub-center",
    fp: SAMPLE_FP,
    tls_port: 18662,
    alt: ["https://192.0.2.10:18662", "https://198.51.100.5:18662"],
    via: ["https://member1.example.com", "https://member2.example.com", "http://insecure.example.com"],
    pair_url: `persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660&token=jp_json_token&hub=hub-center&fp=${SAMPLE_FP}&tls=18662&via=https%3A%2F%2Fmember1.example.com`,
  };
  for (const parsed of [parseConnectInput(JSON.stringify(replyObj)), parsePairCodeReply(replyObj)]) {
    assert.equal(parsed.kind, "hub");
    assert.equal(parsed.autoSignIn, true);
    assert.equal(parsed.hub.url.href, "https://192.0.2.10:18662/");
    assert.equal(parsed.initialURL, "https://192.0.2.10:18662/#token=jp_json_token");
    assert.equal(parsed.hubId, "hub-center");
    assert.equal(usesViaPairing(parsed), true);
    assert.deepEqual(parsed.pin, { origin: "https://192.0.2.10:18662", fp: SAMPLE_FP });
    assert.deepEqual((parsed.alt ?? []).map(a => a.url.href), ["https://198.51.100.5:18662/"]);
    assert.deepEqual((parsed.via ?? []).map(v => v.url.href), ["https://member1.example.com/", "https://member2.example.com/"]);
  }

  // Legacy JSON reply without via keeps working and leaves via undefined.
  const legacyReply = JSON.stringify({
    token: "jp_legacy_json",
    url: "https://hub.example.com",
    hub_id: "hub-standalone",
    alt: [],
  });
  const legacyParsed = parseConnectInput(legacyReply);
  assert.equal(legacyParsed.kind, "hub");
  assert.equal(legacyParsed.hub.url.href, "https://hub.example.com/");
  assert.equal(legacyParsed.initialURL, "https://hub.example.com/#token=jp_legacy_json");
  assert.equal(legacyParsed.hubId, "hub-standalone");
  assert.equal(legacyParsed.via, undefined);
  assert.equal(usesViaPairing(legacyParsed), false);

  // Computer pairing JSON reply stays link-pair, never treated as app hub sign-in.
  const computerReply = JSON.stringify({
    token: "jp_comp",
    url: "http://192.0.2.10:18660",
    hub_id: "hub-center",
    machine: "workstation",
    pair_url: `persona://link?url=http%3A%2F%2F192.0.2.10%3A18660&tls=18662&fp=${SAMPLE_FP}&machine=workstation&token=jp_comp`,
  });
  const compParsed = parseConnectInput(computerReply);
  assert.equal(compParsed.kind, "link-pair");
});
