// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";

const apiMock = vi.fn();
const navigateMock = vi.fn();
const signURLMock = vi.fn();
const downloadHubFileMock = vi.fn();

vi.mock("../lib/api", async (orig) => {
  const actual = await orig<typeof import("../lib/api")>();
  return {
    ...actual,
    api: (...args: unknown[]) => apiMock(...args),
    fileDownloadURL: (mid: string, path: string, cwd?: string, opts?: { inline?: boolean }) =>
      `/api/v1/machines/${encodeURIComponent(mid)}/file/download?path=${encodeURIComponent(path)}${cwd ? `&cwd=${encodeURIComponent(cwd)}` : ""}${opts?.inline ? "&inline=1" : ""}`,
  };
});

vi.mock("../lib/router", () => ({
  navigate: (...args: unknown[]) => navigateMock(...args),
}));

vi.mock("../lib/url-sign", () => ({
  signURL: (...args: unknown[]) => signURLMock(...args),
  downloadHubFile: (...args: unknown[]) => downloadHubFileMock(...args),
}));

import { FileOpenPage } from "./FileOpenPage";

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

beforeEach(() => {
  apiMock.mockReset();
  navigateMock.mockReset();
  signURLMock.mockReset();
  downloadHubFileMock.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("FileOpenPage", () => {
  it("rejects forbidden or token-bearing targets without calling signURL", async () => {
    await act(async () => {
      root.render(<FileOpenPage route={{ name: "file-open", target: "/api/v1/auth/tokens" }} />);
    });
    await flush();
    expect(signURLMock).not.toHaveBeenCalled();
    expect(host.textContent).toContain(t("file-open.invalid_link"));

    await act(async () => {
      root.render(<FileOpenPage route={{ name: "file-open", target: "/api/v1/machines/m1/file/download?path=a&token=jd_bad" }} />);
    });
    await flush();
    expect(signURLMock).not.toHaveBeenCalled();
    expect(host.textContent).toContain(t("file-open.invalid_link"));
  });

  it.each(["/workspace/example:28", "/workspace/example%20file.txt", "/workspace/example#28.txt"])(
    "keeps the already-resolved filename %s when signing a browser handoff", async (path) => {
      apiMock.mockResolvedValue({ stats: [{ kind: "file" }] });
      signURLMock.mockResolvedValue("/download?sig=v1.test");
      vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
      await act(async () => root.render(<FileOpenPage route={{ name: "file-open", mid: "remote-node", path, inline: true }} />));
      await flush();
      expect(signURLMock).toHaveBeenCalledWith(
        `/api/v1/machines/remote-node/file/download?path=${encodeURIComponent(path)}&inline=1`,
        expect.objectContaining({ fresh: true }),
      );
    },
  );

  it("redirects directories to the machine files view", async () => {
    apiMock.mockResolvedValue({ stats: [{ kind: "dir" }] });
    await act(async () => {
      root.render(<FileOpenPage route={{ name: "file-open", mid: "m1", path: "/repo/docs", inline: true }} />);
    });
    await flush();
    expect(navigateMock).toHaveBeenCalledWith({ name: "machine", mid: "m1", subview: "files", path: "/repo/docs" }, true);
    expect(signURLMock).not.toHaveBeenCalled();
  });

  it("triggers a signed download and renders the download-started card for non-inline files", async () => {
    apiMock.mockResolvedValue({ stats: [{ kind: "file" }] });
    signURLMock.mockResolvedValue("/api/v1/machines/m1/file/download?path=%2Frepo%2Fnotes.txt&inline=1&sig=v1.abc");

    const clicks: { href: string; download: string }[] = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function clickSpy(this: HTMLAnchorElement) {
      clicks.push({ href: this.getAttribute("href") ?? "", download: this.download });
    };
    try {
      await act(async () => {
        root.render(<FileOpenPage route={{ name: "file-open", mid: "m1", path: "/repo/notes.txt", inline: true }} />);
      });
      await flush();
    } finally {
      HTMLAnchorElement.prototype.click = origClick;
    }

    expect(signURLMock).toHaveBeenCalledWith(
      "/api/v1/machines/m1/file/download?path=%2Frepo%2Fnotes.txt&inline=1",
      expect.objectContaining({ fresh: true }),
    );
    expect(clicks).toEqual([
      { href: "/api/v1/machines/m1/file/download?path=%2Frepo%2Fnotes.txt&inline=1&sig=v1.abc", download: "notes.txt" },
    ]);
    expect(host.textContent).toContain("notes.txt");
    expect(host.textContent).toContain(t("file-open.download_started"));
  });
});
