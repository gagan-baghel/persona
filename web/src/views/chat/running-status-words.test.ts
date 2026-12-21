import { describe, expect, it } from "vitest";
import { retryWords } from "./running-status-words";

describe("retryWords (#30411)", () => {
  it("says which retry this is when no maximum is known, and the attempt out of the maximum when it is", () => {
    expect(retryWords({ retry_error: "stream reading error: unexpected EOF", retry_attempt: 2 })).toBe("正在重试（第 1 次）· 和模型服务的连接断了…");
    expect(retryWords({ retry_error: "stream reading error: stream idle timeout (5m0s): context deadline exceeded", retry_attempt: 3 })).toBe("正在重试（第 2 次）· 请求超时…");
    // A runtime that counts the first attempt as 1 still reads as the first retry.
    expect(retryWords({ retry_error: "API Error", retry_attempt: 1 })).toBe("正在重试（第 1 次）· 模型请求失败…");
    expect(retryWords({ retry_error: "429 Too Many Requests", retry_attempt: 5, retry_max: 10 })).toContain("5/10");
  });

  it("is null for a line that is no retry", () => {
    expect(retryWords(null)).toBeNull();
    expect(retryWords({ verb: "Generating" })).toBeNull();
    expect(retryWords({ retry_error: "x", retry_attempt: 0 })).toBeNull();
    expect(retryWords({ retry_attempt: 2, retry_max: 10 })).toBeNull();
  });
});
