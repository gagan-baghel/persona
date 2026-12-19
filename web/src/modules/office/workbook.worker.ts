import * as XLSX from "xlsx";
import { workbookSheets } from "../../lib/sheets";
import type { SheetReply } from "../../lib/sheet-worker";
import { DocumentPreviewLimit, WORKBOOK_ROWS } from "../../lib/document-preview-limits";

self.onmessage = ({ data }: MessageEvent<{ bytes: ArrayBuffer }>) => {
  let reply: SheetReply;
  try {
    const wb = XLSX.read(new Uint8Array(data.bytes), { type: "array", dense: true, sheetRows: WORKBOOK_ROWS, cellDates: true, cellStyles: true, cellHTML: false });
    reply = { sheets: workbookSheets(XLSX, wb) };
  } catch (err) {
    reply = err instanceof DocumentPreviewLimit ? { limited: true } : { error: err instanceof Error ? err.message : String(err) };
  }
  self.postMessage(reply);
};
