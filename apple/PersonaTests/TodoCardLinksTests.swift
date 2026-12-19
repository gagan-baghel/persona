import Foundation
import SwiftUI
import Testing
import PersonaWire
@testable import Persona
#if canImport(UIKit)
import UIKit
#endif

@MainActor struct TodoCardLinksTests {
    private let payload = #"{"asked_at":"2026-12-04T08:00:00Z","link":"https://example.com/old","links":[{"label":"Review","url":"https://example.com/pull/12","kind":"pr"},{"label":"Preview","url":"https://example.com/preview"}]}"#

    @Test func handwrittenAskKeepsLabelsKindsAndLegacyOnRoundTripAndBriefRow() throws {
        let ask = try JSON.decoder.decode(TodoAsk.self, from: Data(payload.utf8))
        #expect(ask.links?.map(\.label) == ["Review", "Preview"])
        #expect(ask.links?.first?.kind == .unknown("pr"))
        #expect(ask.link == "https://example.com/old")
        #expect(try JSON.decoder.decode(TodoAsk.self, from: JSON.encoder.encode(ask)) == ask)
        let todo = try JSON.decoder.decode(TodoItem.self, from: Data(#"{"id":"todo_example","title":"Review"}"#.utf8))
        let row = ask.row(for: todo)
        #expect(row.links == ask.links && row.evidenceLink == ask.link)
        let briefPayload = #"{"id":"todo_example","title":"Review","evidence_link":"https://example.com/old","links":[{"label":"Review","url":"https://example.com/pull/12","kind":"pr"},{"label":"Preview","url":"https://example.com/preview"}]}"#
        let brief = try JSON.decoder.decode(BriefBody.Row.self, from: Data(briefPayload.utf8))
        #expect(brief.links == ask.links && brief.evidenceLink == ask.link)
    }

    @Test func storedBriefLegacyDeliverableUsesEvidenceLinkNotTheTodoDestination() throws {
        let row = try JSON.decoder.decode(BriefBody.Row.self, from: Data(#"{"id":"todo_example","title":"Review","link":"https://example.com/todos/todo_example","evidence_link":"https://example.com/old"}"#.utf8))
        #expect(row.evidenceLink == "https://example.com/old")
        #expect(TodoCardLinkTarget.targets(links: row.links, legacy: row.evidenceLink).map(\.url.absoluteString) == ["https://example.com/old"])
        let destinationOnly = try JSON.decoder.decode(BriefBody.Row.self, from: Data(#"{"id":"todo_example","title":"Review","link":"https://example.com/todos/todo_example"}"#.utf8))
        #expect(destinationOnly.evidenceLink == nil)
        #expect(TodoCardLinkTarget.targets(links: destinationOnly.links, legacy: destinationOnly.evidenceLink).isEmpty)
    }

    @Test func olderAndMalformedOptionalFieldsKeepTheAskAvailable() throws {
        let old = try JSON.decoder.decode(TodoAsk.self, from: Data(#"{"asked_at":"round","link":"https://example.com/old"}"#.utf8))
        #expect(old.links == nil)
        #expect(TodoCardLinkTarget.targets(links: old.links, legacy: old.link).count == 1)
        let odd = try JSON.decoder.decode(TodoAsk.self, from: Data(#"{"asked_at":"round","links":42}"#.utf8))
        #expect(odd.askedAt == "round" && odd.links == nil)
    }

    @Test func delegateUsesTheSameWireLinksAndToleratesOlderHubs() throws {
        let delegate = try JSON.decoder.decode(Delegate.self, from: Data(payload.utf8))
        #expect(delegate.links?.map(\.label) == ["Review", "Preview"])
        #expect(try JSON.decoder.decode(Delegate.self, from: JSON.encoder.encode(delegate)) == delegate)
        #expect(try JSON.decoder.decode(Delegate.self, from: Data(#"{"what":"Review"}"#.utf8)).links == nil)
        #expect(try JSON.decoder.decode(Delegate.self, from: Data(#"{"what":"Review","links":false}"#.utf8)).what == "Review")
    }

    @Test func everySafeLabelHasItsOwnDestinationAndUnsafeLinksNeverRender() {
        let links = [TodoCardLink(label: "Review", url: "https://example.com/pull/12", kind: .report),
                     TodoCardLink(label: "Preview", url: "https://example.com/preview"),
                     TodoCardLink(label: "Unsafe", url: "javascript:alert(1)"),
                     TodoCardLink(label: "Credentials", url: "https://user:secret@example.com/"),
                     TodoCardLink(label: "No host", url: "https:///"),
                     TodoCardLink(label: "File", url: "file:///tmp/example")]
        let view = TodoCardLinks(links: links, legacy: "https://example.com/old")
        #expect(view.targets.map(\.label) == ["Review", "Preview"])
        #expect(view.targets.map { $0.url.absoluteString } == ["https://example.com/pull/12", "https://example.com/preview"])
        #expect(TodoCardLinks(links: [], legacy: "https://example.com/old").targets.count == 1)
        #expect(TodoCardLinks(links: [links[2]], legacy: "https://example.com/old").targets.isEmpty)
        #expect(TodoCardLinks(links: [.init(label: "  ", url: "https://example.com/path")]).targets.first?.label == "example.com")
    }

    #if canImport(UIKit)
    @Test func renderingKeepsEveryLinkAsASeparateRowInBothAppearances() {
        func height(_ links: [TodoCardLink], _ scheme: ColorScheme) -> CGFloat {
            let content = TodoCardLinks(links: links)
                .environment(AppModel.shared)
                .environment(\.colorScheme, scheme)
                .frame(width: 320, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
            return UIHostingController(rootView: content).sizeThatFits(in: CGSize(width: 320, height: 2000)).height
        }
        let one = TodoCardLink(label: "Review", url: "https://example.com/review")
        let two = TodoCardLink(label: "Preview", url: "https://example.com/preview")
        for scheme in [ColorScheme.light, .dark] {
            #expect(height([one, two], scheme) > height([one], scheme))
            #expect(height([one], scheme) > height([], scheme))
            #expect(height([.init(label: "Unsafe", url: "javascript:alert(1)")], scheme) == height([], scheme))
        }
    }
    #endif
}
