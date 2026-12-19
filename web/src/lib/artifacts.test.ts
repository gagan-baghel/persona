import { describe, expect, it } from "vitest";
import {
  artifactStatePageUsage,
  artifactStateScopeUsage,
  isSafeArtifactClaimUrl,
  isSafeArtifactReturnTo,
  isSafePreviewUrl,
  type ArtifactStateUsageDTO,
} from "./artifacts";

const USAGE: ArtifactStateUsageDTO = {
  mine_bytes: 120,
  mine_keys: 2,
  public_read_bytes: 96,
  public_read_keys: 1,
  guest_append_bytes: 421,
  guest_append_keys: 2,
};

describe("page data usage", () => {
  it("reads each scope's bytes and keys, visitors' entries included", () => {
    expect(artifactStateScopeUsage(USAGE, "mine")).toEqual({ bytes: 120, keys: 2 });
    expect(artifactStateScopeUsage(USAGE, "public-read")).toEqual({ bytes: 96, keys: 1 });
    expect(artifactStateScopeUsage(USAGE, "guest-append")).toEqual({ bytes: 421, keys: 2 });
  });

  it("sums a page's usage across every scope, so the parts add up to the page's total", () => {
    const total = artifactStatePageUsage(USAGE);
    expect(total).toEqual({ bytes: 637, keys: 5 });
    const parts = (["mine", "public-read", "guest-append"] as const).map((scope) => artifactStateScopeUsage(USAGE, scope));
    expect(parts.reduce((sum, part) => sum + part.bytes, 0)).toBe(total.bytes);
    expect(parts.reduce((sum, part) => sum + part.keys, 0)).toBe(total.keys);
  });

  it("counts only visitors' entries on a page that holds nothing else", () => {
    const visitorsOnly: ArtifactStateUsageDTO = {
      mine_bytes: 0,
      mine_keys: 0,
      public_read_bytes: 0,
      public_read_keys: 0,
      guest_append_bytes: 421,
      guest_append_keys: 2,
    };
    expect(artifactStatePageUsage(visitorsOnly)).toEqual({ bytes: 421, keys: 2 });
  });

  it("reads a hub that predates visitors' entries as holding none", () => {
    const older: ArtifactStateUsageDTO = { mine_bytes: 10, mine_keys: 1, public_read_bytes: 5, public_read_keys: 1 };
    expect(artifactStateScopeUsage(older, "guest-append")).toEqual({ bytes: 0, keys: 0 });
    expect(artifactStatePageUsage(older)).toEqual({ bytes: 15, keys: 2 });
  });
});

describe("artifact URL validators (#28327)", () => {
  const APP = "https://app.example.com";

  it("accepts valid external-origin preview URLs and rejects traversal, userinfo, control chars, and empty tokens", () => {
    for (const ok of [
      "https://pages.example.com/p/tok_123/",
      "https://pages.example.com/p/tok_123",
      "https://pages.example.com/s/tok_123/index.html?v=2#top",
      "http://127.0.0.1:8080/p/tok_123/dir/file%20name.html",
      "https://pages.example.com/s/tok_123/notes..v2.html",
    ]) {
      expect(isSafePreviewUrl(ok, APP), ok).toBe(true);
    }

    for (const bad of [
      "",
      "   ",
      `${APP}/p/tok_123/`,
      "javascript:alert(1)",
      "https://pages.example.com/p/",
      "https://pages.example.com/s/",
      "https://trusted.example@evil.example/p/tok_123/",
      "https://user:pass@pages.example.com/p/tok_123/",
      "https://@pages.example.com/p/tok_123/",
      "https://pages.example.com/p/tok_123/\tindex.html",
      "https://pages.example.com/p/tok_123/index.html\n",
      "https://pages.example.com/p/tok_123/\x00",
      "https://pages.example.com/p/tok_123/../other",
      "https://pages.example.com/p/tok_123/%2e%2e/other",
      "https://pages.example.com/p/%2e%2e/other",
      "https://pages.example.com/p/./other",
      "https://pages.example.com/p/tok_123/a%2fb",
      "https://pages.example.com/p/tok_123/a%5cb",
      "https://pages.example.com/p/tok_123/%ZZ",
      "https://pages.example.com/p/tok_123/a%0db",
    ]) {
      expect(isSafePreviewUrl(bad, APP), bad).toBe(false);
    }
  });

  it("accepts valid claim URLs and rejects userinfo, control chars, traversal, and blank c params", () => {
    for (const ok of [
      "https://pages.example.com/s/tok_abc/__persona/claim?c=one_time_code",
      "http://[::1]:8443/s/tok_abc/__persona/claim?c=code123",
    ]) {
      expect(isSafeArtifactClaimUrl(ok, APP), ok).toBe(true);
    }

    for (const bad of [
      `${APP}/s/tok_abc/__persona/claim?c=one_time_code`,
      "https://trusted.example@evil.example/s/tok_abc/__persona/claim?c=1",
      "https://user:pass@pages.example.com/s/tok_abc/__persona/claim?c=1",
      "https://@pages.example.com/s/tok_abc/__persona/claim?c=1",
      "https://pages.example.com/s/tok_abc/__persona/claim?c=",
      "https://pages.example.com/s/tok_abc/__persona/claim?c=%20%20",
      "https://pages.example.com/s/tok_abc/__persona/claim?c=1\r\n",
      "https://pages.example.com/s/tok_abc\t/__persona/claim?c=1",
      "https://pages.example.com/s/%2e%2e/__persona/claim?c=1",
      "https://pages.example.com/s/./__persona/claim?c=1",
      "https://pages.example.com/s/tok%2fabc/__persona/claim?c=1",
      "https://pages.example.com/s/tok%5cabc/__persona/claim?c=1",
      "https://pages.example.com/s/tok%ZZ/__persona/claim?c=1",
      "https://pages.example.com/s/tok/sub/../__persona/claim?c=1",
    ]) {
      expect(isSafeArtifactClaimUrl(bad, APP), bad).toBe(false);
    }
  });

  it("accepts clean /s/<token>/... return_to paths and rejects encoded traversal, dot segments, malformed escapes, and control chars", () => {
    for (const ok of [
      "/s/tok_abc/",
      "/s/tok_abc/page?tab=1#section",
      "/s/tok_abc/dir/file%20name.html",
      "/s/tok_abc/v1..2/notes.html",
    ]) {
      expect(isSafeArtifactReturnTo(ok), ok).toBe(true);
    }

    for (const bad of [
      null,
      undefined,
      "",
      "//evil.example/s/tok/",
      "/s/tok",
      "/s//page",
      "/s/tok/../other",
      "/s/tok/%2e%2e/%2e%2e/admin",
      "/s/%2e%2e/other/x",
      "/s/tok/a%2f..%2f..%2fb",
      "/s/tok/%5c..",
      "/s/./x",
      "/s/tok/./x",
      "/s/tok/%2e/x",
      "/s/tok/%ZZ/x",
      "/s/tok/page\r\n",
      "/s/tok/page\t",
      "/s/tok/page\x00",
      "/s/tok/a%00b",
    ]) {
      expect(isSafeArtifactReturnTo(bad), String(bad)).toBe(false);
    }
  });
});
