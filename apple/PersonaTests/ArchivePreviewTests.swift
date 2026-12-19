import Foundation
import Testing
@testable import Persona

/// Archive preview model, response decoding, tree building, error mapping and viewer wiring (#23801).
@MainActor
struct ArchivePreviewTests {
    // MARK: Format matching

    @Test func matchesSupportedArchivesAndExcludesOfficeDocuments() {
        for name in [
            "release.zip", "BUILD.ZIP", "bundle.tar", "app.tar.gz", "app.tgz",
            "logs.tar.bz2", "logs.tbz2", "logs.tbz", "pkg.tar.xz", "pkg.txz",
            "dump.tar.zst", "dump.tzst", "pack.7z", "files.rar",
            "trace.gz", "trace.bz2", "trace.xz", "trace.zst", "  spaced.tar.gz \n",
        ] {
            #expect(ArchiveFileType.matches(name), "expected archive: \(name)")
        }
        for doc in [
            "report.docx", "macro.docm", "template.dotx", "deck.pptx", "deck.pptm",
            "slides.ppsx", "theme.potx", "sheet.xlsx", "sheet.xlsm", "sheet.xlsb",
            "doc.odt", "calc.ods", "impress.odp", "memo.pages", "budget.numbers", "keynote.key",
        ] {
            #expect(!ArchiveFileType.matches(doc), "document should keep its own viewer: \(doc)")
        }
        for other in ["README.md", "main.swift", "photo.png", "manual.pdf", "Makefile", ".zip", ""] {
            #expect(!ArchiveFileType.matches(other), "not an archive: \(other)")
        }
    }

    // MARK: Response decoding

    @Test func decodesArchiveListingAndEntries() throws {
        let json = """
        {
          "path": "/Users/example/releases/app-v1.tar.gz",
          "name": "app-v1.tar.gz",
          "format": "tar.gz",
          "size": 48120,
          "revision": "rev-42",
          "total_entries": 4,
          "unsafe_entries": 2,
          "max_entry_bytes": 52428800,
          "entries": [
            {
              "path": "app-v1/README.md",
              "name": "README.md",
              "is_dir": false,
              "size": 1200,
              "size_known": true,
              "compressed_size": 640,
              "mtime": "2026-11-10T08:30:00Z",
              "mime": "text/markdown"
            },
            {
              "path": "app-v1/secrets.txt",
              "name": "secrets.txt",
              "is_dir": false,
              "size": 256,
              "size_known": true,
              "mtime": "2026-11-10T08:30:00.500Z",
              "encrypted": true
            },
            {
              "path": "app-v1/latest",
              "name": "latest",
              "is_dir": false,
              "size": 0,
              "size_known": false,
              "mtime": "0001-01-01T00:00:00Z",
              "symlink": true,
              "link_target": "README.md"
            },
            {
              "path": "app-v1/docs/",
              "name": "docs",
              "is_dir": true,
              "size": 0,
              "size_known": true,
              "mtime": "not-a-date"
            }
          ]
        }
        """
        let listing = try JSONDecoder().decode(ArchiveListing.self, from: Data(json.utf8))
        #expect(listing.path == "/Users/example/releases/app-v1.tar.gz")
        #expect(listing.name == "app-v1.tar.gz")
        #expect(listing.format == "tar.gz")
        #expect(listing.size == 48120)
        #expect(listing.revision == "rev-42")
        #expect(listing.totalEntries == 4)
        #expect(listing.unsafeEntries == 2)
        #expect(listing.maxEntryBytes == 52_428_800)
        #expect(listing.entries.count == 4)

        #expect(listing.entries[0].compressedSize == 640)
        #expect(listing.entries[0].mtime != nil)
        #expect(listing.entries[0].mime == "text/markdown")
        #expect(listing.entries[1].encrypted)
        #expect(listing.entries[1].mtime != nil)
        #expect(listing.entries[2].symlink)
        #expect(listing.entries[2].linkTarget == "README.md")
        #expect(listing.entries[2].mtime == nil) // year 0001 zero time ignored
        #expect(!listing.entries[2].sizeKnown)
        #expect(listing.entries[3].isDir)
        #expect(listing.entries[3].mtime == nil) // malformed date ignored
    }

