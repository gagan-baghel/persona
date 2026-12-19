// @vitest-environment jsdom
// The pictures that sign their URLs (#29512): an Inbox avatar, a composer attachment and a photo's thumbnail each keep
// the newest signed URL they showed, never their first one once it has expired (the browser would fetch it again: 401).
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../lib/api";
import { resetSignedURLCache } from "../lib/url-sign";
import { acrossExpiry, expiringUrlSign } from "../test/url-sign-clock";
import { AttachedPhotos } from "../views/chat/AttachedPhotos";
import { Monogram } from "../views/inbox/InboxParts";
import { AttachmentTray } from "./AttachmentTray";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let sign: ReturnType<typeof expiringUrlSign>;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  vi.useFakeTimers({ now: new Date("2026-12-11T05:00:00Z"), toFake: ["Date"] });
  resetSignedURLCache();
  setToken("tok-test");
  sign = expiringUrlSign();
  vi.stubGlobal("fetch", sign.fetch);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetSignedURLCache();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** Two copies of `picture` (the second only when `both`), each drawn again on every step. */
function across(picture: (copy: string) => ReactNode) {
  let tick = 0;
  return acrossExpiry({
    render: async (both) => {
      tick++;
      act(() => root.render(
        <>
          <div data-copy="first" data-tick={tick}>{picture(`first-${tick}`)}</div>
          {both && <div data-copy="second" data-tick={tick}>{picture(`second-${tick}`)}</div>}
        </>,
      ));
      await flush();
    },
    shown: () => host.querySelector("[data-copy=first] img")?.getAttribute("src"),
    advance: (ms) => vi.setSystemTime(Date.now() + ms),
  });
}

function expectNoExpiredURL([first, middle, last]: (string | null | undefined)[]) {
  expect(sign.sigOf(first), "signed at first").not.toBe("");
  expect(middle, "took the newer URL").not.toBe(first);
  expect(last, "went back to its first URL").not.toBe(first);
  expect(sign.expired(last), "shows an expired URL").toBe(false);
}

describe("signed pictures past their URL's life", () => {
  it("an Inbox avatar keeps its newest URL", async () => {
    expectNoExpiredURL(await across((key) => <Monogram key="avatar" name={key} avatarURL="/api/v1/avatars/lark/cm93?lark_account=7" size={28} />));
  });

  it("a composer attachment keeps its newest URL", async () => {
    const url = "/api/v1/machines/example-machine/files/download?path=%2Fw%2Fphoto.png&inline=1";
    expectNoExpiredURL(await across((key) => <AttachmentTray attachments={[{ id: "photo", name: key, url }]} />));
  });

  it("a photo's thumbnail keeps its newest URL", async () => {
    const thumb = (path: string, size: number) => `/api/v1/machines/example-machine/files/thumb?path=${encodeURIComponent(path)}&size=${size}`;
    const download = (path: string) => `/api/v1/machines/example-machine/files/download?path=${encodeURIComponent(path)}&inline=1`;
    expectNoExpiredURL(await across(() => (
      <AttachedPhotos paths={["/w/photo.png"]} mid="example-machine" sid="example-session" resolveThumbURL={thumb} resolveDownloadURL={download} />
    )));
  });
});
