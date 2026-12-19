import JSZip from "jszip";
import * as XLSX from "xlsx";
import { expect, it, vi } from "vitest";
import { compareDocumentLines, workbookUnits } from "./compare";
import { workbookSheets } from "./sheets";
import { deckHTML } from "./pptx";

it("shows the start of a 5000 by 12 workbook when its display text reaches the budget", async () => {
  const { prepareWorkbookBytes } = await import("./document-archive");
  const rows = Array.from({ length: 5000 }, (_, row) => Array.from({ length: 12 }, (_, column) => `Record ${row}, field ${column}`.padEnd(48, ".")));
  const workbook = XLSX.utils.book_new();
  XLSX.utils.book_append_sheet(workbook, XLSX.utils.aoa_to_sheet(rows), "Records");
  const bytes = XLSX.write(workbook, { type: "array", bookType: "xlsx" });
  const prepared = await prepareWorkbookBytes(bytes, "xlsx", new AbortController().signal);
  const [preview] = workbookSheets(XLSX, XLSX.read(prepared, { type: "array", dense: true }));
  expect(preview.cut).toBe(true);
  expect(preview.rows[0]).toEqual(rows[0]);
  expect(preview.rows.length).toBeLessThan(rows.length);
  expect(preview.rows.length).toBeGreaterThan(3000);
});

it("keeps cells visible when columns, merges or sheet count exceed the display budget", () => {
  const sheet = XLSX.utils.aoa_to_sheet([["Start"]]);
  sheet["!ref"] = "A1:AMK4";
  sheet["!merges"] = Array.from({ length: 2049 }, () => XLSX.utils.decode_range("A2:B2"));
  const names = Array.from({ length: 129 }, (_, index) => `Tab ${index}`);
  const previews = workbookSheets(XLSX, { SheetNames: names, Sheets: Object.fromEntries(names.map(name => [name, sheet])) });
  expect(previews).toHaveLength(128);
  expect(previews[0]).toMatchObject({ cut: true, cols: 1024 });
  expect(previews[0].rows[0]).toEqual(["Start"]);
  expect(previews[0].merges.length).toBeLessThanOrEqual(2048);
});

it("hands parsers only stored entries rebuilt from an ordinary compressed archive", async () => {
  const { prepareDocumentArchive } = await import("./document-archive");
  const zip = new JSZip();
  zip.file("word/document.xml", "<report/>", { createFolders: false });
  const bytes = await zip.generateAsync({ type: "arraybuffer", compression: "DEFLATE" });
  expect(new DataView(bytes).getUint16(8, true)).toBe(8);
  const stored = await prepareDocumentArchive(bytes, new AbortController().signal);
  expect(new DataView(stored).getUint16(8, true)).toBe(0);
  expect(await (await JSZip.loadAsync(stored)).file("word/document.xml")!.async("string")).toBe("<report/>");
});

it("counts actual streamed output for a valid compressed entry", async () => {
  const { inflatePreviewEntry } = await import("./zip-range");
  const text = new TextEncoder().encode("Quarterly report");
  const compressed = new Uint8Array(await new Response(new Blob([text]).stream().pipeThrough(new CompressionStream("deflate-raw"))).arrayBuffer());
  expect(await inflatePreviewEntry(compressed, text.length - 1)).toBeNull();
  expect(await inflatePreviewEntry(compressed, text.length)).toEqual(text);
});

it("counts a reused slide background each time it enters the rendered frame", () => {
  const slide = { shapes: [], bgImage: "data:image/png;base64,iVBORw0KGgo=" };
  const deck = { width: 100, height: 100, slides: [slide] };
  const one = deckHTML(deck).length;
  expect(() => deckHTML({ ...deck, slides: [slide, slide] }, one)).toThrow();
  expect(deckHTML(deck, one)).toHaveLength(one);
});

