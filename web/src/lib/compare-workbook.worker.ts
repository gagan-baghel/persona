import * as XLSX from "xlsx";
import { workbookText, type WorkbookText } from "./workbook-text";
import { DocumentPreviewLimit, WORKBOOK_ROWS } from "./document-preview-limits";
import type { SheetReply } from "./sheet-worker";

self.onmessage = ({ data }: MessageEvent<{ bytes: ArrayBuffer }>) => {
  let reply: SheetReply<WorkbookText>;
  try {
    const workbook = XLSX.read(new Uint8Array(data.bytes), { type: "array", dense: true, sheetRows: WORKBOOK_ROWS, cellHTML: false });
    reply = { sheets: workbookText(XLSX, workbook) };
  } catch (error) {
    reply = error instanceof DocumentPreviewLimit ? { limited: true } : { error: error instanceof Error ? error.message : String(error) };
  }
  self.postMessage(reply);
};
