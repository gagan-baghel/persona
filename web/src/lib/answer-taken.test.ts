import { describe, expect, it } from "vitest";
import { ApiError } from "./api";
import { answerTaken, recordedRefusal } from "./answer-taken";

describe("answer-taken (#25289)", () => {
  it("reads delivered: pending as on its way, none as handed to the supervisor, else as taken", () => {
    expect(answerTaken("pending")).toBe("pending");
    expect(answerTaken("none")).toBe("recorded");
    expect(answerTaken(undefined)).toBe("accepted");
    expect(answerTaken("")).toBe("accepted");
  });

  it("knows a refusal the hub kept the answer through, and only that", () => {
    const err = (status: number, body: Record<string, unknown>) => new ApiError(status, "refused", body);
    expect(recordedRefusal(err(423, { code: "dialog_open", delivered: "none", recorded: true }))).toBe(true);
    expect(recordedRefusal(err(409, { code: "dialog_open", delivered: "none", recorded: true }))).toBe(true);
    expect(recordedRefusal(err(423, { code: "dialog_open", delivered: "none" }))).toBe(false);
    expect(recordedRefusal(err(502, { code: "send_in_doubt", delivered: "unknown" }))).toBe(false);
    expect(recordedRefusal(new Error("network"))).toBe(false);
  });
});
