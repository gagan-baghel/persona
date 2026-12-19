import SwiftUI
import XCTest
@testable import Persona

/// A reply already in the interface language has no Translate button under it (#21695). The hub reads each reply's
/// language off its text (server/internal/textlang) and sends it as `text_lang`; the app only compares it with its
/// interface language, for every case of spec/fixtures/reply-language/cases.json, the file the hub and the web read too.
@MainActor
final class ReplyLanguageTests: XCTestCase {
    private static let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private struct Fixture: Decodable {
        var version: Int
        var cases: [Case]
    }

    private struct Case: Decodable {
        var name: String
        var expected: Expected
    }

    private struct Expected: Decodable {
        var lang: String?
        var offer: [String: Bool]
    }

    func testEveryCaseOffersAsTheHubAndTheWeb() throws {
        let data = try Data(contentsOf: Self.repo.appending(path: "spec/fixtures/reply-language/cases.json"))
        let fixture = try JSONDecoder().decode(Fixture.self, from: data)
        XCTAssertEqual(fixture.version, 1)
        XCTAssertGreaterThanOrEqual(fixture.cases.count, 20)
        for c in fixture.cases {
            XCTAssertEqual(Set(c.expected.offer.keys), ["zh-Hans", "en", "ja"], c.name)
            for (target, offer) in c.expected.offer {
                XCTAssertEqual(ReplyLanguage.offersTranslation(c.expected.lang, target: target), offer, "\(c.name) under \(target)")
            }
        }
    }

    func testAnItemCarriesTheHubsLanguage() throws {
        let marked = try JSONDecoder().decode(Item.self, from: Data(#"{"id":"r#0","seq":1,"role":"assistant","kind":"text","text":"好的，我这就去改。","text_lang":"zh"}"#.utf8))
        XCTAssertEqual(marked.textLang, "zh")
        XCTAssertFalse(ReplyLanguage.offersTranslation(marked.textLang, target: "zh-Hans"))
        // An older hub: no field, the button stays.
        let old = try JSONDecoder().decode(Item.self, from: Data(#"{"id":"r#0","seq":1,"role":"assistant","kind":"text","text":"好的"}"#.utf8))
        XCTAssertNil(old.textLang)
        XCTAssertTrue(ReplyLanguage.offersTranslation(old.textLang, target: "zh-Hans"))
        XCTAssertTrue(ReplyLanguage.offersTranslation("", target: "zh-Hans"))
    }

    // MARK: - Translate in the long-press menu

    private func translations() -> ReplyTranslations {
        let t = ReplyTranslations(observesApp: false)
        t.client = { _ in
            ReplyTranslationClient(start: { _, _ in ReplyTranslationAnswer(text: "Translated") }, // an older hub's whole one
                                   poll: { _, _ in ReplyTranslationAnswer() }, cancel: { _ in })
        }
        return t
    }

    private func reply(_ textLang: String?) -> Item {
        var item = Item(id: "r#0", seq: 1, role: "assistant", kind: .text)
        item.text = "好的，我这就去改。"
        item.textLang = textLang
        return item
    }

    private func env(answers: Set<String> = ["r#0"], group: String? = "") -> EnvironmentValues {
        var env = EnvironmentValues()
        env.replyAnswers = answers
        env.replyTranslationGroup = group
        env.rowMemoScope = "chat"
        return env
    }

    private func bar(_ item: Item, isUser: Bool = false, pending: Bool = false) -> MessageBarInfo {
        MessageBarInfo(id: item.id, text: item.text ?? "", isUser: isUser, date: nil, pending: pending, starItem: item)
    }

    func testTheMenuOffersTranslateOnlyWhereTheButtonIsHidden() {
        let t = translations()
        let target = ReplyTranslations.target
        let same = String(target.split(separator: "-").first ?? "")
        XCTAssertNotNil(t.menuAction(for: bar(reply(same)), in: env()), "a reply in the interface language: Translate in the menu")
        XCTAssertNil(t.menuAction(for: bar(reply(nil)), in: env()), "an older hub: the button is there")
        XCTAssertNil(t.menuAction(for: bar(reply(same == "en" ? "zh" : "en")), in: env()), "another language: the button is there")
        XCTAssertNil(t.menuAction(for: bar(reply(same)), in: env(answers: [])), "not an exchange's last reply: no footer, no Translate")
        XCTAssertNil(t.menuAction(for: bar(reply(same)), in: env(group: nil)), "outside a chat")
        XCTAssertNil(t.menuAction(for: bar(reply(same), isUser: true), in: env()), "your own message")
        XCTAssertNil(t.menuAction(for: bar(reply(same), pending: true), in: env()))
        XCTAssertNil(t.menuAction(for: bar(reply(same)), in: nil))
    }

    func testTranslatingFromTheMenuBringsTheButtonBack() async throws {
        let t = translations()
        let same = String(ReplyTranslations.target.split(separator: "-").first ?? "")
        let item = reply(same)
        let key = RowMemo.renderKey("chat", item)
        XCTAssertFalse(t.row(key).translating(item.text!))
        let translate = try XCTUnwrap(t.menuAction(for: bar(item), in: env()))
        translate()
        XCTAssertTrue(t.row(key).translating(item.text!), "the footer shows the button again while it runs")
        XCTAssertNil(t.menuAction(for: bar(item), in: env()), "no second Translate in the menu while it shows")
        // Show Original from the button: the button goes again, the menu offers Translate again.
        t.toggle(row: key, text: item.text!, group: "")
        XCTAssertFalse(t.row(key).translating(item.text!))
        XCTAssertNotNil(t.menuAction(for: bar(item), in: env()))
    }
}
