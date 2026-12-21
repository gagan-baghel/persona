import Foundation
import PersonaWire
import Testing
import SwiftUI
import UIKit
@testable import Persona

@MainActor @Suite(.serialized) struct ExtensionFormV18Tests {
    private let route = "/api/v1/plugins/workshop/-/ui/form"

    private func model(_ hub: FakeHub) -> ExtensionViewModel {
        .init(plugin: "workshop", ui: "form", context: .here().forPage(), deps: .init(api: { hub.client }))
    }

    @Test func refreshKeepsNewEditsAndSubmitsOriginalFieldNames() async throws {
        let hub = FakeHub()
        func snapshot(_ table: String) -> String {
            #"{"view":{"sections":[{"items":[{"type":"field","kind":"text","label":"Name","name":"first","bind":"attendee","value":"Sam"},{"type":"field","kind":"text","label":"Badge","name":"badge","bind":"attendee","value":"Sam"},{"type":"field","kind":"text","label":"Table","name":"table","value":"\#(table)"}]}]}}"#
        }
        hub.on("POST", route, json: snapshot("Garden"))
        let page = model(hub)
        await page.load()
        let field = try #require(page.view?.sections.first?.items.first?.field)
        #expect(page.v14Runtime?.model["attendee"] == .string("Sam"))
        let fresh = Data(snapshot("Patio").utf8)
        hub.onAsync("POST", route) { _ in
            page.edit(field, to: "Jo")
            return fresh
        }
        await page.refresh()
        #expect(page.values == ["first": "Jo", "badge": "Jo", "table": "Patio"])
        #expect(page.view?.sections.first?.items.first?.field?.value == "Sam")
        #expect(page.v14Runtime?.model["attendee"] == .string("Jo"))
        hub.onAsync("POST", route) { _ in
            page.edit(field, to: "June")
            return fresh
        }
        _ = await page.perform(.init(id: "save", submit: true))
        let body = try JSON.decoder.decode(JSONValue.self, from: #require(hub.requests.last?.body))
        #expect(body["context"]?["ui_version"] == .number(18))
        #expect(body["values"] == .object(["first": .string("Jo"), "badge": .string("Jo"), "table": .string("Patio")]))
        #expect(page.values == ["first": "June", "badge": "June", "table": "Patio"])
    }

    @Test(arguments: [true, false]) func secretDraftNeverBecomesPlainText(patch: Bool) async throws {
        let hub = FakeHub()
        hub.on("POST", route, json: #"{"view":{"sections":[{"items":[{"type":"field","key":"contact","name":"contact","kind":"secret","bind":"unsafe"}]}]}}"#)
        let page = model(hub)
        await page.load()
        let field = try #require(page.view?.sections.first?.items.first?.field)
        page.edit(field, to: "private draft")
        #expect(page.v14Runtime?.model["unsafe"] == nil)
        let plain = #"{"type":"field","key":"contact","name":"contact","kind":"text","value":"Public","bind":"display"}"#
        if patch {
            hub.on("POST", route, json: #"{"items":[\#(plain)]}"#)
            _ = await page.perform(.init(id: "replace"))
        } else {
            hub.on("POST", route, json: #"{"view":{"sections":[{"items":[\#(plain)]}]}}"#)
            await page.refresh()
        }
        #expect(page.submitted == ["contact": "Public"])
        #expect(page.v14Runtime?.model["display"] == .string("Public"))
    }

    @Test func privateCopyOptionsAreDeviceLocalAndBounded() {
        let now = Date()
        for (requested, ttl) in [(Int?.none, 30), (1, 5), (45, 45), (500, 300)] {
            let options = ExtensionLocalCopy.options(for: .init(text: "fixture", sensitive: true, clearAfterSeconds: requested), now: now)
            #expect(options[.localOnly] as? Bool == true)
            #expect(options[.expirationDate] as? Date == now.addingTimeInterval(TimeInterval(ttl)))
        }
        #expect(ExtensionLocalCopy.options(for: .init(text: "ordinary"), now: now).isEmpty)
    }

    @Test func privateCopyExpiresOnTheSystemPasteboard() async throws {
        let hub = FakeHub()
        let page = model(hub)
        let copy = ExtensionAction(id: "copy", copy: .init(text: "test-only", sensitive: true, clearAfterSeconds: 1, toast: "Ready"))
        #expect(await page.prepared(copy)().toast == "Ready")
        #expect(UIPasteboard.general.string == "test-only")
        try await Task.sleep(for: .seconds(6))
        #expect(UIPasteboard.general.string == nil)
        let ordinary = ExtensionAction(id: "copy", copy: .init(text: "ordinary"))
        #expect(await page.perform(ordinary).toast == String(localized: "Copied to clipboard"))
        #expect(UIPasteboard.general.string == "ordinary")
        #expect(hub.requests.isEmpty)
        UIPasteboard.general.items = []
    }

    @Test func nativeCopyHasNoEventSlotAndKeyedFoldsSurviveReorder() async throws {
        let socket = ExtensionPageStreamTests.Socket()
        let connection = socket.connect()
        let hub = FakeHub()
        let page = ExtensionViewModel(plugin: "workshop", ui: "form", context: .here().forPage(),
            deps: .init(api: { hub.client }, connection: { connection }))
        defer { page.stream?.close(); connection.disconnect() }
        page.setVisible(true)
        let request = try #require(socket.request?["request_id"]?.string)
        let a = #"{"key":"venue","collapsible":true,"items":[{"type":"button","key":"copy","title":"Copy","action":{"id":"local","copy":{"text":"test-only","sensitive":true,"clear_after_seconds":5}}}]}"#
        let b = #"{"key":"access","collapsible":true,"collapsed":true,"items":[]}"#
        socket.emit(#"{"type":"extension_ui_stream","kind":"snapshot","manager":"owner","request_id":"\#(request)","snapshot":{"protocol":1,"session":"session","epoch":"epoch","version":1,"root_key":"page","view":{"sections":[\#(a),\#(b)]}}}"#)
        let stream = try #require(page.stream)
        let sections = try #require(page.view?.sections)
        let copy = try #require(sections[0].items.first?.action)
        #expect(stream.tree?.slots(action: copy.id).isEmpty == true)
        let requests = socket.sent.count
        #expect(await page.prepared(copy, displayed: stream.displayedRevision)().error == nil)
        #expect(socket.sent.count == requests && hub.requests.isEmpty)
        let folds = page.sectionFolds
        #expect(!folds.collapsed(sections[0], at: 0) && folds.collapsed(sections[1], at: 1))
        folds.toggle(sections[1], at: 1)
        folds.toggle(sections[0], at: 0)
        socket.emit(#"{"type":"extension_ui_stream","kind":"snapshot","manager":"owner","snapshot":{"protocol":1,"session":"session","epoch":"epoch","version":2,"root_key":"page","view":{"sections":[\#(b),\#(a)]}}}"#)
        let reordered = try #require(page.view?.sections)
        #expect(reordered.first?.key == "access")
        #expect(!folds.collapsed(reordered[0], at: 0) && folds.collapsed(reordered[1], at: 1))
        #expect(socket.sent.count == requests)
    }

    @Test func unkeyedSectionsWithTheSameTitleFoldIndependently() throws {
        let json = #"{"sections":[{"title":"Details","collapsible":true,"items":[]},{"title":"Details","collapsible":true,"items":[]}]}"#
        let sections = try JSONDecoder().decode(ExtensionView.self, from: Data(json.utf8)).sections
        let folds = ExtensionSectionFolds()
        folds.reconcile(sections)
        folds.toggle(sections[1], at: 1)
        folds.reconcile(sections)
        #expect(!folds.collapsed(sections[0], at: 0))
        #expect(folds.collapsed(sections[1], at: 1))
    }

    @Test func helloWithoutNativeStreamFallsBackToAnOlderPage() async throws {
        let socket = ExtensionPageStreamTests.Socket(features: [])
        let connection = socket.connect()
        let hub = FakeHub()
        let page = ExtensionViewModel(plugin: "workshop", ui: "form", context: .here().forPage(),
            deps: .init(api: { hub.client }, connection: { connection }))
        defer { page.stream?.close(); connection.disconnect() }
        hub.on("POST", route, json: #"{"view":{"sections":[{"items":[{"type":"field","name":"name","label":"Name","kind":"text","value":"Sam"},{"type":"button","title":"Next","action":{"id":"next","push":{"ui":"details"}}}]}]}}"#)
        page.setVisible(true)
        await page.load()
        let items = try #require(page.view?.sections.first?.items)
        #expect(page.stream?.supported == false && page.stream?.tree == nil)
        #expect(page.submitted == ["name": "Sam"])
        _ = await page.perform(try #require(items.last?.action))
        #expect(page.pushed?.ui == "details" && page.pushed?.presentation == nil)
        #expect(hub.requests.count == 1)
    }

    @Test func assistantCardRefreshPreservesBoundDraftsAndReadsNewDefaults() throws {
        func card(_ table: String) throws -> ExtensionView {
            let json = #"{"sections":[{"items":[{"type":"field","name":"first","bind":"attendee","value":"Sam"},{"type":"field","name":"badge","bind":"attendee"},{"type":"field","name":"table","value":"\#(table)"}]}]}"#
            return try JSONDecoder().decode(ExtensionView.self, from: Data(json.utf8))
        }
        let initial = try card("Garden")
        let model = AssistantViewModel(key: "form", scope: .init(group: "test", conversation: "example"),
            view: initial, store: AssistantViewsStore(), deps: .init(send: { _ in nil }))
        let fields = initial.sections[0].items.compactMap(\.field)
        #expect(model.fieldValue(fields[1]) == "Sam")
        model.edit(fields[0], to: "Jo")
        model.update(try card("Patio"), version: 2)
        #expect(model.fieldValue(fields[1]) == "Jo")
        #expect(model.values["table"] == "Patio")
    }

    @Test func nativeLayoutWrapsAtPhoneAndPadWidths() {
        let height = Theme.Size.tapTarget
        let gap = Theme.Space.m
        let layout = ExtensionColumnsLayout(most: 3, minimum: ExtensionColumns.minimum(.large)) {
            ForEach(0..<6) { _ in TextField("", text: .constant("Guest")).frame(height: height) }
        }
        let host = UIHostingController(rootView: layout)
        for (width, rows) in [(390, 6), (770, 3), (1100, 2)] {
            let size = host.sizeThatFits(in: CGSize(width: CGFloat(width), height: 1000))
            #expect(abs(size.height - (CGFloat(rows) * height + CGFloat(rows - 1) * gap)) <= 1)
        }
    }

    @Test func fieldsAndExplicitSpansUseTheAvailableColumns() {
        let items: [ExtensionComponent] = [.field(.init(name: "first")), .text(.init(span: .auto, text: "Badge")),
                                           .field(.init(span: .full, name: "address")), .row(.init(title: "Table")),
                                           .text(.init(text: "Footer"))]
        #expect(ExtensionColumns.blocks(items, columns: 3) == [.rows([0, 1]), .one(2), .rows([3]), .one(4)])
        #expect(ExtensionColumns.blocks(items, columns: 1) == items.indices.map { .one($0) })
        let minimum = ExtensionColumns.minimum(.large)
        for count in 1...3 {
            let width = CGFloat(count) * minimum + CGFloat(count - 1) * Theme.Space.m
            #expect(ExtensionColumns.count(width: width, minimum: minimum, gap: Theme.Space.m, most: 3) == count)
        }
    }
}
