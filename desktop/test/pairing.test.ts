import assert from "node:assert/strict";
import test from "node:test";
import { appPairingURL } from "../src/pairing.js";
import { parseHubAddress } from "../src/urls.js";
import { NEEDS_YOU_OVERLAY } from "../src/badge-art.js";

const hub = parseHubAddress("https://hub.example/persona");

test("a same-hub app pairing link goes through the existing web sign-in", () => {
  const pairing = appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fhub.example%3A443%2Fpersona&token=jp_example&fp=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA");
  assert.equal(pairing, "https://hub.example/persona/?token=jp_example");

  const directHub = parseHubAddress("https://192.0.2.10:18662/persona");
  const directPairing = appPairingURL(
    directHub,
    "persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660%2Fpersona&tls=18662&fp=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&token=jp_direct",
  );
  assert.equal(directPairing, "https://192.0.2.10:18662/persona/?token=jp_direct");
});

test("an external pairing link cannot hand a token to a different origin", () => {
  assert.equal(appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fother.example&token=jp_example"), undefined);
  assert.equal(appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fhub.example%2Fother&token=jp_example"), undefined);
  assert.equal(appPairingURL(parseHubAddress("https://192.0.2.10:18662"), "persona://pair?url=http%3A%2F%2F192.0.2.10%3A18660&tls=18662&token=jp_unpinned"), undefined);
  assert.equal(appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fhub.example&token="), undefined);
  assert.equal(appPairingURL(hub, "https://hub.example/?token=jp_example"), undefined);
});

test("appPairingURL accepts trailing-slash pair links and rejects extra paths or raw control characters", () => {
  assert.equal(
    appPairingURL(hub, "persona://pair/?url=https%3A%2F%2Fhub.example%2Fpersona&token=jp_slash"),
    "https://hub.example/persona/?token=jp_slash",
  );
  assert.equal(
    appPairingURL(hub, "persona://pair/extra?url=https%3A%2F%2Fhub.example%2Fpersona&token=jp_extra"),
    undefined,
  );
  assert.equal(
    appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fhub.example%2Fpersona&token=jp_ctrl\n"),
    undefined,
  );
  assert.equal(
    appPairingURL(hub, "persona://pair?url=https%3A%2F%2Fhub.example%2Fpersona&token=jp_ctrl\r"),
    undefined,
  );
});

test("appPairingURL matches a hub connected through an alt or via member candidate when hub id is present", () => {
  const member = parseHubAddress("https://member.example.com/");
  const altHub = parseHubAddress("https://alt.example.com:18662/");
  const viaLink = "persona://pair?url=https%3A%2F%2Fcenter.internal%3A18662&hub=hub-center&alt=https%3A%2F%2Falt.example.com%3A18662&via=https%3A%2F%2Fmember.example.com&token=jp_via";

  assert.equal(appPairingURL(member, viaLink), "https://member.example.com/?token=jp_via");
  assert.equal(appPairingURL(member, viaLink, { hubId: "hub-center" }), "https://member.example.com/?token=jp_via");
  assert.equal(appPairingURL(member, viaLink, { hubId: "hub-other" }), undefined);
  assert.equal(appPairingURL(altHub, viaLink), "https://alt.example.com:18662/?token=jp_via");
  assert.equal(appPairingURL(altHub, viaLink, { hubId: "hub-other" }), undefined);

  // Missing hub id refuses via matching (matches iOS usesViaPairing).
  const viaNoHub = "persona://pair?url=https%3A%2F%2Fcenter.internal%3A18662&via=https%3A%2F%2Fmember.example.com&token=jp_via";
  assert.equal(appPairingURL(member, viaNoHub), undefined);

  // Plaintext http:// via is rejected unless loopback HTTP is explicitly allowed.
  const plainMember = parseHubAddress("http://member.example.com/");
  const viaPlain = "persona://pair?url=https%3A%2F%2Fcenter.internal%3A18662&hub=hub-center&via=http%3A%2F%2Fmember.example.com&token=jp_via";
  assert.equal(appPairingURL(plainMember, viaPlain), undefined);
  assert.equal(appPairingURL(plainMember, viaPlain, { allowLoopbackHTTP: true }), undefined);

  const loopbackMember = parseHubAddress("http://127.0.0.1:18661/");
  const viaLoopback = "persona://pair?url=http%3A%2F%2F127.0.0.1%3A18660&hub=hub-center&via=http%3A%2F%2F127.0.0.1%3A18661&token=jp_loop";
  assert.equal(appPairingURL(loopbackMember, viaLoopback), undefined);
  assert.equal(appPairingURL(loopbackMember, viaLoopback, { allowLoopbackHTTP: true }), "http://127.0.0.1:18661/?token=jp_loop");
});

test("a pairing link without a hub id can sign in at the active LAN address", () => {
  const lan = parseHubAddress("http://home.example:18660/persona");
  const raw = "persona://pair?url=https://hub.example/persona&alt=http://home.example:18660/persona&token=jp_lan";
  assert.equal(appPairingURL(lan, raw), "http://home.example:18660/persona/?token=jp_lan");
  assert.equal(appPairingURL(parseHubAddress("http://home.example:18660"), raw), undefined);
});

test("the Windows overlay is a visible local asset", () => {
  assert.ok(NEEDS_YOU_OVERLAY.startsWith("data:image/svg+xml;base64,"));
  const svg = Buffer.from(NEEDS_YOU_OVERLAY.split(",")[1]!, "base64").toString("utf8");
  assert.match(svg, /<circle[^>]*fill="#df3f3f"/);
});
