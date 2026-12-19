import { describe, expect, it } from "vitest";
import { checkSignInInput } from "./login-link";

describe("checkSignInInput (G3: tell a typo from a rejected link)", () => {
  it("accepts a Persona sign-in link with a non-empty token in the fragment or query", () => {
    expect(checkSignInInput("https://hub.example.com/#token=jp_abc123").kind).toBe("ready");
    expect(checkSignInInput("  https://hub.example.com/?token=jd_xyz  ")).toEqual({
      kind: "ready",
      value: "https://hub.example.com/?token=jd_xyz",
    });
    expect(checkSignInInput("http://hub.lan:18660/#token=jp_lan").kind).toBe("ready");
    expect(checkSignInInput("persona://pair?url=https%3A%2F%2Fhub.example.com&token=abc").kind).toBe("ready");
  });

  it("accepts a bare long credential (master/device/pairing token)", () => {
    expect(checkSignInInput("a".repeat(48)).kind).toBe("ready");
    expect(checkSignInInput("jp_" + "a".repeat(64)).kind).toBe("ready");
  });

  it("flags a plain word or short text as malformed", () => {
    expect(checkSignInInput("hello")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("not-a-link")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("https://hub.example.com/has space")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("ftp://hub.example.com/#token=x")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("").kind).toBe("malformed");
  });

  it("flags an http(s) URL without a token parameter as not a Persona sign-in link", () => {
    expect(checkSignInInput("https://example.com/some/page")).toEqual({ kind: "not_signin_link" });
    expect(checkSignInInput("https://hub.example.com/settings")).toEqual({ kind: "not_signin_link" });
  });

  it("flags an empty token parameter as malformed (round-2 finding 8)", () => {
    expect(checkSignInInput("https://hub.example.com/#token=")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("https://hub.example.com/?token=")).toEqual({ kind: "malformed" });
    expect(checkSignInInput("https://hub.example.com/#token=%20")).toEqual({ kind: "malformed" });
  });

  it("requires a token on persona:// pairing links (round-2 finding 8)", () => {
    expect(checkSignInInput("persona://pair")).toEqual({ kind: "not_signin_link" });
    expect(checkSignInInput("persona://pair?url=https%3A%2F%2Fhub.example.com")).toEqual({ kind: "not_signin_link" });
    expect(checkSignInInput("persona://pair?token=")).toEqual({ kind: "malformed" });
  });
});
