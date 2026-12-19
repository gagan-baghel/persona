import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "./types";

const mocks = vi.hoisted(() => ({ api: vi.fn(), ask: vi.fn(), refresh: vi.fn(), navigate: vi.fn(), panel: vi.fn(), toast: vi.fn() }));
vi.mock("../i18n", () => ({ t: (key: string) => key }));
vi.mock("../ui/atoms", () => ({ toast: mocks.toast }));
vi.mock("./api", () => ({ api: mocks.api, enc: encodeURIComponent, errorText: String, sessionPath: (mid: string, sid: string) => `/machines/${mid}/sessions/${sid}` }));
vi.mock("./node-ask", () => ({ askChoice: mocks.ask }));
vi.mock("./panel", () => ({ openPanel: mocks.panel }));
vi.mock("./router", () => ({ navigate: mocks.navigate }));
vi.mock("./store", () => ({ refresh: mocks.refresh }));
vi.mock("./conversation-page", () => ({ conversationPage: (sid: string) => ({ name: "persona", sid }) }));
import { promoteSideQuestion } from "./side-question-promote";

const side = { machine_id: "m", session_id: "side" } as Session;
beforeEach(() => {
  vi.clearAllMocks();
  mocks.ask.mockResolvedValue("primary");
  mocks.api.mockResolvedValue({ session_id: "side" });
  mocks.refresh.mockResolvedValue(undefined);
});

describe("promoting a side question", () => {
  it("opens the Agent directly even before cached parent links catch up", async () => {
    await promoteSideQuestion(side);
    expect(mocks.api).toHaveBeenCalledWith("/machines/m/sessions/side/fork", { method: "POST", json: { promote_side: true } });
    expect(mocks.navigate).toHaveBeenCalledWith({ name: "session", mid: "m", sid: "side", standalone: true });
  });

  it("keeps an Assistant on its own conversation page", async () => {
    await promoteSideQuestion({ ...side, assistant: true });
    expect(mocks.api).toHaveBeenCalledWith("/assistant/conversations/side/aside/promote", { method: "POST", json: {} });
    expect(mocks.navigate).toHaveBeenCalledWith({ name: "persona", sid: "side" });
  });

  it("leaves the side intact when confirmation is canceled", async () => {
    mocks.ask.mockResolvedValue("secondary");
    await promoteSideQuestion(side);
    expect(mocks.api).not.toHaveBeenCalled();
    expect(mocks.panel).not.toHaveBeenCalled();
    expect(mocks.navigate).not.toHaveBeenCalled();
  });

  it("keeps the current page and reports a failed promotion", async () => {
    mocks.api.mockRejectedValueOnce(new Error("still working"));
    await promoteSideQuestion(side);
    expect(mocks.toast).toHaveBeenCalledWith("side-question.promote_failed", "error");
    expect(mocks.navigate).not.toHaveBeenCalled();
  });
});
