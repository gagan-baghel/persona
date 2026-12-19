import { useCallback } from "react";
import type { ModuleFilePreviewProps } from "../../core/module-host";
import { t } from "../../i18n";
import { extOf } from "../../lib/files";
import { viewKind } from "../../lib/file-panels";
import { bytes } from "../../lib/format";
import { prepareWorkbookBytes } from "../../lib/document-archive";
import { WORKBOOK_INPUT_BYTES, DocumentPreviewLimit } from "../../lib/document-preview-limits";
import { fileBytes } from "../../views/session/files/file-data";
import { workerSheets } from "../../lib/sheet-worker";
import { SheetLoader } from "../../views/session/files/SheetLoader";
import { OfficeView } from "./OfficeView";

export function OfficePreview(props: ModuleFilePreviewProps) {
  const { mid, cwd, file } = props;
  const workbook = useCallback(async (signal: AbortSignal) => {
    if (file.size > WORKBOOK_INPUT_BYTES) throw new Error(t("session-files-fileview.sheet_too_large", { size: bytes(file.size) }));
    try {
      const data = await fileBytes(mid, file, cwd, signal, WORKBOOK_INPUT_BYTES);
      const prepared = await prepareWorkbookBytes(data, extOf(file.name), signal);
      signal.throwIfAborted();
      return await workerSheets(new Worker(new URL("./workbook.worker.ts", import.meta.url), { type: "module" }), { bytes: prepared }, signal);
    } catch (error) {
      if (error instanceof DocumentPreviewLimit) throw new Error(t("office.preview_limit"));
      throw error;
    }
  }, [mid, cwd, file]);
  if (viewKind(file) === "workbook") {
    return <SheetLoader file={file} workbook={workbook} fallback={extOf(file.name) === "numbers" ? <OfficeView {...props} /> : undefined} />;
  }
  return <OfficeView {...props} />;
}
