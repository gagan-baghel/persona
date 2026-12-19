import { describe, expect, it } from "vitest";
import { parseAnsi, stripAnsi } from "./ansi";

// Text a terminal wrote must read as plain text: no colour, no prompt records, no control bytes; line structure kept.
describe("stripAnsi", () => {
  it("leaves plain text alone", () => {
    expect(stripAnsi("")).toBe("");
    expect(stripAnsi("API Error: 401 invalid x-api-key")).toBe("API Error: 401 invalid x-api-key");
    expect(stripAnsi("进度 ok 😀\nsecond\tline")).toBe("进度 ok 😀\nsecond\tline");
  });

  it("drops colour and cursor CSI sequences, private and intermediate modes too", () => {
    expect(stripAnsi("\u001b[1;32mok\u001b[0m")).toBe("ok");
    expect(stripAnsi("\u001b[?25lhidden\u001b[?25h")).toBe("hidden");
    expect(stripAnsi("\u001b[38:2:255:0:0mred\u001b[m")).toBe("red");
    expect(stripAnsi("\u001b[1 qcursor")).toBe("cursor");
    expect(stripAnsi("a\u001b[1;3")).toBe("a"); // unterminated
  });

  it("drops OSC records: title, hyperlink, shell integration, clipboard", () => {
    expect(stripAnsi("a\u001b]0;title\u0007b")).toBe("ab");
    expect(stripAnsi("a\u001b]8;;https://example.test\u001b\\link\u001b]8;;\u001b\\b")).toBe("alinkb");
    expect(stripAnsi("\u001b]1337;RemoteHost=dev@workstation\u0007\u001b]1337;CurrentDir=/Users/dev\u0007done")).toBe("done");
    expect(stripAnsi("\u001b]52;c;aGVsbG8=\u0007x")).toBe("x");
    expect(stripAnsi("a\u001b]0;title\u009cb")).toBe("ab");
  });

  it("drops DCS, SOS, PM and APC payloads", () => {
    expect(stripAnsi("a\u001bPq#0;2;0;0;0\u001b\\b")).toBe("ab");
    expect(stripAnsi("a\u001bXsos\u001b\\b")).toBe("ab");
    expect(stripAnsi("a\u001b^pm\u001b\\b")).toBe("ab");
    expect(stripAnsi("a\u001b_apc\u001b\\b")).toBe("ab");
  });

  it("drops the C1 forms", () => {
    expect(stripAnsi("a\u009b1;32mok\u009b0mb")).toBe("aokb");
    expect(stripAnsi("a\u009d0;title\u0007b")).toBe("ab");
    expect(stripAnsi("a\u0090data\u009cb")).toBe("ab");
    expect(stripAnsi("a\u009fapc\u009cb")).toBe("ab");
  });

  it("terminates C1 OSC and string sequences on 7-bit ST without swallowing trailing text", () => {
    expect(stripAnsi("a\u009d0;title\u001b\\b")).toBe("ab");
    expect(stripAnsi("a\u0090dcs\u001b\\b")).toBe("ab");
    expect(stripAnsi("a\u009fapc\u001b\\b")).toBe("ab");
  });

  it("drops two-byte ESC sequences and a lone ESC", () => {
    expect(stripAnsi("a\u001b=b")).toBe("ab");
    expect(stripAnsi("a\u001b(Bb")).toBe("ab");
    expect(stripAnsi("a\u001b7b\u001b8c")).toBe("abc");
    expect(stripAnsi("a\u001bMb")).toBe("ab");
    expect(stripAnsi("a\u001b")).toBe("a");
  });

  it("keeps line structure and drops other controls", () => {
    expect(stripAnsi("a\r\nb")).toBe("a\nb");
    expect(stripAnsi("a\rb")).toBe("a\nb");
    expect(stripAnsi("a\u0000\u0007\u000b\u000c\u001f\u007f\u0085b")).toBe("ab");
    expect(stripAnsi("a\tb\nc")).toBe("a\tb\nc");
    // U+00A0 is not a C1 control.
    expect(stripAnsi("a b")).toBe("a b");
  });

  it("handles an unterminated OSC at the end of the line or text without swallowing later lines", () => {
    expect(stripAnsi("before\u001b]1337;CurrentDir=/Users/dev")).toBe("before");
    expect(stripAnsi("\u001b]1337;CurrentDir=/Users/dev\nError: no such file")).toBe("\nError: no such file");
    expect(stripAnsi("\u009d1337;CurrentDir=/Users/dev\nError: no such file")).toBe("\nError: no such file");
  });
});

