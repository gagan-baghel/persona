import { describe, expect, it } from "vitest";
import { initI18n } from "../../../i18n";
import { ApiError } from "../../../lib/api";
import {
  archiveEntryKind,
  archiveErrorCopy,
  archiveTreeCounts,
  buildArchiveTree,
  decodePreviewText,
  defaultExpandedPaths,
  flattenArchiveTree,
  isArchiveFile,
} from "./archive";

describe("archive helpers", () => {
  it("recognizes archive extensions and excludes Office / iWork documents", () => {
    for (const yes of [
      "release.zip", "backup.tar", "pkg.tar.gz", "pkg.tgz", "pkg.tar.bz2", "pkg.tbz2",
      "pkg.tar.xz", "pkg.txz", "pkg.tar.zst", "pkg.tzst", "pack.7z", "pack.rar",
      "app.log.gz", "dump.sql.bz2", "notes.txt.xz", "trace.log.zst",
    ]) {
      expect(isArchiveFile(yes), yes).toBe(true);
    }
    for (const no of [
      "report.docx", "slides.pptx", "budget.xlsx", "doc.odt", "sheet.ods",
      "deck.key", "note.pages", "table.numbers", "readme.md", "photo.png",
    ]) {
      expect(isArchiveFile(no, "application/zip"), no).toBe(false);
    }
  });

  it("builds a sorted directory tree, synthesizes missing parent folders, and filters", () => {
    const roots = buildArchiveTree([
      { path: "project/src/b.ts", name: "b.ts", is_dir: false, size: 120, size_known: true },
      { path: "project/src/a.ts", name: "a.ts", is_dir: false, size: 80, size_known: true },
      { path: "project/README.md", name: "README.md", is_dir: false, size: 40, size_known: true },
    ]);
    expect(roots).toHaveLength(1);
    expect(roots[0].name).toBe("project");
    expect(roots[0].isDir).toBe(true);
    expect(roots[0].childCount).toBe(3);
    // Folder `src` comes before file `README.md`.
    expect(roots[0].children.map((c) => c.name)).toEqual(["src", "README.md"]);
    expect(archiveTreeCounts(roots)).toEqual({ files: 3, folders: 2 });

    const expanded = defaultExpandedPaths(roots);
    expect(expanded.has("project")).toBe(true);
    expect(flattenArchiveTree(roots, expanded).map((n) => n.path)).toEqual([
      "project",
      "project/src",
      "project/README.md",
    ]);

    // Filter expands matching ancestors automatically.
    expect(flattenArchiveTree(roots, new Set(), "a.ts").map((n) => n.path)).toEqual([
      "project",
      "project/src",
      "project/src/a.ts",
    ]);
  });

  it("classifies archive entry preview kinds accurately", () => {
    expect(archiveEntryKind("photo.png")).toBe("image");
    expect(archiveEntryKind("diagram.svg")).toBe("image");
    expect(archiveEntryKind("doc.pdf")).toBe("pdf");
    expect(archiveEntryKind("clip.mp4")).toBe("video");
    expect(archiveEntryKind("song.mp3")).toBe("audio");
    expect(archiveEntryKind("proposal.docx")).toBe("office");
    expect(archiveEntryKind("budget.xlsx")).toBe("workbook");
    // Legacy formats that require server-side LibreOffice stay binary/downloadable inside archives.
    expect(archiveEntryKind("legacy.doc")).toBe("text_or_binary");
    expect(archiveEntryKind("main.go")).toBe("text_or_binary");
  });

  it("decodes valid UTF-8 text and rejects binary bytes with NUL", () => {
    expect(decodePreviewText(new TextEncoder().encode("hello\n世界"))).toBe("hello\n世界");
    expect(decodePreviewText(new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x00]))).toBeNull();
  });

  it("maps error codes to plain localized copy without raw codes or internal method names", async () => {
    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      expect(archiveErrorCopy(new ApiError(409, "old", { code: "node_outdated" }), "list").fallbackToDownload).toBe(true);
      expect(archiveErrorCopy(new ApiError(404, "not found", {}), "list").fallbackToDownload).toBe(true);
      for (const code of ["archive_encrypted", "archive_corrupt", "archive_unsupported", "archive_too_large", "archive_symlink", "archive_invalid_entry"]) {
        const copy = archiveErrorCopy(new ApiError(422, code, { code }), "list");
        expect(copy.fallbackToDownload).toBeFalsy();
        expect(copy.title.length).toBeGreaterThan(0);
        expect(copy.title).not.toContain(code);
        expect(copy.detail).not.toContain(code);
        expect(copy.detail).not.toContain("file.archive");
      }
    }
  });
});