    @Test func decodesMinimalListingDefaults() throws {
        let listing = try JSONDecoder().decode(ArchiveListing.self, from: Data(#"{"path":"/tmp/empty.zip"}"#.utf8))
        #expect(listing.name == "empty.zip")
        #expect(listing.entries.isEmpty)
        #expect(listing.unsafeEntries == 0)
        #expect(listing.maxEntryBytes == 0)
    }

    // MARK: Tree building, flattening and filtering

    @Test func buildsSortedTreeWithSynthesizedParentsAndCounts() {
        let dirTime = Date(timeIntervalSince1970: 1_760_000_000)
        let entries: [ArchiveEntry] = [
            ArchiveEntry(path: "/src/file10.swift", size: 100),
            ArchiveEntry(path: "src/file2.swift", size: 50),
            ArchiveEntry(path: "src/nested/deep.txt", size: 12),
            ArchiveEntry(path: "src/", isDir: true, mtime: dirTime),
            ArchiveEntry(path: "src/file2.swift", size: 999), // duplicate ignored
            ArchiveEntry(path: "/", isDir: true), // empty after trimming ignored
            ArchiveEntry(path: "README.md", size: 300),
            ArchiveEntry(path: "dir-link", isDir: true, symlink: true, linkTarget: "src"),
        ]
        let tree = ArchiveTree(entries: entries)
        #expect(tree.folders == 2) // src, src/nested
        #expect(tree.files == 5) // file2, file10, deep, README, dir-link
        // Multiple roots: folders first, then files in Finder order; nothing expanded by default.
        #expect(tree.roots.map { tree.nodes[$0].path } == ["src", "dir-link", "README.md"])
        #expect(tree.defaultExpanded.isEmpty)

        let src = tree.nodes[tree.roots[0]]
        #expect(src.isDir)
        #expect(src.mtime == dirTime)
        #expect(src.fileCount == 3)
        // Inside src: folder `nested` first, then numeric order `file2` before `file10`.
        #expect(src.children.map { tree.nodes[$0].name } == ["nested", "file2.swift", "file10.swift"])
        #expect(tree.nodes[src.children[0]].depth == 1)

        // Symlink with isDir: true stays a leaf with symlink metadata.
        let link = tree.nodes[tree.roots[1]]
        #expect(!link.isDir && link.symlink && link.linkTarget == "src")

        // Collapsed rows show only roots.
        #expect(tree.rows(expanded: []).map { tree.nodes[$0].path } == ["src", "dir-link", "README.md"])
        // Expanding `src` reveals its direct children; `src/nested` stays collapsed.
        #expect(tree.rows(expanded: ["src"]).map { tree.nodes[$0].path } == [
            "src", "src/nested", "src/file2.swift", "src/file10.swift", "dir-link", "README.md",
        ])
        // Expanding all reveals every node.
        #expect(tree.rows(expanded: tree.folderPaths).map { tree.nodes[$0].path } == [
            "src", "src/nested", "src/nested/deep.txt", "src/file2.swift", "src/file10.swift", "dir-link", "README.md",
        ])

        // Filtering returns matching files plus ancestor folders regardless of expansion state.
        #expect(tree.rows(expanded: [], filter: "DEEP").map { tree.nodes[$0].path } == [
            "src", "src/nested", "src/nested/deep.txt",
        ])
        #expect(tree.rows(expanded: [], filter: "nonexistent").isEmpty)
    }

    @Test func singleRootFolderExpandsByDefault() {
        let tree = ArchiveTree(entries: [
            ArchiveEntry(path: "release-1.0/bin/tool", size: 2048),
            ArchiveEntry(path: "release-1.0/README.md", size: 512),
        ])
        #expect(tree.defaultExpanded == ["release-1.0"])
        #expect(tree.rows(expanded: tree.defaultExpanded).map { tree.nodes[$0].path } == [
            "release-1.0", "release-1.0/bin", "release-1.0/README.md",
        ])
    }

    @Test func handlesTenThousandEntries() {
        let entries = (0..<10_000).map { i in
            ArchiveEntry(path: "dir-\(i / 100)/file-\(i).txt", size: Int64(i))
        }
        let tree = ArchiveTree(entries: entries)
        #expect(tree.folders == 100)
        #expect(tree.files == 10_000)
        #expect(tree.rows(expanded: []).count == 100)
        let matches = tree.rows(expanded: [], filter: "file-9999")
        #expect(matches.map { tree.nodes[$0].path } == ["dir-99", "dir-99/file-9999.txt"])
    }

    // MARK: Entry kinds & blocks

    @Test func classifiesEntryKindsAndBlocks() {
        #expect(ArchiveEntryKind.of(name: "photo.png", mime: nil) == .image)
        #expect(ArchiveEntryKind.of(name: "manual.PDF", mime: nil) == .pdf)
        #expect(ArchiveEntryKind.of(name: "report.docx", mime: nil) == .quickLook)
        #expect(ArchiveEntryKind.of(name: "budget.xlsx", mime: nil) == .quickLook)
        #expect(ArchiveEntryKind.of(name: "macro.xlsm", mime: nil) == .quickLook)
        #expect(ArchiveEntryKind.of(name: "clip.mp4", mime: nil) == .quickLook)
        #expect(ArchiveEntryKind.of(name: "memo.m4a", mime: nil) == .audio)
        #expect(ArchiveEntryKind.of(name: "tls.key", mime: "text/plain") == .textOrBinary)
        #expect(ArchiveEntryKind.of(name: "diagram.svg", mime: "image/svg+xml") == .textOrBinary)
        #expect(ArchiveEntryKind.of(name: "image", mime: "image/webp") == .image)
        #expect(ArchiveEntryKind.of(name: "document", mime: "application/pdf") == .pdf)
        #expect(ArchiveEntryKind.of(name: "app.swift", mime: nil) == .textOrBinary)

        let dir = ArchiveTree.Node(path: "src", name: "src", isDir: true)
        let encrypted = ArchiveTree.Node(path: "a.txt", name: "a.txt", isDir: false, size: 10, encrypted: true)
        let link = ArchiveTree.Node(path: "l", name: "l", isDir: false, symlink: true, linkTarget: "a.txt")
        let big = ArchiveTree.Node(path: "big.bin", name: "big.bin", isDir: false, size: 60 << 20, sizeKnown: true)
        let unknownSize = ArchiveTree.Node(path: "stream.dat", name: "stream.dat", isDir: false, size: 60 << 20, sizeKnown: false)
        let normal = ArchiveTree.Node(path: "ok.txt", name: "ok.txt", isDir: false, size: 1024, sizeKnown: true)

        #expect(ArchiveEntryBlock.of(dir, maxEntryBytes: 50 << 20) == nil)
        #expect(ArchiveEntryBlock.of(encrypted, maxEntryBytes: 50 << 20) == .encrypted)
        #expect(ArchiveEntryBlock.of(link, maxEntryBytes: 50 << 20) == .symlink(target: "a.txt"))
        #expect(ArchiveEntryBlock.of(big, maxEntryBytes: 50 << 20) == .tooLarge(max: 50 << 20))
        #expect(ArchiveEntryBlock.of(unknownSize, maxEntryBytes: 50 << 20) == nil)
        #expect(ArchiveEntryBlock.of(normal, maxEntryBytes: 50 << 20) == nil)
    }

    // MARK: Error mapping (plain language, no codes or API names)

    @Test func mapsHubCodesAndHidesInternalDetails() {
        func api(_ status: Int, _ code: String?, _ message: String = "raw") -> APIError {
            var fields: [String: String] = [:]
            if let code { fields["code"] = code }
            return APIError(status: status, message: message, fields: fields)
        }

        // Older node or older hub falls back to download-only (nil) on listing.
        #expect(ArchiveProblem.of(api(409, "node_outdated"), listing: true) == nil)
        #expect(ArchiveProblem.of(api(404, nil, "404 page not found"), listing: true) == nil)

        #expect(ArchiveProblem.of(api(422, "archive_encrypted"), listing: true) == .encrypted)
        #expect(ArchiveProblem.of(api(422, "archive_corrupt"), listing: true) == .corrupt)
        #expect(ArchiveProblem.of(api(415, "archive_unsupported"), listing: true) == .unsupported)
        #expect(ArchiveProblem.of(api(413, "archive_too_large"), listing: true) == .archiveTooLarge)
        #expect(ArchiveProblem.of(api(413, "archive_too_large"), listing: false) == .entryTooLarge)
        #expect(ArchiveProblem.of(api(422, "archive_symlink"), listing: false) == .symlink)
        #expect(ArchiveProblem.of(api(400, "archive_invalid_entry"), listing: false) == .invalidEntry)
        #expect(ArchiveProblem.of(api(404, "not_found"), listing: true) == .notFound)
        #expect(ArchiveProblem.of(api(409, "file_changed"), listing: false) == .changed)

        // Internal RPC names, raw codes, or HTTP status suffixes never surface in user-facing copy.
        let leaked502 = api(502, "internal", "file.archive_list failed: archive_corrupt")
        #expect(ArchiveProblem.of(leaked502, listing: true) == .failed(listing: true, detail: nil))
        let leaked400 = api(400, "unknown_code", "file.archive_entry failed on /api/v1/machines/m/file/archive")
        #expect(ArchiveProblem.of(leaked400, listing: false) == .failed(listing: false, detail: nil))
        let offline = APIError(status: 503, message: "offline", fields: ["user_message": "This computer is offline."])
        #expect(ArchiveProblem.of(offline, listing: true) == .failed(listing: true, detail: "This computer is offline."))
        let allProblems: [ArchiveProblem] = [
            .encrypted, .corrupt, .unsupported, .archiveTooLarge, .entryTooLarge,
            .symlink, .invalidEntry, .notFound, .changed,
            .failed(listing: true, detail: nil), .failed(listing: false, detail: nil),
        ]
        for p in allProblems {
            let combined = (p.title + " " + p.message).lowercased()
            #expect(!p.title.isEmpty && !p.message.isEmpty)
            for forbidden in ["file.archive", "archive_", "node_outdated", "file_changed", "/api/v1/"] {
                #expect(!combined.contains(forbidden), "leaked \(forbidden) in \(combined)")
            }
        }
    }

    // MARK: FileViewerModel + FakeHub integration

    @Test func opensArchiveTreeWhenHubSupportsFileArchive() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/box/file", json: """
            {"path":"/w/pkg.zip","name":"pkg.zip","size":1024,"mime":"application/zip","stream":true,"revision":"r1","truncated":false,"is_dir":false}
            """)
        hub.on("GET", "/api/v1/machines/box/file/archive", json: """
            {
              "path":"/w/pkg.zip","name":"pkg.zip","format":"zip","size":1024,"revision":"r1",
              "total_entries":2,"max_entry_bytes":52428800,
              "entries":[
                {"path":"pkg/README.md","name":"README.md","is_dir":false,"size":24,"size_known":true,"mime":"text/markdown"},
                {"path":"pkg/secret.txt","name":"secret.txt","is_dir":false,"size":10,"size_known":true,"encrypted":true}
              ]
            }
            """)
        let ref = FileRef(machineID: "box", path: "pkg.zip", cwd: "/w")
        let model = FileViewerModel(ref: ref, api: hub.client, stream: true, archives: true)
        await model.load()

        #expect(model.kind == .archive)
        let browser = try? #require(model.archive)
        #expect(browser?.listing?.format == "zip")
        #expect(browser?.tree?.files == 2)
        #expect(browser?.expanded == ["pkg"])
        let requests = hub.sent("GET", "/api/v1/machines/box/file/archive")
        #expect(requests.count == 1)
        #expect(requests.first?.query["path"] == "pkg.zip")
        #expect(requests.first?.query["cwd"] == "/w")

        // Readable file produces an entry FileRef; encrypted file returns nil.
        let readmeIndex = browser?.tree?.nodes.firstIndex { $0.path == "pkg/README.md" }
        let secretIndex = browser?.tree?.nodes.firstIndex { $0.path == "pkg/secret.txt" }
        let entryRef = readmeIndex.flatMap { browser?.entryRef($0) }
        #expect(entryRef?.entry?.archive == "/w/pkg.zip")
        #expect(entryRef?.entry?.path == "pkg/README.md")
        #expect(entryRef?.entry?.revision == "r1")
        #expect(entryRef?.entry?.query(cwd: "/w") == [
            "path": "/w/pkg.zip", "cwd": "/w", "entry": "pkg/README.md", "revision": "r1",
        ])
        #expect(secretIndex.flatMap { browser?.entryRef($0) } == nil)
    }

    @Test func olderHubWithoutFeatureKeepsDownloadOnly() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/box/file", json: """
            {"path":"/w/pkg.zip","name":"pkg.zip","size":1024,"mime":"application/zip","data":"UEsDBA==","truncated":false,"is_dir":false}
            """)
        let model = FileViewerModel(ref: FileRef(machineID: "box", path: "pkg.zip", cwd: "/w"), api: hub.client, stream: false, archives: false)
        await model.load()

        #expect(model.kind == .binary)
        #expect(model.archive == nil)
        #expect(hub.sent("GET", "/api/v1/machines/box/file/archive").isEmpty)
    }

    @Test func olderNodeOutdatedFallsBackToDownloadOnly() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/box/file", json: """
            {"path":"/w/pkg.zip","name":"pkg.zip","size":1024,"mime":"application/zip","stream":true,"revision":"r1","truncated":false,"is_dir":false}
            """)
        hub.on("GET", "/api/v1/machines/box/file/archive") { _ in
            throw APIError(status: 409, message: "outdated", fields: ["code": "node_outdated"])
        }
        let model = FileViewerModel(ref: FileRef(machineID: "box", path: "pkg.zip", cwd: "/w"), api: hub.client, stream: true, archives: true)
        await model.load()

        #expect(model.kind == .binary)
        #expect(model.archive == nil)
        // Does not fetch the whole archive again just to sniff binary bytes.
        #expect(hub.sent("GET", "/api/v1/machines/box/file").count == 1)
    }

    @Test func opensSingleTextEntryAndCleansUpOnClose() async throws {
        let hub = FakeHub()
        let body = "# Hello from archive\n\nPreview works.\n"
        hub.on("GET", "/api/v1/machines/box/file/archive/entry") { req in
            #expect(req.query["path"] == "/w/pkg.zip")
            #expect(req.query["entry"] == "pkg/README.md")
            #expect(req.query["revision"] == "r1")
            return Data(body.utf8)
        }
        let entry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "pkg/README.md",
                                    name: "README.md", size: Int64(body.utf8.count), sizeKnown: true,
                                    mime: "text/markdown", revision: "r1")
        let ref = FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: entry)
        let model = FileViewerModel(ref: ref, api: hub.client, stream: true, archives: true)
        await model.load()

        #expect(model.kind == .markdown)
        #expect(model.text == body)
        let local = try #require(model.localFile)
        #expect(FileManager.default.fileExists(atPath: local.path))
        model.close()
        #expect(!FileManager.default.fileExists(atPath: local.path))
    }

    @Test func entryRefusalAndQuickLookEntryMapArchiveProblems() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/box/file/archive/entry") { _ in
            throw APIError(status: 409, message: "changed", fields: ["code": "file_changed"])
        }
        let textEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "notes.txt",
                                        name: "notes.txt", size: 42, sizeKnown: true, mime: "text/plain", revision: "r1")
        let textModel = FileViewerModel(ref: FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: textEntry),
                                        api: hub.client, stream: true, archives: true)
        await textModel.load()
        #expect(textModel.entryProblem == .changed)

        let docEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "report.docx",
                                       name: "report.docx", size: 2048, sizeKnown: true, mime: nil, revision: "r1")
        let docRef = FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: docEntry)
        let docFile = FileContent(path: docEntry.path, name: docEntry.name, size: docEntry.size, truncated: false, isDir: false)
        let ql = QuickLookFileModel(ref: docRef, file: docFile, api: hub.client)
        await ql.load()
        #expect(ql.archiveProblem == .changed)

        let audioEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "memo.m4a",
                                         name: "memo.m4a", size: 4096, sizeKnown: true, mime: "audio/mp4", revision: "r1")
        let audioRef = FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: audioEntry)
        let audioFile = FileContent(path: audioEntry.path, name: audioEntry.name, size: audioEntry.size, truncated: false, isDir: false)
        let audio = AudioFileModel(ref: audioRef, file: audioFile, api: hub.client)
        await audio.load()
        #expect(audio.archiveProblem == .changed)
    }

    @Test func handlesBinaryTooLargeAndEmptyEntries() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/box/file/archive/entry") { req in
            switch req.query["entry"] {
            case "empty.txt": return Data()
            case "nested.zip": return Data([0x50, 0x4b, 0x03, 0x04, 0x00, 0x00])
            default: return Data()
            }
        }
        let emptyEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "empty.txt",
                                         name: "empty.txt", size: 0, sizeKnown: true, mime: "text/plain", revision: "r1")
        let emptyModel = FileViewerModel(ref: FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: emptyEntry),
                                         api: hub.client, stream: true, archives: true)
        await emptyModel.load()
        #expect(emptyModel.kind == .empty)
        emptyModel.close()

        let binEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "nested.zip",
                                       name: "nested.zip", size: 6, sizeKnown: true, mime: "application/zip", revision: "r1")
        let binModel = FileViewerModel(ref: FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: binEntry),
                                       api: hub.client, stream: true, archives: true)
        await binModel.load()
        #expect(binModel.kind == .binary && !binModel.entryTooLarge)
        binModel.close()

        let hugeEntry = ArchiveEntryRef(archive: "/w/pkg.zip", archiveName: "pkg.zip", path: "huge.log",
                                        name: "huge.log", size: ArchiveEntryKind.textPreviewMax + 1, sizeKnown: true,
                                        mime: "text/plain", revision: "r1")
        let hugeModel = FileViewerModel(ref: FileRef(machineID: "box", path: "/w/pkg.zip", cwd: "/w", entry: hugeEntry),
                                        api: hub.client, stream: true, archives: true)
        await hugeModel.load()
        #expect(hugeModel.kind == .binary && hugeModel.entryTooLarge)
        // Too-large text entries do not download bytes automatically.
        #expect(hub.sent("GET", "/api/v1/machines/box/file/archive/entry").count == 2)
    }

    @Test func browserModelExpandsCollapsesAndFilters() async {
        let entries = (0..<16).map { ArchiveEntry(path: "sub/file-\($0).txt", size: 10) }
        let listing = ArchiveListing(path: "/w/a.zip", name: "a.zip", format: "zip", size: 500, revision: "r1", entries: entries)
        let browser = ArchiveBrowserModel(ref: FileRef(machineID: "box", path: "a.zip", cwd: "/w"))
        await browser.show(listing)

        #expect(browser.offersFilter) // > 15 entries
        #expect(browser.allOpen) // single root folder auto-expanded
        #expect(browser.rows.count == 17)

        browser.setAll(open: false)
        #expect(!browser.allOpen)
        #expect(browser.rows.count == 1)

        browser.toggle("sub")
        #expect(browser.allOpen)
        #expect(browser.rows.count == 17)

        browser.filter = "file-15"
        #expect(browser.filtering)
        #expect(browser.rows.count == 2) // "sub" + "sub/file-15.txt"
    }
}
