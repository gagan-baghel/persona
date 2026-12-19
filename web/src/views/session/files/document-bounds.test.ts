import { afterEach, expect, it, vi } from "vitest";
import { fileBytes } from "./file-data";
import { rangeReader } from "./file-range";

const file = { name: "budget.xls", path: "/budget.xls", is_dir: false, truncated: false, size: 3 };
const signal = new AbortController().signal;
afterEach(() => vi.unstubAllGlobals());

it("cancels an ordinary chunked document as soon as the actual byte budget is exceeded", async () => {
  const cancel = vi.fn();
  let next = 0;
  const chunks = ["ab", "cd", "ef"];
  const body = new ReadableStream({ pull(controller) {
    if (next === chunks.length) controller.close();
    else controller.enqueue(new TextEncoder().encode(chunks[next++]));
  }, cancel }, { highWaterMark: 0 });
  vi.stubGlobal("fetch", async () => new Response(body));
  await expect(fileBytes("demo", file, undefined, signal, 3)).rejects.toThrow();
  expect(cancel).toHaveBeenCalledOnce();
  expect(next).toBe(2);
});

it("accepts exact inline bytes and rejects a growing document before decoding", async () => {
  const decode = vi.spyOn(globalThis, "atob");
  try {
    const inline = { ...file, data: btoa("abcd") };
    await expect(fileBytes("demo", inline, undefined, signal, 3)).rejects.toThrow();
    expect(decode).not.toHaveBeenCalled();
    expect(new Uint8Array(await fileBytes("demo", inline, undefined, signal, 4))).toEqual(new TextEncoder().encode("abcd"));
  } finally { decode.mockRestore(); }
});

it("decodes only the aligned base64 groups needed for an inline iWork range", async () => {
  const data = btoa("abcdefghijkl");
  const decode = vi.spyOn(globalThis, "atob");
  try {
    expect(new TextDecoder().decode(await rangeReader("demo", { ...file, size: 12, data }, undefined, signal)(4, 8))).toBe("efgh");
    expect(decode).toHaveBeenCalledWith(data.slice(4, 12));
  } finally { decode.mockRestore(); }
});
