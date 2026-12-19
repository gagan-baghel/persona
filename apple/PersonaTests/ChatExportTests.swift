import Foundation
import Testing
import PersonaKit
@testable import Persona

/// Select Messages, Include Questions, Copy and Export Image (#9468): which questions a pick brings, the copied text,
/// the parts a reply is drawn in, a picture's size in the words, and where a long picture's pages break.
@MainActor
struct ChatExportTests {
    private func item(_ seq: Int, _ role: String, _ text: String, kind: ItemKind = .text) -> Item {
        Item(id: "m\(seq)", seq: seq, ts: nil, role: role, kind: kind, text: text, toolUseID: nil, toolName: nil, toolInput: nil,
             isError: nil, image: nil)
    }

    private func blocks(_ items: [Item]) -> [ChatBlock] { ChatBlock.build(ChatStore.buildRows(items)) }

    // MARK: Include Questions

    @Test func aReplyBringsItsTurnsQuestionsInOrder() {
        let map = PickQuestions.map(blocks([
            item(1, "user", "小组件刷新太慢"), item(2, "user", "顺便看看耗电"), item(3, "assistant", "原因找到了"),
            item(4, "user", "改成 15 分钟会更费电吗？"), item(5, "assistant", "会多一点"),
        ]))
        #expect(map["m3"] == ["m1", "m2"])
        #expect(map["m5"] == ["m4"])
        #expect(map["m1"] == nil, "a question brings nothing")
    }

    @Test func aQuestionWithoutItsOwnReplyGoesWithTheNext() {
        // Two turns: the first a question alone, the second a question and the reply.
        let rows = ChatStore.buildRows([item(1, "user", "Look at the widget"), item(2, "user", "and its battery use"),
                                        item(3, "assistant", "Both are fine.")])
        let map = PickQuestions.map(ChatBlock.build(rows))
        #expect(map["m3"] == ["m1", "m2"])
    }

    @Test func injectedLinesAndLoopTicksAreNoQuestions() {
        let map = PickQuestions.map(blocks([item(1, "user", "/loop 5m check the build"), item(2, "assistant", "Still green.")]))
        #expect(map["m2"] == nil)
    }

    @Test func broughtLeavesOutWhatIsPickedAndOffersOnlyThen() {
        let questions = ["a1": ["q1"], "a2": ["q2", "q3"]]
        #expect(PickQuestions.brought(["a1", "a2"], questions: questions) == ["q1", "q2", "q3"])
        #expect(PickQuestions.brought(["a2", "q2"], questions: questions) == ["q3"])
        #expect(PickQuestions.offered(["a1"], questions: questions))
        #expect(!PickQuestions.offered(["a1", "q1"], questions: questions), "the question is picked already")
        #expect(!PickQuestions.offered(["q1"], questions: questions), "only questions picked")
    }

    @Test func includeIsOnByDefaultAndRemembered() {
        let defaults = UserDefaults.standard
        let before = defaults.object(forKey: MessagePick.includeKey)
        defer { defaults.set(before, forKey: MessagePick.includeKey) }
        defaults.removeObject(forKey: MessagePick.includeKey)
        let pick = MessagePick()
        pick.start("a")
        #expect(pick.include)
        _ = pick.setInclude(false)
        let next = MessagePick()
        next.start("b")
        #expect(!next.include, "the last choice is kept")
    }

    @Test func whatGoesNeverPassesAForwardsMost() {
        let defaults = UserDefaults.standard
        let before = defaults.object(forKey: MessagePick.includeKey)
        defer { defaults.set(before, forKey: MessagePick.includeKey) }
        defaults.set(true, forKey: MessagePick.includeKey)
        let pick = MessagePick()
        var questions: [String: [String]] = [:]
        for i in 0..<20 { questions["a\(i)"] = ["q\(i)"] }
        pick.readQuestions = { questions }
        pick.start("a0")
        var picked = 1
        for i in 1..<20 where pick.toggle("a\(i)") { picked += 1 }
        #expect(picked == ForwardMessage.most / 2, "each reply brings one question: 15 replies and 15 questions")
        #expect(pick.going.count == ForwardMessage.most)
        #expect(!pick.toggle("a19"))
        // Off, the replies alone fit; on again would go past the most.
        #expect(pick.setInclude(false))
        for i in 15..<20 { _ = pick.toggle("a\(i)") }
        #expect(pick.ids.count == 20)
        #expect(!pick.setInclude(true))
        #expect(!pick.include)
    }

