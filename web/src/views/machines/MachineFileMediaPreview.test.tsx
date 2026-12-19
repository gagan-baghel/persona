// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const onDownloadLinkClickMock = vi.fn();

vi.mock("../../lib/url-sign", async (orig) => {
  const actual = await orig<typeof import("../../lib/url-sign")>();
  return {
    ...actual,
    onDownloadLinkClick: (...args: unknown[]) => onDownloadLinkClickMock(...args),
  };
});

import { fileDownloadURL } from "../../lib/api";
import { fileOpenRoutePath } from "../../lib/url-sign";
import { LARGE_PDF_PREVIEW_BYTES } from "./fileMedia";
import { MachineFileMediaPreview } from "./MachineFileMediaPreview";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  onDownloadLinkClickMock.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("MachineFileMediaPreview large-PDF gate", () => {
  it("routes the large-PDF gate Download anchor through fileOpenRoutePath and onDownloadLinkClick without any token in href", () => {
    const filePath = "/srv/docs/manual-24mb.pdf";
    const resolveDownloadURL = (path: string, opts: { inline?: boolean }) => fileDownloadURL("m1", path, "", opts);
    const rawDownload = resolveDownloadURL(filePath, { inline: false });

    act(() => {
      root.render(
        <MachineFileMediaPreview
          mid="m1"
          path={filePath}
          name="manual-24mb.pdf"
          size={LARGE_PDF_PREVIEW_BYTES + 4 * 1024 * 1024}
          mime="application/pdf"
          kind="pdf"
          formatSize={(b) => `${Math.round(b / (1024 * 1024))} MB`}
          resolveDownloadURL={resolveDownloadURL}
        />,
      );
    });

    const gate = host.querySelector('[data-testid="media-pdf-gate"]');
    expect(gate).not.toBeNull();
    const link = gate?.querySelector<HTMLAnchorElement>("a[download]");
    expect(link).not.toBeNull();

    const href = link?.getAttribute("href") ?? "";
    expect(href).toBe(fileOpenRoutePath(rawDownload, { download: true, name: "manual-24mb.pdf" }));
    expect(href).not.toContain("token=");
    expect(href).not.toContain("/api/v1/");
    expect(link?.getAttribute("download")).toBe("manual-24mb.pdf");

    act(() => {
      link!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
    });
    expect(onDownloadLinkClickMock).toHaveBeenCalledTimes(1);
    expect(onDownloadLinkClickMock.mock.calls[0][1]).toBe(rawDownload);
    expect(onDownloadLinkClickMock.mock.calls[0][2]).toBe("manual-24mb.pdf");
  });
});