it("charges only requested parts, once per part, with individual and aggregate limits", async () => {
  const { readDocumentZip } = await import("./document-archive");
  const zip = new JSZip();
  zip.file("report.xml", "<report/>");
  zip.file("notes.txt", "notes");
  const bytes = await zip.generateAsync({ type: "arraybuffer" });
  const limits = { entries: 2, partBytes: 9, totalBytes: 14 };
  const open = (overrides = {}) => readDocumentZip(bytes, new AbortController().signal, { ...limits, ...overrides });
  await expect(open({ entries: 1 })).rejects.toThrow();
  const individual = await open({ partBytes: 8 });
  await expect(individual.file("notes.txt")!.async("string")).resolves.toBe("notes");
  await expect(individual.file("report.xml")!.async("string")).rejects.toThrow();
  const aggregate = await open({ totalBytes: 13 });
  expect(await aggregate.file("report.xml")!.async("string")).toBe("<report/>");
  expect(await aggregate.file("report.xml")!.async("string")).toBe("<report/>");
  await expect(aggregate.file("notes.txt")!.async("string")).rejects.toThrow();
});

it("accounts for cells across sheets before CSV conversion", () => {
  const sheet = XLSX.utils.aoa_to_sheet([["Team", "Total"], ["West", 12]]);
  const book = { SheetNames: ["May", "June"], Sheets: { May: sheet, June: sheet } };
  const csv = vi.fn(XLSX.utils.sheet_to_csv);
  const reader = { ...XLSX, utils: { ...XLSX.utils, sheet_to_csv: csv } };
  expect(() => workbookUnits(reader, book, 7)).toThrow();
  expect(csv.mock.calls.length).toBeLessThan(2);
  expect(workbookUnits(reader, book, 8)).toHaveLength(2);
});

it.each(["xlsx", "xlsb", "ods", "xls"] as const)("preserves a small %s workbook through the parser boundary", async format => {
  const { prepareWorkbookBytes } = await import("./document-archive");
  const sheet = XLSX.utils.aoa_to_sheet([["Month", "Sales"], ["June", 12]]);
  const workbook = { SheetNames: ["Summary"], Sheets: { Summary: sheet } };
  const bytes = XLSX.write(workbook, { type: "array", bookType: format, compression: true });
  const prepared = await prepareWorkbookBytes(bytes, format, new AbortController().signal);
  expect(workbookUnits(XLSX, XLSX.read(prepared, { type: "array", dense: true }))[0].lines).toEqual(["Month\tSales", "June\t12"]);
});

it.each([[13, 4], [26, 4, 0], [27, 4, 0, 0, 0]])("admits IWA copy tag %i at the decoded part and package limits", async (...copy) => {
  const { prepareWorkbookBytes } = await import("./document-archive");
  const may = Array.from(new TextEncoder().encode("May "));
  const frame = [0, 6 + copy.length, 0, 0, 11, 12, ...may, ...copy];
  const zip = new JSZip();
  zip.file("Index/Document.iwa", Uint8Array.from([...frame, ...frame]));
  zip.file("Index/Labels.iwa", Uint8Array.from(frame));
  const bytes = await zip.generateAsync({ type: "arraybuffer" });
  const prepare = (partBytes: number, totalBytes: number) => prepareWorkbookBytes(bytes, "numbers", new AbortController().signal, { partBytes, totalBytes });
  const prepared = await prepare(22, 33);
  const labels = await (await JSZip.loadAsync(prepared)).file("Index/Labels.iwa")!.async("uint8array");
  expect(labels).toEqual(Uint8Array.of(0, 13, 0, 0, 11, 40, ...new TextEncoder().encode("May May May")));
  await expect(prepare(21, 33)).rejects.toThrow();
  await expect(prepare(22, 32)).rejects.toThrow();
});

it("marks a row-limited preview and refuses to compare it as a complete workbook", () => {
  const sheet = XLSX.utils.aoa_to_sheet([["Total"], [12], [17]]);
  const book = { SheetNames: ["Sales"], Sheets: { Sales: sheet } };
  const bytes = XLSX.write(book, { type: "array", bookType: "xlsx" });
  const partial = XLSX.read(bytes, { type: "array", sheetRows: 2 });
  expect(workbookSheets(XLSX, partial)[0]).toMatchObject({ rows: [["Total"], ["12"]], cut: true });
  expect(() => workbookUnits(XLSX, partial)).toThrow();
});

it("declines document changes above the edit budget and retains a small diff", () => {
  const before = [{ label: "Report", lines: ["one", "two"] }];
  const after = [{ label: "Report", lines: ["one", "new"] }];
  expect(compareDocumentLines(before, after, 1)).toBeNull();
  expect(compareDocumentLines(before, after, 2)?.at(-1)).toMatchObject({ kind: "add", text: "new" });
});