describe("parseAnsi", () => {
  it("returns null for plain text without ESC", () => {
    expect(parseAnsi("hello world\nline 2")).toBeNull();
  });

  it("parses foreground colors, bold/dim/italic/underline, and reset", () => {
    const runs = parseAnsi("\u001b[1;32mPASS\u001b[0m plain \u001b[3;31mFAIL\u001b[39m end\u001b[0m");
    expect(runs).toEqual([
      { text: "PASS", fg: "text-green", bold: true },
      { text: " plain " },
      { text: "FAIL", fg: "text-red", italic: true },
      { text: " end", italic: true },
    ]);
  });

  it("strips non-SGR CSI sequences and skips extended 38;5/38;2 parameters", () => {
    const runs = parseAnsi("\u001b[2K\u001b[38;5;208mwarn\u001b[0m \u001b[38;2;10;20;30mrgb\u001b[0m");
    expect(runs).toEqual([{ text: "warn rgb" }]);
  });

  it("strips OSC, DCS/APC, private/intermediate CSI, two-byte ESC, C1 escapes, and truncated CSI", () => {
    const input =
      "\u001b[?25l\u001b]8;;https://example.test\u0007\u001b[32mlink\u001b[0m\u001b]8;;\u0007" +
      "\u001b[>4;2m\u001b[1 q \u001b(B\u001b_apc\u001b\\ok\r\nnext\u001b[?25h\u001b[1;3";
    expect(parseAnsi(input)).toEqual([
      { text: "link", fg: "text-green" },
      { text: " ok\nnext" },
    ]);
    expect(parseAnsi("\u009b1;31mERR\u009b0m")).toEqual([{ text: "ERR", fg: "text-red", bold: true }]);
  });

  it("handles colon-separated SGR subparameters and skips 58 underline-color parameters", () => {
    expect(parseAnsi("\u001b[1;4:3;38:2:255:0:0;58:5:196mwarn\u001b[4:0;59m ok\u001b[0m")).toEqual([
      { text: "warn", bold: true, underline: true },
      { text: " ok", bold: true },
    ]);
    expect(parseAnsi("\u001b[58;5;31mplain\u001b[0m \u001b[58;2;1;2;3mtext\u001b[0m")).toEqual([
      { text: "plain text" },
    ]);
  });

  it("clears previous fg on extended 38 colors while keeping fg across 48/58 and C1 ST", () => {
    expect(parseAnsi("\u001b[31mred\u001b[38;5;208morange\u001b[0m")).toEqual([
      { text: "red", fg: "text-red" },
      { text: "orange" },
    ]);
    expect(parseAnsi("\u001b[31mred\u001b[38;2;0;128;255mblue\u001b[0m")).toEqual([
      { text: "red", fg: "text-red" },
      { text: "blue" },
    ]);
    expect(parseAnsi("\u001b[31mred\u001b[38:2::0:128:255mblue\u001b[38:5:208m2\u001b[0m")).toEqual([
      { text: "red", fg: "text-red" },
      { text: "blue2" },
    ]);
    expect(parseAnsi("\u001b[31mred\u001b[48;5;236mbg\u001b[58;5;32mul\u001b[0m")).toEqual([
      { text: "redbgul", fg: "text-red" },
    ]);
    expect(parseAnsi("\u009d0;title\u001b\\\u001b[32mok\u001b[0m")).toEqual([
      { text: "ok", fg: "text-green" },
    ]);
  });

  it("ignores CSI m sequences with private parameter markers anywhere in the parameter list", () => {
    expect(parseAnsi("\u001b[31;?mplain\u001b[0m")).toEqual([{ text: "plain" }]);
  });
});
