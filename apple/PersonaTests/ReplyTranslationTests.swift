import Foundation
import PersonaKit
import Testing
import UIKit
@testable import Persona

/// A reply's translation as it streams (#20662, `ReplyTranslationEntry`): the pieces joined, a stop that cancels on the
/// hub, an older hub's whole translation, both ways to show it, what Copy copies and what Select Text lays out (#21598).
@MainActor
struct ReplyTranslationTests {
    // MARK: The texts

    @Test func blocksGiveTheReplyBackAndEachBlockGetsItsMark() {
        #expect(ReplyTranslationText.layoutMatches(Fixture.reply, blocks: Fixture.blocks, suffix: Fixture.suffix))
        let bilingual = ReplyTranslationText.joined(ReplyTranslationText.bilingualPieces(Fixture.blocks, suffix: Fixture.suffix))
        for block in Fixture.blocks { #expect(bilingual.contains(block.source + ReplyTranslationText.slot(block.id))) }
        // Lines stay where they were, so a long answer's parts cut it in the same places.
        #expect(bilingual.components(separatedBy: "\n").count == Fixture.reply.components(separatedBy: "\n").count)
        #expect(ReplyTranslationText.slotID(in: "Check that **every test** passes. [](persona-tr:3)") == "3")
        #expect(ReplyTranslationText.slotID(in: "No mark here, [a link](https://example.com).") == nil)
    }

    @Test func translationOnlyGrowsUpToTheFirstBlockStillComing() {
        var states: [String: ReplyTranslationBlockState] = [
            "1": .init(text: "设置发布检查清单", ended: true),
            "2": .init(text: "先运行", ended: false),
        ]
        let running = ReplyTranslationText.joined(ReplyTranslationText.translatedPieces(Fixture.blocks, suffix: Fixture.suffix, running: true) { states[$0] ?? .init() })
        #expect(running == "## 设置发布检查清单\n\n先运行")
        // Settled, a block without a translation keeps its source, a kept one too.
        states["2"] = .init(text: "先运行 `npm run build`。", ended: true)
        states["5"] = .init(text: "", ended: true, kept: true)
        let settled = ReplyTranslationText.joined(ReplyTranslationText.translatedPieces(Fixture.blocks, suffix: Fixture.suffix, running: false) { states[$0] ?? .init() })
        #expect(settled.hasPrefix("## 设置发布检查清单\n\n先运行 `npm run build`。\n\n- Check that **every test** passes on the branch."))
        #expect(settled.contains("> Ship on Thursday unless the build is red."))
        #expect(settled.hasSuffix(Fixture.suffix))
    }

    @Test func aTranslationsLaterLinesContinueItsQuote() {
        let quote = Fixture.blocks.first { $0.kind == "quote" }!
        #expect(ReplyTranslationText.inPlace(quote, "第一行\n第二行") == "第一行\n> 第二行")
    }

    @Test func copyTakesTheOriginalWithEachTranslationAfterItsBlock() {
        let states: [String: ReplyTranslationBlockState] = [
            "2": .init(text: "先运行。", ended: true),
            "6": .init(text: "步骤", ended: true),
            "3": .init(text: "还在来", ended: false), // not finished: not copied
        ]
        let copied = ReplyTranslationText.copiedBilingual(Fixture.blocks, suffix: Fixture.suffix) { states[$0] ?? .init() }
        #expect(copied.contains("and follow its steps.\n先运行。"))
        #expect(copied.contains("| Step<br>步骤 |"))
        #expect(!copied.contains("还在来"))
    }

    @Test func aLongAnswersPartsAreCutWhereTheOriginalIs() throws {
        // 100 paragraphs: AnswerParts cuts it (80 lines or more) between paragraphs.
        let paragraphs = (1...100).map { "Paragraph number \($0) of a long reply." }
        let text = paragraphs.joined(separator: "\n\n")
        let blocks = paragraphs.enumerated().map { i, p in
            ReplyTranslationBlock(id: String(i + 1), kind: "paragraph", prefix: i == 0 ? "" : "\n\n", source: p)
        }
        #expect(ReplyTranslationText.layoutMatches(text, blocks: blocks, suffix: ""))
        let parts = AnswerParts.split(text)
        try #require(parts.count > 1)
        let original = ReplyTranslationText.pieces(blocks, suffix: "") { .text($0.source) }
        let bilingual = ReplyTranslationText.bilingualPieces(blocks, suffix: "")
        for index in parts.indices {
            #expect(ReplyTranslationText.part(original, of: parts, index: index, original: original) == parts[index].text)
            let marked = ReplyTranslationText.part(bilingual, of: parts, index: index, original: original)
            #expect(marked.replacingOccurrences(of: #" \[\]\(persona-tr:\d+\)"#, with: "", options: .regularExpression) == parts[index].text)
        }
        // Translation Only, every block done: each part holds its own blocks' translations.
        let translated = ReplyTranslationText.translatedPieces(blocks, suffix: "", running: false) { .init(text: "第\($0)段。", ended: true) }
        let last = ReplyTranslationText.part(translated, of: parts, index: parts.count - 1, original: original)
        #expect(last.hasSuffix("第100段。"))
        #expect(!last.contains("第1段。\n"))
    }

    // MARK: Streaming

    @Test func deltasJoinAndAnEndReplacesThem() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.defaultMode = { .bilingual }
        entry.show()
        #expect(entry.running, "the button turns into Stop at once")
        try await until { entry.phase == .streaming }
        #expect(entry.visible, "the blocks show (with their placeholders) as soon as the hub answers")
        await hub.push(.success(.init(id: "t1", events: [.init(type: "delta", id: "1", text: "设置"), .init(type: "delta", id: "1", text: "发布")], next: 3)))
        try await until { entry.state("1").text == "设置发布" }
        await hub.push(.success(.init(id: "t1", events: [.init(type: "end", id: "1", text: "设置发布检查清单"), .init(type: "end", id: "5", kept: true)], next: 5)))
        try await until { entry.state("1").ended }
        #expect(entry.state("1").text == "设置发布检查清单")
        #expect(entry.state("5").kept)
        await hub.push(.success(.init(id: "t1", events: [.init(type: "done")], next: 6)))
        try await until { entry.phase == .done }
        let polls = await hub.polls
        #expect(polls.map(\.after) == [1, 3, 5], "each poll asks from the cursor the last answer gave")
        #expect(await hub.cancels.isEmpty)
    }

