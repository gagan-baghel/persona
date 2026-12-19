import { createHash, webcrypto } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";
import { worktreeCredentialDigest } from "./worktree-digest";

afterEach(() => vi.unstubAllGlobals());

describe("worktree credential SHA-256", () => {
  it.each(["", "abc", "a".repeat(55), "a".repeat(56), "a".repeat(63), "a".repeat(64), "a".repeat(65), "a".repeat(1000), "token-🔑-é"])(
    "matches SHA-256 across padding boundaries and UTF-8 (%#)", async (input) => {
      const expected = createHash("sha256").update(input).digest("hex");
      vi.stubGlobal("crypto", { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) });
      expect(await worktreeCredentialDigest(input)).toBe(expected);
      vi.stubGlobal("crypto", webcrypto);
      expect(await worktreeCredentialDigest(input)).toBe(expected);
    },
  );
});
