import Foundation
import Testing

@testable import PersonaWire

@Suite struct InboxFoldersTests {
    private let locale = Locale(identifier: "en_US")

    @Test(arguments: [
        ("", ""),
        (" \t/ . /../ ", ""),
        (" /Work// Alerts / ", "Work/Alerts"),
        ("../Work\\Build   Bot/./", "Work/Build Bot"),
        ("A\u{0000}\u{001F}\u{007F}\u{009F}B/C\r\nD", "A B/C D"),
        ("\u{00A0}A\u{0085}\u{2003}B\u{202F}/\u{3000}C\u{2028}", "A B/C"),
        ("\u{FEFF}A/\u{200D}B", "\u{FEFF}A/\u{200D}B"),
        ("A/\u{0301}B", "A/\u{0301}B"),
        ("a/b//c/../d/./e/f/g", "a/b/c/d/e/f"),
        ("工作/告警", "工作/告警"),
    ])
    func normalizesLikeTheHub(_ input: String, _ expected: String) {
        let normalized = InboxFolders.normalizeFolder(input)
        #expect(normalized.utf8.elementsEqual(expected.utf8))
        #expect(InboxFolders.normalizeFolder(normalized).utf8.elementsEqual(normalized.utf8))
    }

    @Test func clipsSegmentsAtFortyUnicodeScalarsAndTrimsTheResult() {
        let cjk = String(repeating: "工", count: 40)
        #expect(InboxFolders.normalizeFolder(cjk + "作/告警") == cjk + "/告警")

        let decomposed = String(repeating: "e\u{0301}", count: 20)
        let clipped = InboxFolders.normalizeFolder(decomposed + "e\u{0301}")
        #expect(clipped.utf8.elementsEqual(decomposed.utf8))
        #expect(clipped.unicodeScalars.count == 40)

        let almostFull = String(repeating: "x", count: 39)
        #expect(InboxFolders.normalizeFolder(almostFull + " more/Next") == almostFull + "/Next")
    }

    @Test func stopsAtTheFirstWholeSegmentThatWouldExceedTwoHundredUTF8Bytes() {
        let first = String(repeating: "工", count: 40)
        let atLimit = first + "/" + String(repeating: "作", count: 26) + "A"
        #expect(atLimit.utf8.count == 200)
        #expect(InboxFolders.normalizeFolder(atLimit) == atLimit)
        #expect(InboxFolders.normalizeFolder(atLimit + "/x/y") == atLimit)
        #expect(InboxFolders.normalizeFolder(atLimit + "B/x") == first)
        #expect(InboxFolders.normalizeFolder(first + "/" + first + "/fits") == first)
    }

    @Test(arguments: [
        (nil as String?, "", true),
        ("work", "", true),
        (nil, "/", true),
        ("", "/", true),
        ("work", "/", false),
        (nil, "work", false),
        ("work", "work", true),
        ("work/alerts", "work", true),
        ("work/\u{0301}alerts", "work", true),
        ("workshop", "work", false),
        ("Work/alerts", "work", false),
        ("work", "work/alerts", false),
        ("e\u{0301}/alerts", "é", false),
    ])
    func matchesOnlyTheSelectedBranchOrUnfiled(_ folder: String?, _ filter: String, _ expected: Bool) {
        #expect(InboxFolders.unfiledFilter == "/")
        #expect(InboxFolders.inFolderFilter(folder: folder, filter: filter) == expected)
    }

