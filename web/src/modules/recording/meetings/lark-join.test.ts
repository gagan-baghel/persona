// The Feishu meeting number field (docs/web/web.md "Meetings", Feishu meeting): what the owner types or pastes, shown in
// threes, and the 9 digits the join sends; a meeting link gives its /j/<digits>, anything else is no meeting number.
import { describe, expect, it } from "vitest";
import { groupDigits, meetingDigits, numberField } from "./lark-join";

describe("meeting numbers", () => {
  it("reads 9 digits typed with spaces or dashes", () => {
    expect(meetingDigits("123456789")).toBe("123456789");
    expect(meetingDigits("123 456 789")).toBe("123456789");
    expect(meetingDigits(" 123-456-789 ")).toBe("123456789");
  });

  it("reads the number from a pasted meeting link", () => {
    expect(meetingDigits("https://vc.feishu.cn/j/123456789")).toBe("123456789");
    expect(meetingDigits("https://vc.larksuite.com/j/987654321?from=calendar")).toBe("987654321");
  });

  it("refuses anything that is no 9-digit meeting number", () => {
    expect(meetingDigits("")).toBeNull();
    expect(meetingDigits("12345678")).toBeNull();
    expect(meetingDigits("1234567890")).toBeNull();
    expect(meetingDigits("12345678a")).toBeNull();
    expect(meetingDigits("https://vc.feishu.cn/j/1234567890")).toBeNull();
    expect(meetingDigits("https://example.com/calendar/event")).toBeNull();
  });

  it("shows digits in threes as they are typed, and a link or an invitation as its number", () => {
    expect(groupDigits("123456789")).toBe("123 456 789");
    expect(numberField("1234")).toBe("123 4");
    expect(numberField("123 456 7")).toBe("123 456 7");
    expect(numberField("123-456-789")).toBe("123 456 789");
    expect(numberField("https://vc.feishu.cn/j/123456789")).toBe("123 456 789");
    expect(numberField("Meeting ID: 123 456 789")).toBe("123 456 789");
    // two numbers in the text: which one is not guessed
    expect(numberField("123 456 789 or 987 654 321")).toBe("123 456 789 or 987 654 321");
    expect(numberField("weekly sync")).toBe("weekly sync");
  });
});