    @Test func stoppingCancelsOnTheHubAndDropsAHalfBlock() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.show()
        try await until { entry.phase == .streaming }
        await hub.push(.success(.init(id: "t1", events: [.init(type: "end", id: "1", text: "设置发布检查清单"), .init(type: "delta", id: "2", text: "先运")], next: 3)))
        try await until { entry.state("2").text == "先运" }
        entry.hide()
        try await until { await hub.cancels == ["t1"] }
        #expect(entry.phase == .stopped)
        #expect(entry.state("1").text == "设置发布检查清单", "what finished stays for the next start")
        #expect(entry.state("2").text.isEmpty, "a half block is not shown once stopped")
    }

    @Test func leavingTheReplyStopsItAndComingBackGoesOn() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.detachGrace = .zero
        let detach = entry.attach()
        entry.show()
        try await until { entry.phase == .streaming }
        detach()
        try await until { await hub.cancels == ["t1"] }
        #expect(entry.phase == .stopped)
        // Drawn again (another poll's cursor starts over: the hub sends again what it kept).
        let again = entry.attach()
        try await until { await hub.starts.count == 2 }
        again()
    }

    @Test func theAppGoingToTheBackgroundStopsIt() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        let detach = entry.attach()
        entry.show()
        try await until { entry.phase == .streaming }
        entry.pause()
        try await until { await hub.cancels == ["t1"] }
        entry.resume()
        try await until { await hub.starts.count == 2 }
        detach()
    }

    @Test func anOlderHubsWholeTranslationShowsInPlace() async throws {
        let hub = TranslationHub(start: .success(.init(text: "## 设置发布检查清单\n\n全文译文。")))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.defaultMode = { .bilingual }
        entry.show()
        try await until { entry.phase == .done }
        #expect(entry.visible)
        #expect(entry.inPlace, "no blocks to show under: the whole translation in the reply's place")
        #expect(!entry.switchable)
        #expect(entry.copied() == "## 设置发布检查清单\n\n全文译文。")
        #expect(await hub.polls.isEmpty)
    }

    @Test func aTranslationTheHubLetGoStartsAgain() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.show()
        try await until { entry.phase == .streaming }
        await hub.push(.failure(APIError(status: 404, message: "gone", fields: ["code": "translation_gone"])))
        try await until { await hub.starts.count == 2 }
        #expect(entry.running)
    }

    @Test func aBusyModelIsWaitedOutOnceThenItFails() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.show()
        try await until { entry.phase == .streaming }
        let busy = ReplyTranslationEvent(type: "error", code: "model_busy", error: "The model is busy.", retryAfter: 5)
        await hub.push(.success(.init(id: "t1", events: [busy], next: 2)))
        try await until { await hub.starts.count == 2 }
        #expect(await hub.slept == [.seconds(5)])
        try await until { entry.phase == .streaming }
        await hub.push(.success(.init(id: "t1", events: [busy], next: 2)))
        try await until { entry.phase == .failed }
        #expect(entry.error == "The model is busy.")
        #expect(await hub.starts.count == 2, "only one more try")
        #expect(!entry.visible, "nothing came: the original shows, with the reason under it")
    }

    @Test func aDroppedPollIsAskedAgain() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.show()
        try await until { entry.phase == .streaming }
        await hub.push(.failure(URLError(.networkConnectionLost)))
        await hub.push(.success(.init(id: "t1", events: [.init(type: "done")], next: 2)))
        try await until { entry.phase == .done }
        #expect(await hub.polls.count == 2)
    }

    // MARK: How it shows

    @Test func theFirstShowTakesTheDefaultAndSwitchingNeverAsksAgain() async throws {
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.defaultMode = { .translation }
        entry.show()
        #expect(entry.mode == .translation)
        try await until { entry.phase == .streaming }
        await hub.push(.success(.init(id: "t1", events: [.init(type: "end", id: "1", text: "设置发布检查清单"), .init(type: "done")], next: 3)))
        try await until { entry.phase == .done }
        #expect(entry.inPlace)
        #expect(entry.copied().hasPrefix("## 设置发布检查清单\n\nRun `npm run build` first"), "Translation Only copies what it shows")
        entry.setDisplayMode(.bilingual)
        #expect(!entry.inPlace)
        #expect(entry.copied().hasPrefix("## Set up the release checklist\n设置发布检查清单\n\nRun"), "Original and Translation copies both")
        entry.hide()
        entry.show()
        #expect(entry.mode == .bilingual, "shown again it keeps the way it was switched to")
        #expect(await hub.starts.count == 1, "done: hiding, switching and showing again never ask the hub")
    }

    @Test func aReplyAlreadyInTheTargetSaysSo() async throws {
        let hub = TranslationHub(start: .success(.init(id: "t2", events: [.init(type: "start", target: "zh-Hans", blocks: [], suffix: "已经是中文。"), .init(type: "done")], next: 2)))
        let entry = ReplyTranslationEntry(text: "已经是中文。", target: "zh-Hans", client: hub.client)
        entry.show()
        try await until { entry.phase == .done }
        #expect(entry.nothingToTranslate)
        #expect(!entry.switchable)
        #expect(entry.copied() == "已经是中文。")
    }

    @Test func aLayoutThatDoesNotGiveTheReplyBackShowsInPlace() async throws {
        var started = Fixture.started
        started.events?[0].suffix = "something else"
        let hub = TranslationHub(start: .success(started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        entry.defaultMode = { .bilingual }
        entry.show()
        try await until { entry.phase == .streaming }
        #expect(entry.inPlace)
        #expect(!entry.switchable)
    }

    @Test func copyFollowsTheShownTranslationAndOnlyThatReply() {
        let store = ReplyTranslations(observesApp: false)
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: "zh-Hans", client: hub.client)
        #expect(store.copied(row: "chat/1", text: Fixture.reply) == Fixture.reply)
        entry.receiveForTesting([Fixture.started.events![0], .init(type: "end", id: "1", text: "设置发布检查清单"), .init(type: "done")], mode: .translation)
        store.show(entry, row: "chat/1")
        #expect(store.copied(row: "chat/1", text: Fixture.reply).hasPrefix("## 设置发布检查清单"))
        #expect(store.copied(row: "other|chat/1", text: Fixture.reply) == Fixture.reply)
        #expect(store.copied(row: "chat/1", text: "Another reply.") == "Another reply.")
    }

    // MARK: Select Text (#21598)

    /// Original and Translation: under each block the lines its slot shows (a heading's marked as such), the room of one
    /// still to come while it runs, nothing for a kept block; a table cell's after a line break in the cell. Every piece
    /// stays on its line of the original.
    @Test func selectTextInBilingualHasEachTranslationUnderItsBlock() {
        let text = ReplyTranslationText.joined(Fixture.selectable)
        let heading = String(ReplyTranslationText.headingTranslationLine), line = String(ReplyTranslationText.translationLine)
        #expect(text.hasPrefix("## Set up the release checklist [](persona-tr:1)\n\(heading)设置发布检查清单\n\nRun `npm run build`"))
        #expect(text.contains("its steps. [](persona-tr:2)\n\(line)先运行 `npm run build`。\n\(line)然后照着做。\n\n- Check"))
        #expect(text.contains("on the branch. [](persona-tr:3)\n\(line)确认分支上**所有测试**都通过。\n- Ask"))
        #expect(text.contains("read the change. [](persona-tr:4)\n\(line)\n\n> Ship"), "the room of one still to come")
        #expect(text.contains("the build is red. [](persona-tr:5)\n\n| Step<br>步骤 | Owner |"), "a kept block has nothing under it")
        let marked = ReplyTranslationText.bilingualPieces(Fixture.blocks, suffix: Fixture.suffix)
        #expect(Fixture.selectable.map(\.line) == marked.map(\.line))
        // Settled, a block with nothing yet has no room either.
        let settled = ReplyTranslationText.joined(ReplyTranslationText.selectableBilingual(Fixture.blocks, suffix: Fixture.suffix, running: false) {
            Fixture.states[$0] ?? .init()
        })
        #expect(settled.contains("read the change. [](persona-tr:4)\n\n> Ship"))
    }

    /// Laid out for selecting (`ReplyText`), the words are those the chat draws: each block's translation on its own
    /// lines under it, in the translation's size and ink (a heading's heavier), where its block's words start (an item's
    /// past its marker, a quote's in its card), the block's mark the space it draws, copying as nothing.
    @Test func selectTextLaysOutTheTranslationsAsTheChatDraws() throws {
        let look = ReplyText.Look(.reply(quiet: false), traits: UITraitCollection(preferredContentSizeCategory: .large))
        let s = ReplyText.attributed(ReplyTranslationText.joined(Fixture.selectable), look: look, width: 360)
        let ns = s.string as NSString
        #expect(s.string.hasPrefix("Set up the release checklist \n设置发布检查清单\n"))
        #expect(!s.string.contains("persona-tr") && !s.string.contains(ReplyTranslationText.translationLine))
        #expect(ReplyText.copyText(s).hasPrefix("Set up the release checklist\n设置发布检查清单\n\nRun npm run build first"))
        #expect(ReplyText.copyText(s).contains("| Step<br>步骤 | Owner |"), "the table copies with its cells' translations")
        func at(_ words: String) -> Int { ns.range(of: words).location }
        let size = ReplyMetrics.points(Theme.Reply.translationSize, of: look.size)
        let under = try #require(s.attribute(.font, at: at("然后照着做"), effectiveRange: nil) as? UIFont)
        #expect(under.pointSize == size)
        #expect(s.attribute(.foregroundColor, at: at("然后照着做"), effectiveRange: nil) as? UIColor == look.secondaryInk)
        let headed = try #require(s.attribute(.font, at: at("设置发布检查清单"), effectiveRange: nil) as? UIFont)
        let traits = headed.fontDescriptor.object(forKey: .traits) as? [UIFontDescriptor.TraitKey: Any]
        #expect(headed.pointSize == size && (traits?[.weight] as? CGFloat ?? 0) > UIFont.Weight.regular.rawValue)
        func style(_ words: String) -> NSParagraphStyle? { s.attribute(.paragraphStyle, at: at(words), effectiveRange: nil) as? NSParagraphStyle }
        // Theme.Space.xxs under its block, which keeps its own space under the translation.
        #expect(style("Set up the release")?.paragraphSpacing == Theme.Space.xxs)
        let item = try #require(style("Check that"))
        let translated = try #require(style("确认分支上"))
        #expect(translated.firstLineHeadIndent == item.headIndent && translated.headIndent == item.headIndent && item.headIndent > 0)
        let quote = try #require(style("Ship on Thursday"))
        #expect(quote.headIndent > 0)
        // The room of the item's translation still to come: a line of its own, with no words.
        let room = ns.range(of: "read the change. \n").upperBound
        let placeholder = try #require(s.attribute(.paragraphStyle, at: room, effectiveRange: nil) as? NSParagraphStyle)
        #expect(placeholder.minimumLineHeight > Theme.Reply.translationBarHeight)
    }

    /// A quote's translation is in its card: its lines are the quote's, which a folded quote hides past its fold.
    @Test func selectTextKeepsAQuotesTranslationInItsCard() throws {
        var states = Fixture.states
        states["5"] = .init(text: "除非构建失败，否则周四发布。", ended: true)
        let text = ReplyTranslationText.joined(ReplyTranslationText.selectableBilingual(Fixture.blocks, suffix: Fixture.suffix, running: false) {
            states[$0] ?? .init()
        })
        let look = ReplyText.Look(.reply(quiet: false), traits: UITraitCollection(preferredContentSizeCategory: .large))
        let s = ReplyText.attributed(text, look: look, width: 360)
        let ns = s.string as NSString
        let quote = try #require(s.attribute(.replyBlock, at: ns.range(of: "Ship on").location, effectiveRange: nil) as? ReplyBlock)
        let under = try #require(s.attribute(.replyBlock, at: ns.range(of: "除非构建失败").location, effectiveRange: nil) as? ReplyBlock)
        #expect(quote === under)
        let style = s.attribute(.paragraphStyle, at: ns.range(of: "除非构建失败").location, effectiveRange: nil) as? NSParagraphStyle
        let card = s.attribute(.paragraphStyle, at: ns.range(of: "Ship on").location, effectiveRange: nil) as? NSParagraphStyle
        #expect(style?.headIndent == card?.headIndent && style?.tailIndent == card?.tailIndent)
    }

    /// What a reply's row lays out for Select Text follows what shows: Translation Only's translated reply, the
    /// original with the lines under its blocks, nothing while the translation is hidden or of another reply.
    @Test func selectTextFollowsWhatTheRowShows() throws {
        let store = ReplyTranslations(observesApp: false)
        let hub = TranslationHub(start: .success(Fixture.started))
        let entry = ReplyTranslationEntry(text: Fixture.reply, target: ReplyTranslations.target, client: hub.client)
        let row = store.row("chat/1")
        #expect(row.shown(for: Fixture.reply) == nil)
        entry.receiveForTesting([Fixture.started.events![0], .init(type: "end", id: "1", text: "设置发布检查清单"), .init(type: "done")], mode: .translation)
        store.show(entry, row: "chat/1")
        let shown = try #require(row.shown(for: Fixture.reply))
        #expect(row.shown(for: "Another reply.") == nil)
        let only = shown.selectable(parts: [])
        #expect(only.text == ReplyTranslationText.joined(entry.translatedPieces()) && only.parts.isEmpty)
        #expect(only.text.hasPrefix("## 设置发布检查清单\n\nRun `npm run build`"))
        entry.setDisplayMode(.bilingual)
        #expect(entry.selectable(parts: []).text.hasPrefix("## Set up the release checklist [](persona-tr:1)\n\(ReplyTranslationText.headingTranslationLine)设置发布检查清单"))
        entry.hide()
        #expect(row.shown(for: Fixture.reply) == nil)
    }

    /// A long answer drawn in parts: the text Select Text lays out puts each part's pieces after the part before, a
    /// blank line apart, and says the line each starts on; a part with nothing to show yet starts past the last line.
    @Test func selectTextOnALongAnswerStartsEachPartOnItsLine() throws {
        let paragraphs = (1...100).map { "Paragraph number \($0) of a long reply." }
        let text = paragraphs.joined(separator: "\n\n")
        let blocks = paragraphs.enumerated().map { i, p in
            ReplyTranslationBlock(id: String(i + 1), kind: "paragraph", prefix: i == 0 ? "" : "\n\n", source: p)
        }
        let parts = AnswerParts.split(text).map(\.line)
        try #require(parts.count > 2)
        let bilingual = ReplyTranslationText.selectableBilingual(blocks, suffix: "", running: false) { .init(text: "第\($0)段。", ended: true) }
        let laid = ReplyTranslationText.selectable(bilingual, parts: parts)
        let lines = laid.text.components(separatedBy: "\n")
        #expect(laid.parts.count == parts.count && laid.parts.first == 0)
        for (n, start) in laid.parts.enumerated() {
            let first = ReplyTranslationText.part(bilingual, lines: parts[n]..<(n + 1 < parts.count ? parts[n + 1] : Int.max))
            #expect(lines[start] == first.components(separatedBy: "\n")[0])
        }
        #expect(lines.contains("\(ReplyTranslationText.translationLine)第100段。"))
        let look = ReplyText.Look(.reply(quiet: false), traits: UITraitCollection(preferredContentSizeCategory: .large))
        let whole = ReplyText.attributed(laid.text, look: look, width: 360, parts: laid.parts)
        func part(of words: String) -> Int? {
            whole.attribute(.replyPart, at: (whole.string as NSString).range(of: words).location, effectiveRange: nil) as? Int
        }
        #expect(part(of: "第1段。") == 0 && part(of: "第100段。") == parts.count - 1)
        // Translation Only still coming: the parts not reached yet are empty, past the last line.
        let running = ReplyTranslationText.translatedPieces(blocks, suffix: "", running: true) { id in
            Int(id)! <= 3 ? .init(text: "第\(id)段。", ended: true) : .init()
        }
        let growing = ReplyTranslationText.selectable(running, parts: parts)
        #expect(growing.text == "第1段。\n\n第2段。\n\n第3段。")
        #expect(growing.parts[0] == 0 && growing.parts.dropFirst().allSatisfy { $0 == 5 })
    }

    // MARK: Helpers

    private func until(_ what: @MainActor () async -> Bool, sourceLocation: SourceLocation = #_sourceLocation) async throws {
        for _ in 0..<1_000 {
            if await what() { return }
            try await Task.sleep(for: .milliseconds(2))
        }
        Issue.record("timed out", sourceLocation: sourceLocation)
        throw CancellationError()
    }
}

