import type { WorkBook } from "xlsx";
import { DOCUMENT_TEXT_CHARS, DocumentPreviewLimit, WORKBOOK_SHEETS } from "./document-preview-limits";

export interface WorkbookText { name: string; text: string }

/** A workbook's sheets as rows of tab-separated cells. */
export function workbookText(XLSX: typeof import("xlsx"), wb: WorkBook, remainingCells = 125_000): WorkbookText[] {
  if (wb.SheetNames.length > WORKBOOK_SHEETS) throw new DocumentPreviewLimit();
  let chars = 0;
  return wb.SheetNames.filter((name) => Boolean(wb.Sheets?.[name])).map((name) => {
    const sheet = wb.Sheets[name];
    const ref = sheet["!ref"];
    if (sheet["!fullref"] && sheet["!fullref"] !== ref) throw new DocumentPreviewLimit();
    if (ref) {
      const { s, e } = XLSX.utils.decode_range(ref);
      remainingCells -= (e.r - s.r + 1) * (e.c - s.c + 1);
      if (remainingCells < 0) throw new DocumentPreviewLimit();
      for (let row = s.r; row <= e.r; row++) {
        for (let col = s.c; col <= e.c; col++) {
          const cell = sheet["!data"] ? sheet["!data"][row]?.[col] : sheet[XLSX.utils.encode_cell({ r: row, c: col })];
          chars += (cell ? String(cell.w ?? cell.v ?? cell.f ?? "").length : 0) + 1;
          if (chars > DOCUMENT_TEXT_CHARS) throw new DocumentPreviewLimit();
        }
      }
    }
    return { name, text: XLSX.utils.sheet_to_csv(sheet, { FS: "\t", blankrows: false }) };
  });
}