    // MARK: Copy

    @Test func copiedTextSaysWhoWroteEachWithABlankLineBetween() {
        let text = ExportText.copy([
            ExportMessage(id: "1", role: .user, author: "Me", text: "Why is the widget slow?"),
            ExportMessage(id: "2", role: .agent, author: "Claude", text: "## Found it\nIt refreshes every **30 minutes**."),
        ])
        let me = String(localized: "\("Me"): [Copied Messages]"), claude = String(localized: "\("Claude"): [Copied Messages]")
        #expect(text == "\(me)\nWhy is the widget slow?\n\n\(claude)\n## Found it\nIt refreshes every **30 minutes**.")
        #expect(me.hasPrefix("Me") && !me.contains("["), "the catalog has the line's format: \(me)")
    }

    @Test func imageAndCopiedMarkdownKeepPickedContextAndDropRecovery() async throws {
        let quote = ContextRef(kind: "context", title: "Trip notes", url: "", text: "Confirmed dates")
        let raw = """
            <persona-context kind="compaction-recovery">New recovery record</persona-context>
            <persona-context kind="context" checkpoint="cp-1">Old recovery record</persona-context>
            \(quote.xml)

            What should I **book**?
            """
        let source = ForwardMessage.Source(key: SessionKey(machineID: "computer", sessionID: "session"), item: "u1",
                                           role: .user, author: "Me", chat: "Trip planning")
        let piece = ForwardDraft.Piece(source: source, raw: "Truncated message", full: { raw })
        let messages = try await ChatExportRenderer.messages([piece])
        let expected = "> \(quote.quoteHeading)\n> Confirmed dates\n\nWhat should I **book**?"
        let prepared = try ChatExportRenderer.prepare(messages, title: "Trip planning", agent: "Persona",
                                                      options: .init(questions: false, heading: true, dark: false, redactMode: .off))
        #expect(prepared.messages.map(\.text) == [expected])
        let name = String(localized: "Me")
        let author = String(localized: "\(name): [Copied Messages]")
        #expect(ExportText.copy(messages) == "\(author)\n\(expected)")
    }

    // MARK: Parts

    @Test func picturesOnLinesOfTheirOwnAreOneRunAsTheChatReadsThem() {
        let parts = ExportParts.of("Before.\n\n![a](https://example.com/a.png)\n![b](https://example.com/b.png)\n\n![c](https://example.com/c.png)\n\nAfter.")
        #expect(parts.count == 3)
        guard parts.count == 3, case .images(let run) = parts[1] else { return }
        #expect(run.map(\.url) == ["https://example.com/a.png", "https://example.com/b.png", "https://example.com/c.png"])
        // A picture right under a line of words is a run of its own too (`ReplyImages`).
        let under = ExportParts.of("The chart:\n![chart](https://example.com/chart.png)")
        #expect(under.contains { if case .images(let r) = $0 { r.map(\.url) == ["https://example.com/chart.png"] } else { false } })
    }

    @Test func aParagraphWithFormulasIsDrawnAsTextOtherFormulasAsCode() {
        let md = MathMarkdown.rewrite("Euler: $e^{i\\pi}+1=0$ holds.\n\n- in a list $x^2$")
        let parts = ExportParts.blocks(md)
        #expect(parts.count == 2)
        guard case .mathText(let p) = parts[0], case .markdown(let list) = parts[1] else {
            Issue.record("parts: \(parts)")
            return
        }
        #expect(ExportMath.formulas(p) == ["e^{i\\pi}+1=0"])
        #expect(list.contains("`x^2`") && !list.contains(MathMarkdown.scheme))
    }

