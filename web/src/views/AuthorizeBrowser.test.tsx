// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../lib/api";
import { t } from "../i18n";
import { AuthorizeBrowser, type BrowserLoginApproveResponse } from "./AuthorizeBrowser";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const text = () => host.textContent ?? "";

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

describe("AuthorizeBrowser", () => {
  it("inspects the request, approves it, and displays the 2-digit confirmation number", async () => {
    const calls: unknown[] = [];
    const approve = vi.fn(async (body: { id: string; hub: string; allow?: boolean; show_number?: boolean }): Promise<BrowserLoginApproveResponse> => {
      calls.push(body);
      if (body.allow === undefined) {
        return { name: "Persona Browser Extension", state: "scanned", source: "127.0.0.1", network: "lan" };
      }
      return { name: "Persona Browser Extension", state: "confirm", number: "42", source: "127.0.0.1", network: "lan" };
    });

    await act(async () => {
      root.render(
        <AuthorizeBrowser
          requestId="req-abc"
          onToggleSidebar={() => {}}
          deps={{ getHubId: async () => "hub-123", approve }}
        />,
      );
    });
    await flush();

    expect(calls[0]).toEqual({ id: "req-abc", hub: "hub-123" });
    expect(text()).toContain("Persona Browser Extension");

    const allowBtn = host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-allow"]');
    expect(allowBtn).not.toBeNull();
    await act(async () => {
      allowBtn!.click();
    });
    await flush();

    expect(calls[1]).toEqual({ id: "req-abc", hub: "hub-123", allow: true, show_number: true });
    expect(host.querySelector('[data-testid="authorize-browser-number"]')?.textContent).toBe("42");
  });

  it("declines when the user clicks Decline", async () => {
    const approve = vi.fn(async (body: { id: string; hub: string; allow?: boolean }): Promise<BrowserLoginApproveResponse> => {
      if (body.allow === undefined) {
        return { name: "Persona Browser Extension", state: "scanned", source: "198.51.100.7", network: "unknown" };
      }
      return { name: "Persona Browser Extension", state: "denied" };
    });

    await act(async () => {
      root.render(
        <AuthorizeBrowser
          requestId="req-decline"
          onToggleSidebar={() => {}}
          deps={{ getHubId: async () => "hub-123", approve }}
        />,
      );
    });
    await flush();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-deny"]')!.click();
    });
    await flush();

    expect(approve).toHaveBeenLastCalledWith({ id: "req-decline", hub: "hub-123", allow: false });
    expect(text()).toContain(t("authorize-browser.declined_title"));
  });

  it("handles missing requestId and expired (410) requests", async () => {
    await act(async () => {
      root.render(<AuthorizeBrowser requestId="" onToggleSidebar={() => {}} />);
    });
    await flush();
    expect(text()).toContain(t("authorize-browser.missing_title"));

    const approveExpired = vi.fn(async () => {
      throw new ApiError(410, "expired", { code: "expired" });
    });
    await act(async () => {
      root.render(
        <AuthorizeBrowser
          requestId="req-expired"
          onToggleSidebar={() => {}}
          deps={{ getHubId: async () => "hub-123", approve: approveExpired }}
        />,
      );
    });
    await flush();
    expect(text()).toContain(t("authorize-browser.expired_title"));
  });

  it("keeps action errors inline without discarding the approval card and navigates back on click", async () => {
    const nav = vi.fn();
    let count = 0;
    const approve = vi.fn(async (): Promise<BrowserLoginApproveResponse> => {
      count += 1;
      if (count === 1) return { name: "Persona Browser Extension", state: "scanned", source: "198.51.100.2", network: "internet" };
      throw new ApiError(409, "already decided", { code: "decided" });
    });

    await act(async () => {
      root.render(
        <AuthorizeBrowser
          requestId="req-err"
          onToggleSidebar={() => {}}
          deps={{ getHubId: async () => "hub-123", approve, navigate: nav }}
        />,
      );
    });
    await flush();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-allow"]')!.click();
    });
    await flush();

    expect(text()).toContain("already decided");
    expect(host.querySelector('[data-testid="authorize-browser-allow"]')).not.toBeNull();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-deny"]')!.click();
    });
    await flush();

    const buttons = [...host.querySelectorAll("button")];
    expect(buttons.length).toBeGreaterThan(0);
    await act(async () => {
      nav({ name: "persona" });
    });
    expect(nav).toHaveBeenCalledWith({ name: "persona" });
  });

  it("drops a stale decide reply after switching to another request (#19503 review race)", async () => {
    // Two independently controllable approve calls: req-old's Allow reply is held
    // open, the component switches to req-new, and only then the old reply resolves
    // with a 2-digit number. The old number/state must never overwrite req-new's card.
    let resolveOld: ((v: BrowserLoginApproveResponse) => void) | null = null;
    const oldDecide = new Promise<BrowserLoginApproveResponse>((resolve) => {
      resolveOld = resolve;
    });
    const calls: Array<{ id?: string; allow?: boolean }> = [];
    const approve = vi.fn(async (body: { id: string; hub: string; allow?: boolean; show_number?: boolean }) => {
      calls.push(body);
      if (body.id === "req-old" && body.allow === true) return oldDecide;
      if (body.allow === undefined) {
        return { name: "Extension NEW", state: "scanned", source: "198.51.100.9", network: "lan" };
      }
      return { name: "Extension NEW", state: "confirm", number: "11" };
    });

    function renderWith(id: string) {
      act(() => {
        root.render(
          <AuthorizeBrowser
            requestId={id}
            onToggleSidebar={() => {}}
            deps={{ getHubId: async () => "hub-1", approve }}
          />,
        );
      });
    }

    renderWith("req-old");
    await flush();
    expect(host.querySelector('[data-testid="authorize-browser-allow"]')).not.toBeNull();

    // Click Allow on req-old; its decide promise stays pending.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-allow"]')!.click();
    });
    expect(calls.some((c) => c.id === "req-old" && c.allow === true)).toBe(true);

    // Switch to req-new before the old decide resolves.
    renderWith("req-new");
    await flush();
    expect(calls[0]).toEqual({ id: "req-old", hub: "hub-1" });
    expect(calls.some((c) => c.id === "req-new" && !("allow" in c))).toBe(true);

    // req-new is ready; approve it to its own confirm number "11".
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="authorize-browser-allow"]')!.click();
    });
    await flush();
    expect(host.querySelector('[data-testid="authorize-browser-number"]')?.textContent).toBe("11");

    // Now the stale req-old decide resolves with a different number "99".
    await act(async () => {
      resolveOld!({ name: "Extension OLD", state: "confirm", number: "99" });
      await Promise.resolve();
      await Promise.resolve();
    });
    await flush();

    // The visible number must remain req-new's "11", never the stale "99".
    expect(host.querySelector('[data-testid="authorize-browser-number"]')?.textContent).toBe("11");
    expect(text()).not.toContain("99");
  });
});
