import { afterEach, describe, expect, it, vi } from "vitest";
import { draftSha256, normalizeDraftLineEndings, sha256HexSync } from "./sha256";

describe("draftSha256 and pure-JS SHA-256 fallback", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("matches NIST FIPS 180-4 test vectors synchronously and via Web Crypto", async () => {
    const vectors: [string, string][] = [
      ["", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"],
      ["abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"],
      ["abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq", "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1"],
      ["Hello, world!\nLine 2", "99f2c5031a5777c9e5784dd9bb5b5fa01ea4c5df3b7d4dc54e4158d810bece1a"],
      ["a".repeat(55), "9f4390f8d30c2dd92ec9f095b65e2b9ae9b0a925a5258e241c9f1e910f734318"],
      ["b".repeat(64), "a0fab1377f49a759b57f63318262ebe89fabfc990e8e93ceac2984561482b9d4"],
      ["c".repeat(130), "f2c1e33c0dfa8e85ff10b035ce0b8cba79da1068439e6053b9b7e1dad949f459"],
      ["Ship 🚀🎉 now", "a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d"],
    ];
    for (const [input, expected] of vectors) {
      expect(sha256HexSync(input)).toBe(expected);
      expect(await draftSha256(input)).toBe(expected);
    }
  });

  it("normalizes CRLF and CR line endings identically to LF and matches Go proto.DraftSHA256 on UTF-8 CJK", async () => {
    // i18n-ignore: UTF-8 CJK test vector for SHA-256 parity
    const lf = "第一行\n第二行";
    // i18n-ignore: UTF-8 CJK test vector for SHA-256 parity
    const crlf = "第一行\r\n第二行";
    // i18n-ignore: UTF-8 CJK test vector for SHA-256 parity
    const cr = "第一行\r第二行";
    const want = "61f8655a9b219b9ce122c6c7cd59ad09feac38240699cfec8d0c9b1e81a748ab";
    expect(normalizeDraftLineEndings(crlf)).toBe(lf);
    expect(normalizeDraftLineEndings(cr)).toBe(lf);
    expect(sha256HexSync(lf)).toBe(want);
    expect(sha256HexSync(crlf)).toBe(want);
    expect(await draftSha256(crlf)).toBe(want);
    expect(await draftSha256(cr)).toBe(want);
  });

  it("falls back to pure-JS SHA-256 when crypto.subtle is unavailable on non-HTTPS LAN", async () => {
    const expected = sha256HexSync("LAN outbound draft");
    const cryptoSpy = vi.spyOn(globalThis, "crypto", "get").mockReturnValue(undefined as unknown as Crypto);
    expect(await draftSha256("LAN outbound draft")).toBe(expected);
    cryptoSpy.mockRestore();
  });
});