    @Test func aFenceStaysWholeAndALongOneIsDrawnInPieces() {
        let short = "Code:\n```swift\nlet a = 1\n\nlet b = 2\n```"
        #expect(ExportParts.blocks(short) == [.markdown("Code:\n\n```swift\nlet a = 1\n\nlet b = 2\n```")])
        let long = "```\n" + (1...130).map { "line \($0)" }.joined(separator: "\n") + "\n```"
        let pieces = ExportParts.blocks(long)
        #expect(pieces.count == 3)
        if case .markdown(let first) = pieces[0] {
            #expect(first.hasPrefix("```\nline 1\n") && first.hasSuffix("line 60\n```"))
        }
        if case .markdown(let last) = pieces[2] { #expect(last.hasSuffix("line 130\n```")) }
    }

    @Test func plainBlocksAreDrawnTogetherUpToARun() {
        let para = String(repeating: "字", count: 500)
        let parts = ExportParts.blocks([para, para, para].joined(separator: "\n\n"))
        #expect(parts.count == 2, "two blocks fit a run, the third starts the next")
    }

    @Test func mathAndDiagramFencesAreFoundForDrawingFirst() {
        let found = ExportMath.fences("```math\na^2+b^2=c^2\n```\n\n```mermaid\ngraph TD\nA-->B\n```\n\n```swift\nlet x = 1\n```")
        #expect(found.map(\.0) == [.displayMath, .mermaid])
        #expect(found.map(\.1) == ["a^2+b^2=c^2", "graph TD\nA-->B"])
    }

    // MARK: Pages

    @Test func blocksStackAndBreakBetweenThemselves() {
        let pages = ExportPages.split([100, 300, 300, 50], gaps: [0, 10, 10, 10], room: 500)
        #expect(pages.map { $0.map(\.block) } == [[0, 1], [2, 3]])
        #expect(pages[1].allSatisfy { $0.from == 0 })
    }

    @Test func aBlockTallerThanAPageIsCutWhereItMayBe() {
        // Blank rows every 90 points: cuts land on them, never past the page.
        let pages = ExportPages.split([200, 1000], gaps: [0, 10], room: 400) { _, from, limit in
            stride(from: 90, through: 1000, by: 90).map(CGFloat.init).last { $0 > from + ExportPages.least && $0 <= limit } ?? limit
        }
        let tall = pages.flatMap { $0 }.filter { $0.block == 1 }
        #expect(tall.first?.from == 0)
        #expect(zip(tall, tall.dropFirst()).allSatisfy { $0.to == $1.from }, "the slices follow each other")
        #expect(tall.last?.to == 1000)
        for page in pages {
            let used = page.enumerated().reduce(CGFloat(0)) { $0 + $1.element.height + ($1.offset == 0 ? 0 : 10) }
            #expect(used <= 400)
        }
        #expect(tall.dropLast().allSatisfy { $0.to.truncatingRemainder(dividingBy: 90) == 0 })
    }

    @Test func aPageHoldsAtMostItsPixelsAndItsMemory() {
        // 393 pt at 3×: the memory rule (64 MB) is the tighter one.
        let h = ChatExportRenderer.pageHeight(width: 393, scale: 3)
        #expect(h * 3 <= ChatExportRenderer.maxPixels)
        #expect(393 * 3 * h * 3 * 4 <= ChatExportRenderer.maxBytes + 1)
        // 360 pt at 2×: the pixel rule.
        #expect(ChatExportRenderer.pageHeight(width: 360, scale: 2) * 2 == ChatExportRenderer.maxPixels)
    }

    @Test func theHeadingSaysTheDayOrTheDaysAndWhoAnswers() {
        let day = Date(timeIntervalSince1970: 1_800_000_000)
        let one = ChatExportRenderer.subtitle([ExportMessage(id: "1", role: .user, author: "Me", text: "", time: day)], agent: "Claude")
        #expect(one.hasSuffix(" · Claude") && !one.contains("–"))
        let two = ChatExportRenderer.subtitle([ExportMessage(id: "1", role: .user, author: "Me", text: "", time: day),
                                               ExportMessage(id: "2", role: .agent, author: "Claude", text: "", time: day.addingTimeInterval(3 * 86_400))],
                                              agent: "Claude")
        #expect(two.contains(" – "))
        let anon = ChatExportRenderer.subtitle([ExportMessage(id: "1", role: .user, author: "Me", text: "", time: day)],
                                               agent: "MyPrivateAssistant", anonymizeSenders: true)
        #expect(!anon.contains("MyPrivateAssistant") && !anon.contains(" · "), "anonymize hides the private assistant name in the subtitle")
    }

    // MARK: Share Redaction (#26837)

    @Test func preferencesPersistInIsolatedUserDefaultsAndResetToDefaults() throws {
        let suiteName = "ChatExportTests.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        #expect(ExportPreferences.load(from: defaults) == .default)
        #expect(ExportPreferences.default.mode == .semantic)
        #expect(ExportPreferences.default.secrets && ExportPreferences.default.pii && ExportPreferences.default.networkPaths)
        #expect(!ExportPreferences.default.anonymizeSenders && !ExportPreferences.default.watermark && ExportPreferences.default.heading)

        var prefs = ExportPreferences.default
        prefs.mode = .mosaicMask
        prefs.pii = false
        prefs.anonymizeSenders = true
        prefs.watermark = true
        prefs.heading = false
        let added = prefs.addCustomTerms("ProjectAurora, acme-corp，projectaurora\nSecretClient")
        #expect(added == 3, "trims, splits ASCII/CJK delimiters, and deduplicates case-insensitively")
        #expect(prefs.customTerms == ["ProjectAurora", "acme-corp", "SecretClient"])
        #expect(!prefs.isDefault)

        ExportPreferences.save(prefs, to: defaults)
        let loaded = ExportPreferences.load(from: defaults)
        #expect(loaded == prefs)

        var updated = loaded
        updated.removeCustomTerm("ACME-CORP")
        #expect(updated.customTerms == ["ProjectAurora", "SecretClient"])
        ExportPreferences.save(updated, to: defaults)
        #expect(ExportPreferences.load(from: defaults).customTerms == ["ProjectAurora", "SecretClient"])

        ExportPreferences.reset(in: defaults)
        #expect(ExportPreferences.load(from: defaults) == .default)
    }

    @Test func solidAndMosaicMasksIrreversiblyRemovePlaintextBeforeRendering() throws {
        let secretKey = "sk-proj-TestSecretKey9876543210"
        let email = "alice@example.com"
        let homePath = "/Users/alice/workspace/app"
        let customCode = "OperationFalcon"
        let rawMessages = [
            ExportMessage(id: "u1", role: .user, author: "Me", text: "Check \(email) for \(customCode)"),
            ExportMessage(
                id: "a1",
                role: .persona,
                author: "PrivateBot",
                text: "Found key \(secretKey) at \(homePath)\n\n```sh\nexport API_KEY=\(secretKey)\n```"
            ),
        ]

        for mode in [ShareRedact.Mode.solidMask, ShareRedact.Mode.mosaicMask] {
            let options = ExportOptions(
                questions: false,
                heading: true,
                dark: false,
                redactMode: mode,
                enabledCategories: Set(ShareRedact.Category.allCases),
                customTerms: [customCode],
                anonymizeSenders: false,
                watermark: false
            )
            let prepared = try ChatExportRenderer.prepare(
                rawMessages,
                title: "Debug \(customCode) on 198.51.100.42",
                agent: "PrivateBot",
                options: options
            )

            let combined = ([prepared.title] + prepared.messages.map(\.text)).joined(separator: "\n")
            for leaked in [secretKey, email, "/Users/alice/", customCode, "198.51.100.42"] {
                #expect(!combined.contains(leaked), "\(mode) must strip \(leaked) before any view sees it")
            }
            let expectedStyle: ExportMaskToken.Style = mode == .mosaicMask ? .mosaic : .solid
            let tokens = ExportRedactor.segments(in: combined).compactMap { seg -> ExportMaskToken? in
                if case .mask(let t) = seg { t } else { nil }
            }
            #expect(!tokens.isEmpty)
            #expect(tokens.allSatisfy { $0.style == expectedStyle })
        }
    }

    @Test func semanticModeReplacesWithLocalizedPlaceholdersAndEscapesMarkdownAngles() throws {
        let token = "ghp_1234567890abcdefghij1234567890"
        let rawMessages = [
            ExportMessage(
                id: "a1",
                role: .agent,
                author: "Claude",
                text: "Use \(token) here.\n\n```sh\necho \(token)\n```"
            ),
        ]
        let options = ExportOptions(
            questions: false,
            heading: false,
            dark: false,
            redactMode: .semantic,
            enabledCategories: [.secrets]
        )
        let prepared = try ChatExportRenderer.prepare(rawMessages, title: "", agent: "Claude", options: options)
        let text = try #require(prepared.messages.first?.text)
        #expect(!text.contains(token))
        // Outside the code fence, `<...>` is escaped so MarkdownUI never strips it as raw HTML; inside the fence it stays verbatim.
        let parts = text.components(separatedBy: "```sh")
        #expect(parts.count == 2)
        #expect(parts[0].contains("\\<"))
        #expect(!parts[1].contains("\\<") && parts[1].contains("<"))
    }

    @Test func categoryCountsStayHonestWhenCategoriesOrModeAreTurnedOff() throws {
        let rawMessages = [
            ExportMessage(
                id: "1",
                role: .user,
                author: "Me",
                text: "Key sk-proj-9999999999999999, mail bob@example.com, host 203.0.113.42, path /Users/bob/src"
            ),
        ]

        // Disable PII and Network & Paths: totalByCategory must still report all real detected hits.
        let partial = try ChatExportRenderer.prepare(
            rawMessages,
            title: "",
            agent: "Claude",
            options: ExportOptions(
                questions: false,
                heading: false,
                dark: false,
                redactMode: .semantic,
                enabledCategories: [.secrets]
            )
        )
        #expect(partial.summary.totalByCategory[.secrets] == 1)
        #expect(partial.summary.totalByCategory[.pii] == 1)
        #expect(partial.summary.totalByCategory[.networkPaths] == 2)
        #expect(partial.summary.activeByCategory[.secrets] == 1)
        #expect(partial.summary.activeByCategory[.pii] == 0)
        #expect(partial.summary.activeByCategory[.networkPaths] == 0)
        #expect(partial.messages[0].text.contains("bob@example.com"), "disabled category stays unredacted")
        #expect(!partial.messages[0].text.contains("sk-proj-9999999999999999"))

        // Mode off (Original): totalByCategory still reports all hits, active is 0.
        let original = try ChatExportRenderer.prepare(
            rawMessages,
            title: "",
            agent: "Claude",
            options: ExportOptions(
                questions: false,
                heading: false,
                dark: false,
                redactMode: .off,
                enabledCategories: Set(ShareRedact.Category.allCases)
            )
        )
        #expect(original.summary.total == 4)
        #expect(original.summary.active == 0)
        #expect(original.summary.totalByCategory[.secrets] == 1)
        #expect(original.summary.totalByCategory[.pii] == 1)
        #expect(original.summary.totalByCategory[.networkPaths] == 2)
    }

    @Test func anonymizeSendersReplacesNamesAndHidesSubtitleAgent() throws {
        let day = Date(timeIntervalSince1970: 1_800_000_000)
        let rawMessages = [
            ExportMessage(id: "1", role: .user, author: "Alex", text: "Hello", time: day),
            ExportMessage(id: "2", role: .persona, author: "MySecretHelper", text: "Hi there", time: day),
        ]
        let prepared = try ChatExportRenderer.prepare(
            rawMessages,
            title: "Notes",
            agent: "MySecretHelper",
            options: ExportOptions(questions: false, heading: true, dark: false, anonymizeSenders: true)
        )
        #expect(prepared.messages[0].author == ExportRedactor.anonymousUserLabel())
        #expect(prepared.messages[1].author == PersonaBrandLockup.product)
        #expect(!prepared.subtitle.contains("MySecretHelper"))
    }

    @Test func officialFooterNeverShowsCustomPrivateAssistantName() throws {
        #expect(ExportFooter.brandName == "Persona")
        #expect(ExportRedactor.officialAssistantLabel == PersonaBrandLockup.product)
        let cg1 = try #require(ChatExportRenderer.draw(ExportFooter(page: nil), width: 360, scale: 2, dark: false))
        let cg2 = try #require(ChatExportRenderer.draw(ExportFooter(page: "1/2"), width: 360, scale: 2, dark: true))
        #expect(cg1.width > 0 && cg1.height > 0)
        #expect(cg2.width > 0 && cg2.height > 0)
    }

    @Test func maskRendererDrawsDistinctSolidAndMosaicImages() throws {
        let solidToken = ExportMaskToken(style: .solid, widthChars: 10, seed: 42)
        let mosaicToken = ExportMaskToken(style: .mosaic, widthChars: 10, seed: 42)
        for dark in [false, true] {
            let solid = ExportMaskRenderer.renderImage(for: solidToken, fontPoints: 15, dark: dark, scale: 3)
            let mosaic = ExportMaskRenderer.renderImage(for: mosaicToken, fontPoints: 15, dark: dark, scale: 3)
            #expect(solid.size.width > 30 && solid.size.height >= 14)
            #expect(mosaic.size.width > 30 && mosaic.size.height >= 14)
            #expect(solid.pngData() != mosaic.pngData(), "solid and mosaic masks must render visually distinct pixels")
        }
    }

    @Test func renderResultExportsRedactedPNGsWithAndWithoutWatermark() async throws {
        let secret = "sk-proj-RenderLeakCheck987654321"
        let day = Date(timeIntervalSince1970: 1_800_000_000)
        let key = SessionKey(machineID: "hub", sessionID: "export-test")
        let pieces: [ForwardDraft.Piece] = [
            .init(
                source: ForwardMessage.Source(key: key, item: "u1", role: .user, author: "Me", chat: "Credential Audit", project: nil, machine: nil, time: day),
                raw: "Please inspect alice@example.com and \(secret) on 192.0.2.9 for ProjectAurora",
                full: nil,
                images: []
            ),
            .init(
                source: ForwardMessage.Source(key: key, item: "a1", role: .persona, author: "PrivateAssistant", chat: "Credential Audit", project: nil, machine: nil, time: day),
                raw: "Checked `/Users/alice/config.yaml` for ProjectAurora and rotated **\(secret)**.\n\n```sh\nAPI_KEY=\(secret)\n```",
                full: nil,
                images: []
            ),
        ]
        let request = ExportRequest(
            title: "Credential Audit",
            agent: "PrivateAssistant",
            pieces: { _ in pieces },
            loadImage: { _ in nil },
            width: 393
        )

        let solidNoWm = try await ChatExportRenderer.renderResult(
            request,
            options: ExportOptions(questions: false, heading: true, dark: false, redactMode: .solidMask, customTerms: ["ProjectAurora"], anonymizeSenders: true, watermark: false),
            scale: 2
        )
        #expect(solidNoWm.pages.count == 1)
        #expect(solidNoWm.summary.totalByCategory[.secrets] == 3)
        #expect(solidNoWm.summary.totalByCategory[.pii] == 1)
        #expect(solidNoWm.summary.totalByCategory[.networkPaths] == 2)
        #expect(solidNoWm.summary.totalByCategory[.custom] == 2)
        let bytesNoWm = try Data(contentsOf: solidNoWm.pages[0].file)
        #expect(!bytesNoWm.isEmpty)
        #expect(bytesNoWm.range(of: Data(secret.utf8)) == nil, "raw secret bytes must never appear in exported PNG")

        let mosaicWm = try await ChatExportRenderer.renderResult(
            request,
            options: ExportOptions(questions: false, heading: true, dark: false, redactMode: .mosaicMask, customTerms: ["ProjectAurora"], anonymizeSenders: true, watermark: true),
            scale: 2
        )
        #expect(mosaicWm.pages.count == 1)
        let bytesWm = try Data(contentsOf: mosaicWm.pages[0].file)
        #expect(!bytesWm.isEmpty)
        #expect(bytesWm != bytesNoWm, "mosaic + watermark PNG must differ from solid without watermark")
        #expect(bytesWm.range(of: Data(secret.utf8)) == nil)

        // Optional sample capture for manual visual verification when PERSONA_EXPORT_SAMPLES is provided.
        if let dir = ProcessInfo.processInfo.environment["PERSONA_EXPORT_SAMPLES"], !dir.isEmpty {
            let folder = URL(fileURLWithPath: dir, isDirectory: true)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            let samples: [(String, ExportOptions)] = [
                ("export-semantic-light.png", ExportOptions(questions: false, heading: true, dark: false, redactMode: .semantic, customTerms: ["ProjectAurora"], anonymizeSenders: true, watermark: false)),
                ("export-solid-light-watermark.png", ExportOptions(questions: false, heading: true, dark: false, redactMode: .solidMask, customTerms: ["ProjectAurora"], anonymizeSenders: true, watermark: true)),
                ("export-mosaic-dark-watermark.png", ExportOptions(questions: false, heading: true, dark: true, redactMode: .mosaicMask, customTerms: ["ProjectAurora"], anonymizeSenders: true, watermark: true)),
                ("export-mosaic-light.png", ExportOptions(questions: false, heading: true, dark: false, redactMode: .mosaicMask, customTerms: ["ProjectAurora"], anonymizeSenders: false, watermark: false)),
            ]
            for (name, opts) in samples {
                let res = try await ChatExportRenderer.renderResult(request, options: opts, scale: 3)
                if let file = res.pages.first?.file {
                    let dst = folder.appending(path: name)
                    try? FileManager.default.removeItem(at: dst)
                    try FileManager.default.copyItem(at: file, to: dst)
                }
            }
        }
    }
}
