import { describe, expect, it } from "vitest";
import { DEFAULT_VNC_PORT, desktopEntry, desktopVNCPort, showsDesktop, showsScreen, type MachineDesktop } from "./computer";

// A Linux computer's own desktop over VNC (#18142): the web follows the iOS app's rules (DesktopSection.entry).
const vnc: MachineDesktop = { vnc: true, port: 5901, version: "RFB 003.008", security_types: [2] };

describe("Linux desktop VNC entry", () => {
  it("offers VNC for an online computer whose VNC answered while the live screen is on", () => {
    expect(desktopEntry({ online: true, desktop: vnc }, true)).toBe("vnc");
    expect(showsDesktop({ online: true, desktop: vnc })).toBe(true);
    expect(showsScreen({ online: true, desktop: vnc })).toBe(true);
  });

  it("shows nothing offline, with the module off, or without a desktop", () => {
    expect(desktopEntry({ online: false, desktop: vnc }, true)).toBe("hidden");
    expect(desktopEntry({ online: true, desktop: vnc }, false)).toBe("hidden");
    expect(desktopEntry({ online: true }, true)).toBe("hidden");
    expect(showsScreen({ online: false, desktop: vnc })).toBe(false);
  });

  it("says when no VNC server answered", () => {
    expect(desktopEntry({ online: true, desktop: { vnc: false } }, true)).toBe("noServer");
    expect(showsScreen({ online: true, desktop: { vnc: false } })).toBe(false);
  });

  it("explains a server whose only sign-ins the viewer can't do, and lets an unread list through", () => {
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [18] } }, true)).toBe("unsupported");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [18, 19] } }, true)).toBe("vnc");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [1] } }, true)).toBe("vnc");
    // XVP (22) wants a target the sign-in form does not ask for; noVNC takes the server's first type it knows.
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [22] } }, true)).toBe("unsupported");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [22, 2] } }, true)).toBe("unsupported");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [18, 22, 2] } }, true)).toBe("unsupported");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [2, 22] } }, true)).toBe("vnc");
    expect(desktopEntry({ online: true, desktop: { ...vnc, security_types: [18, 2, 22] } }, true)).toBe("vnc");
    expect(desktopEntry({ online: true, desktop: { vnc: true } }, true)).toBe("vnc");
  });

  it("connects to the reported port, 5900 only when none is reported", () => {
    expect(desktopVNCPort(vnc)).toBe(5901);
    expect(desktopVNCPort({ port: 15900 })).toBe(15900);
    expect(desktopVNCPort({})).toBe(DEFAULT_VNC_PORT);
    expect(desktopVNCPort(undefined)).toBe(5900);
    expect(desktopVNCPort({ port: 0 })).toBe(5900);
    expect(desktopVNCPort({ port: 70000 })).toBe(5900);
  });
});