    @Test func usesSlashSeparatorsInNamesAndCrumbs() {
        #expect(InboxFolders.folderName("") == "")
        #expect(InboxFolders.folderName(InboxFolders.unfiledFilter) == "")
        #expect(InboxFolders.folderName("Projects") == "Projects")
        #expect(InboxFolders.folderName("Projects/\u{0301}Alerts") == "\u{0301}Alerts")
        #expect(InboxFolders.folderCrumbs("") == [])
        #expect(InboxFolders.folderCrumbs(InboxFolders.unfiledFilter) == [])
        #expect(InboxFolders.folderCrumbs("Projects/Alerts/Build") == [
            FolderCrumb(name: "Projects", path: "Projects"),
            FolderCrumb(name: "Alerts", path: "Projects/Alerts"),
            FolderCrumb(name: "Build", path: "Projects/Alerts/Build"),
        ])
    }

    @Test func rollsUpChildCountsAndIncludesImplicitAncestorSuggestions() {
        let items: [InboxFolderItemFields] = [
            .init(folder: "work/alerts/engine"),
            .init(folder: "work/alerts/ci"),
            .init(folder: "work/alerts", doneAt: Date(timeIntervalSince1970: 1)),
            .init(folder: "work"),
            .init(folder: "workshop/notes"),
            .init(folder: "Projects/notes"),
            .init(folderBy: .user),
            .init(folder: "", doneAt: Date(timeIntervalSince1970: 2)),
            .init(),
        ]
        #expect(InboxFolders.childFolders(items: items, parent: "", locale: locale) == [
            FolderNode(path: "Projects", name: "Projects", count: 1, open: 1),
            FolderNode(path: "work", name: "work", count: 4, open: 3),
            FolderNode(path: "workshop", name: "workshop", count: 1, open: 1),
        ])
        #expect(InboxFolders.childFolders(items: items, parent: "work", locale: locale) == [
            FolderNode(path: "work/alerts", name: "alerts", count: 3, open: 2),
        ])
        #expect(InboxFolders.childFolders(items: items, parent: "work/alerts", locale: locale).map(\.name) == ["ci", "engine"])
        #expect(InboxFolders.childFolders(items: items, parent: "work/alerts/ci", locale: locale).isEmpty)
        #expect(InboxFolders.childFolders(items: items, parent: InboxFolders.unfiledFilter, locale: locale).isEmpty)
        #expect(InboxFolders.unfiledCount(items: items) == UnfiledSummary(count: 3, open: 2))
        #expect(InboxFolders.unfiledCount(items: []) == UnfiledSummary(count: 0, open: 0))
        #expect(InboxFolders.knownFolders(items: items, locale: locale) == [
            "Projects", "Projects/notes", "work", "work/alerts", "work/alerts/ci", "work/alerts/engine", "workshop", "workshop/notes",
        ])
    }

    @Test func keepsCaseAndUnicodeSpellingsDistinctWhileSortingByLocale() {
        let names = ["e\u{0301}", "é", "A", "a", "2", "10"]
        let items = names.map { InboxFolderItemFields(folder: $0) }
        let expected = ["10", "2", "a", "A", "e\u{0301}", "é"].map { Array($0.utf8) }
        let children = InboxFolders.childFolders(items: items, parent: "", locale: locale)
        #expect(children.map { Array($0.name.utf8) } == expected)
        #expect(children.allSatisfy { $0.count == 1 && $0.open == 1 })
        #expect(InboxFolders.knownFolders(items: items, locale: locale).map { Array($0.utf8) } == expected)
    }

    @Test func folderByPreservesUnknownValues() throws {
        for (raw, expected): (String, FolderBy) in [("model", .model), ("user", .user), ("rule", .unknown("rule")), ("USER", .unknown("USER"))] {
            let value = try JSON.decoder.decode(FolderBy.self, from: JSON.encoder.encode(raw))
            #expect(value == expected)
            #expect(try JSON.decoder.decode(String.self, from: JSON.encoder.encode(value)) == raw)
        }
    }

    @Test func decodesFolderFieldsDirectlyFromListedItemsAndMoveReplies() throws {
        let filed = Data(#"{"id":"i1","folder":"Work/Build","folder_by":"model","done_at":"2026-11-09T08:00:00Z"}"#.utf8)
        let fields = try JSON.decoder.decode(InboxFolderItemFields.self, from: filed)
        #expect(fields.folder == "Work/Build")
        #expect(fields.folderBy == .model)
        #expect(fields.doneAt == Date(timeIntervalSince1970: 1794211200))

        let unfiled = Data(#"{"id":"i1","folder_by":"user","done_at":null}"#.utf8)
        #expect(try JSON.decoder.decode(InboxFolderItemFields.self, from: unfiled) == .init(folderBy: .user))

        let absent = Data(#"{"id":"i1"}"#.utf8)
        #expect(try JSON.decoder.decode(InboxFolderItemFields.self, from: absent) == .init())
        let future = Data(#"{"id":"i1","folder":"Work","folder_by":"rule"}"#.utf8)
        #expect(try JSON.decoder.decode(InboxFolderItemFields.self, from: future) == .init(folder: "Work", folderBy: .unknown("rule")))
    }

    @Test func buildsSettingsRequestsWithAnOptionalSourcesQuery() throws {
        let get = InboxFolderRequest.get()
        #expect(get.method.rawValue == "GET")
        #expect(get.percentEncodedPath == "/api/v1/inbox/folders")
        #expect(get.query.isEmpty)
        #expect(get.body == nil)
        #expect(InboxFolderRequest.get(sources: .all).query == ["sources": "all"])

        let patch = InboxFolderRequest.updateSettings(.init(enabled: false, rules: ""), sources: .all)
        #expect(patch.method.rawValue == "PUT")
        #expect(patch.percentEncodedPath == get.percentEncodedPath)
        #expect(patch.query == ["sources": "all"])
        let body = try #require(patch.body)
        let encoded = try JSON.decoder.decode(JSONValue.self, from: JSON.encoder.encode(body))
        #expect(encoded == .object(["enabled": .bool(false), "rules": .string("")]))
        #expect(InboxFolderRequest.updateSettings(.init(enabled: true)).query.isEmpty)
    }

    @Test func settingsOmitFieldsThatShouldStayAsTheyAre() throws {
        let onlyEnabled = try JSON.encoder.encode(InboxFolderSettingsPatch(enabled: true))
        #expect(try JSON.decoder.decode(JSONValue.self, from: onlyEnabled) == .object(["enabled": .bool(true)]))
        let onlyRules = try JSON.encoder.encode(InboxFolderSettingsPatch(rules: "Keep alerts together"))
        #expect(try JSON.decoder.decode(JSONValue.self, from: onlyRules) == .object(["rules": .string("Keep alerts together")]))
    }

    @Test func decodesSettingsAndPreservesTheHubsExactPathCountsAndOrder() throws {
        let data = Data(#"""
        {"enabled":true,"rules":"Keep alerts together","folders":[
            {"path":"work/alerts","count":23,"open":12},
            {"path":"work","count":1,"open":0}
        ]}
        """#.utf8)
        let state = try JSON.decoder.decode(InboxFolderState.self, from: data)
        #expect(state.enabled)
        #expect(state.rules == "Keep alerts together")
        #expect(state.folders == [
            InboxFolder(path: "work/alerts", count: 23, open: 12),
            InboxFolder(path: "work", count: 1, open: 0),
        ])

        let empty = Data(#"{"enabled":false,"rules":"","folders":[]}"#.utf8)
        #expect(try JSON.decoder.decode(InboxFolderState.self, from: empty).folders.isEmpty)
    }

    @Test(arguments: [
        (InboxFolderMove.path(" Work//Build "), JSONValue.string(" Work//Build ")),
        (.unfiled, .string("")),
        (.letAIDecide, .null),
    ])
    func encodesAllThreeMoveIntents(_ move: InboxFolderMove, _ expected: JSONValue) throws {
        let request = InboxFolderRequest.move(InboxItemID("mail:%2F/?#工"), to: move)
        #expect(request.method.rawValue == "PUT")
        #expect(request.percentEncodedPath == "/api/v1/inbox/mail%3A%252F%2F%3F%23%E5%B7%A5/folder")
        #expect(request.query.isEmpty)
        let body = try #require(request.body)
        let encoded = try JSON.decoder.decode(JSONValue.self, from: JSON.encoder.encode(body))
        #expect(encoded == .object(["folder": expected]))
    }
}
