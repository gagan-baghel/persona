import { expect, it, vi } from "vitest";
import { pdfUnits } from "./compare";

const { getDocument } = vi.hoisted(() => ({ getDocument: vi.fn() }));
vi.mock("pdfjs-dist", () => ({ getDocument, GlobalWorkerOptions: {} }));
vi.mock("pdfjs-dist/build/pdf.worker.min.mjs?url", () => ({ default: "worker" }));

it("destroys the PDF loading task when a page fails", async () => {
  const destroy = vi.fn();
  getDocument.mockReturnValue({ promise: Promise.resolve({ numPages: 1, getPage: async () => { throw new Error("Page unavailable"); } }), destroy });
  await expect(pdfUnits(new ArrayBuffer(1))).rejects.toThrow("Page unavailable");
  expect(destroy).toHaveBeenCalledOnce();
});

it("rejects an incomplete PDF comparison before fetching pages", async () => {
  const getPage = vi.fn();
  const destroy = vi.fn();
  getDocument.mockReturnValue({ promise: Promise.resolve({ numPages: 2, getPage }), destroy });
  await expect(pdfUnits(new ArrayBuffer(1), undefined, 1)).rejects.toThrow();
  expect(getPage).not.toHaveBeenCalled();
  expect(destroy).toHaveBeenCalledOnce();
});
