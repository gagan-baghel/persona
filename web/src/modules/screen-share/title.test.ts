// The local tab title of the live screen (#34991): the computer's name and the kind of screen, with the state while
// not live. Tests run in zh-Hans (src/test setup).
import { describe, expect, it } from "vitest";
import { screenTabTitle } from "./title";

describe("screenTabTitle", () => {
  it("names the computer and VNC or video while live", () => {
    expect(screenTabTitle("Studio Desktop", "live", "vnc")).toBe("Studio Desktop · 屏幕(VNC)");
    expect(screenTabTitle("MacBook", "live", "video")).toBe("MacBook · 屏幕(视频)");
  });

  it("adds the connection's state while not live", () => {
    expect(screenTabTitle("Studio Desktop", "checking", "vnc")).toBe("Studio Desktop · 屏幕(VNC) · 连接中");
    expect(screenTabTitle("Studio Desktop", "connecting", "vnc")).toBe("Studio Desktop · 屏幕(VNC) · 连接中");
    expect(screenTabTitle("Studio Desktop", "signin", "vnc")).toBe("Studio Desktop · 屏幕(VNC) · 需要登录");
    expect(screenTabTitle("Studio Desktop", "closed", "vnc")).toBe("Studio Desktop · 屏幕(VNC) · 已断开");
    expect(screenTabTitle("Studio Desktop", "blocked", "vnc")).toBe("Studio Desktop · 屏幕(VNC) · 未连接");
  });
});