/// A reply and its blocks as the hub's manager splits it.
private enum Fixture {
    static let reply = """
    ## Set up the release checklist

    Run `npm run build` first, then open [the deploy guide](https://example.com/deploy) and follow its steps.

    - Check that **every test** passes on the branch.
    - Ask a reviewer to read the change.

    > Ship on Thursday unless the build is red.

    | Step | Owner |
    | --- | --- |
    | Build | Release team |

    ```sh
    npm run build && npm test
    ```

    """

    static let blocks: [ReplyTranslationBlock] = [
        .init(id: "1", kind: "heading", prefix: "## ", source: "Set up the release checklist"),
        .init(id: "2", kind: "paragraph", prefix: "\n\n", source: "Run `npm run build` first, then open [the deploy guide](https://example.com/deploy) and follow its steps."),
        .init(id: "3", kind: "item", prefix: "\n\n- ", source: "Check that **every test** passes on the branch.", cont: "  "),
        .init(id: "4", kind: "item", prefix: "\n- ", source: "Ask a reviewer to read the change.", cont: "  "),
        .init(id: "5", kind: "quote", prefix: "\n\n> ", source: "Ship on Thursday unless the build is red.", cont: "> "),
        .init(id: "6", kind: "cell", prefix: "\n\n| ", source: "Step"),
        .init(id: "7", kind: "cell", prefix: " | ", source: "Owner"),
        .init(id: "8", kind: "cell", prefix: " |\n| --- | --- |\n| ", source: "Build"),
        .init(id: "9", kind: "cell", prefix: " | ", source: "Release team"),
    ]

