// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
const mocks = vi.hoisted(() => ({ blob: vi.fn() }));
vi.mock("../../lib/api", async original => ({ ...await original<typeof import("../../lib/api")>(), apiBlob: mocks.blob }));
vi.mock("../chat/ImageViewer", () => ({ ImageViewer: ({ images }: { images: {src:string}[] }) => <div data-viewer>{images[0].src}</div> }));
import { ConnectorPicture } from "./ConnectorPicture";
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root; let host: HTMLDivElement;
beforeEach(() => {
 host=document.createElement("div");document.body.append(host);root=createRoot(host);
 mocks.blob.mockReset();
 URL.createObjectURL=vi.fn(()=>"blob:example-image");URL.revokeObjectURL=vi.fn();
});
afterEach(async()=>{await act(async()=>root.unmount());host.remove();});
const draw=async()=>{await act(async()=>root.render(<ConnectorPicture id="larkcli" media={{kind:"image",ref:"om_example/img_example"}} manager="example-manager" />));};
it("retries failed authenticated reads and opens a local blob in the viewer",async()=>{
 mocks.blob.mockRejectedValueOnce(new Error("unavailable")).mockResolvedValue(new Blob(["image"],{type:"image/png"}));
 await draw();expect(host.querySelector("img")).toBeNull();
 await act(async()=>host.querySelector("button")!.click());
 expect(mocks.blob).toHaveBeenCalledTimes(2);
 const [path,init]=mocks.blob.mock.calls[1];
 expect(path).toBe("/connectors/larkcli/media?ref=om_example%2Fimg_example");
 expect(JSON.stringify(init.headers)).toContain("example-manager");
 expect(host.querySelector("img")?.src).toBe("blob:example-image");
 expect(host.innerHTML).not.toContain("token=");
 await act(async()=>host.querySelector("button")!.click());
 expect(host.querySelector("[data-viewer]")?.textContent).toBe("blob:example-image");
 await act(async()=>root.render(null));expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:example-image");
});
it("exposes a retry after image decoding fails",async()=>{
 mocks.blob.mockResolvedValue(new Blob(["image"]));await draw();
 await act(async()=>host.querySelector("img")!.dispatchEvent(new Event("error")));
 expect(host.querySelector("img")).toBeNull();
 await act(async()=>host.querySelector("button")!.click());expect(mocks.blob).toHaveBeenCalledTimes(2);
});

it("does not download a mounted picture until it enters the viewport",async()=>{
 let intersect: IntersectionObserverCallback=()=>{};
 vi.stubGlobal("IntersectionObserver",class {
  constructor(callback: IntersectionObserverCallback){intersect=callback;}
  observe(){} disconnect(){}
 });
 mocks.blob.mockResolvedValue(new Blob(["image"]));
 try {
  await draw();expect(mocks.blob).not.toHaveBeenCalled();
  await act(async()=>intersect([{isIntersecting:false} as IntersectionObserverEntry],{} as IntersectionObserver));
  expect(mocks.blob).not.toHaveBeenCalled();
  await act(async()=>intersect([{isIntersecting:true} as IntersectionObserverEntry],{} as IntersectionObserver));
  expect(mocks.blob).toHaveBeenCalledTimes(1);
  expect(host.querySelector("img")?.src).toBe("blob:example-image");
  await act(async()=>intersect([{isIntersecting:true} as IntersectionObserverEntry],{} as IntersectionObserver));
  expect(mocks.blob).toHaveBeenCalledTimes(1);
 } finally {vi.unstubAllGlobals();}
});

it("does not start a download when a hidden picture is unmounted",async()=>{
 mocks.blob.mockResolvedValue(new Blob(["image"]));
 let intersect: IntersectionObserverCallback=()=>{};
 vi.stubGlobal("IntersectionObserver",class {
  constructor(callback: IntersectionObserverCallback){intersect=callback;}
  observe(){} disconnect(){}
 });
 try {
  await draw();await act(async()=>root.render(null));
  await act(async()=>intersect([{isIntersecting:true} as IntersectionObserverEntry],{} as IntersectionObserver));
  expect(mocks.blob).not.toHaveBeenCalled();
 } finally {vi.unstubAllGlobals();}
});