    static let suffix = " |\n\n```sh\nnpm run build && npm test\n```\n"

    /// What came for each block (Original and Translation): the heading's, a paragraph's on two lines, an item's, the
    /// next item's nothing yet, the quote kept, a cell's.
    static let states: [String: ReplyTranslationBlockState] = [
        "1": .init(text: "设置发布检查清单", ended: true),
        "2": .init(text: "先运行 `npm run build`。\n然后照着做。", ended: true),
        "3": .init(text: "确认分支上**所有测试**都通过。", ended: true),
        "5": .init(text: "", ended: true, kept: true),
        "6": .init(text: "步骤", ended: true),
    ]

    /// Select Text's text for them while the translation runs.
    static var selectable: [ReplyTranslationText.Piece] {
        ReplyTranslationText.selectableBilingual(blocks, suffix: suffix, running: true) { states[$0] ?? .init() }
    }

    static var started: ReplyTranslationAnswer {
        .init(id: "t1", events: [.init(type: "start", target: "zh-Hans", blocks: blocks, suffix: suffix)], next: 1)
    }
}

/// The hub's side: the start's answer, then each poll's as the test pushes it (a poll waits for one, as the manager
/// holds it), what was asked and cancelled.
private actor TranslationHub {
    private var startAnswer: Result<ReplyTranslationAnswer, any Error>
    private var queued: [Result<ReplyTranslationAnswer, any Error>] = []
    private var waiting: CheckedContinuation<Result<ReplyTranslationAnswer, any Error>, Never>?
    private(set) var starts: [String] = []
    private(set) var polls: [(id: String, after: Int)] = []
    private(set) var cancels: [String] = []
    private(set) var slept: [Duration] = []

    init(start: Result<ReplyTranslationAnswer, any Error>) { startAnswer = start }

    nonisolated var client: ReplyTranslationClient {
        .init(start: { text, _ in try await self.start(text) },
              poll: { id, after in try await self.poll(id, after) },
              cancel: { id in await self.cancel(id) },
              sleep: { d in await self.sleep(d) })
    }

    func start(_ text: String) throws -> ReplyTranslationAnswer {
        starts.append(text)
        return try startAnswer.get()
    }

    func poll(_ id: String, _ after: Int) async throws -> ReplyTranslationAnswer {
        polls.append((id, after))
        if !queued.isEmpty { return try queued.removeFirst().get() }
        let next = await withCheckedContinuation { waiting = $0 }
        return try next.get()
    }

    func cancel(_ id: String) { cancels.append(id) }

    func sleep(_ d: Duration) { slept.append(d) }

    func push(_ answer: Result<ReplyTranslationAnswer, any Error>) {
        if let w = waiting {
            waiting = nil
            w.resume(returning: answer)
        } else {
            queued.append(answer)
        }
    }
}
