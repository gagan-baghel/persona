import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct ExtensionV15RenderingTests {
    @Test func localControlsChangeVisibleSectionsAndItemsWithStableIdentity() {
        let overview: JSONValue = .object(["$expr": .array([.string("eq"), .array([.string("get"), .string("tab")]), .string("overview")])])
        let details: JSONValue = .object(["$expr": .array([.string("eq"), .array([.string("get"), .string("tab")]), .string("details")])])
        let view = ExtensionView(sections: [
            .init(visible: overview, items: [.text(.init(text: "Overview"))]),
            .init(items: [
                .text(.init(visible: .bool(false), text: "Hidden")),
                .text(.init(visible: details, text: "Details")),
                .text(.init(text: "Always")),
            ]),
        ], model: .init(additionalProperties: ["tab": .string("overview")]))
        let runtime = ExtensionV14Runtime(view: view)
        let initial = ExtensionParts.of(view, liveModel: runtime.model)
        #expect(initial.map(\.id) == ["0.0", "1.0"])
        #expect(initial.flatMap(\.items).map(\.id) == ["0.0", "1.2"])

        #expect(runtime.applySet(.init(additionalProperties: ["tab": .string("details")])))
        let updated = ExtensionParts.of(view, liveModel: runtime.model)
        #expect(updated.map(\.id) == ["1.0"])
        #expect(updated.flatMap(\.items).map(\.id) == ["1.1", "1.2"])
        #expect(ExtensionViewStack.sections(in: view, model: runtime.model).map(\.index) == [1])
    }

    @Test func streamedModelChangesUpdateVisibilityAndKeepOtherLocalChoices() {
        let visibility: JSONValue = .object(["$expr": .array([.string("get"), .string("ready")])])
        var view = ExtensionView(
            sections: [.init(visible: visibility, items: [.text(.init(text: "Ready"))])],
            model: .init(additionalProperties: ["ready": .bool(false), "tab": .string("overview")])
        )
        let model = AssistantViewModel(
            key: "progress", scope: .init(group: "hub", conversation: "chat"), view: view, complete: false,
            store: AssistantViewsStore(), deps: .init(send: { _ in
                Issue.record("Local model changes must not send a reply")
                return ExtensionViewAction()
            })
        )
        #expect(ExtensionParts.of(view, liveModel: model.v14Runtime.model).isEmpty)
        #expect(model.v14Runtime.setValue(.string("details"), forKey: "tab"))

        view.model?.additionalProperties["ready"] = .bool(true)
        model.update(view, version: 1, complete: false)
        #expect(ExtensionParts.of(view, liveModel: model.v14Runtime.model).count == 1)
        #expect(model.v14Runtime.model["tab"] == .string("details"))
    }

    @Test func namedPageVisibilityAndLocalActionsUseTheirOwnModel() async throws {
        let raw = Data(#"""
        {"model":{"rootOnly":true},"sections":[{"items":[
          {"type":"button","title":"Details","action":{"id":"details","push":{"page":"detail"}}}
        ]}],"pages":{"detail":{"model":{"show":false},"sections":[
          {"items":[{"type":"button","title":"Show","action":{"id":"show","set":{"show":true}}}]},
          {"visible":{"$expr":["get","show"]},"items":[{"type":"text","text":"Detail"}]}
        ]}}}
        """#.utf8)
        let view = try #require(ExtensionV14Bindings.decodeView(from: raw)?.view)
        let model = AssistantViewModel(
            key: "sample", scope: .init(group: "hub", conversation: "chat"), view: view,
            store: AssistantViewsStore(), deps: .init(send: { _ in
                Issue.record("Local navigation and visibility controls must not send a reply")
                return ExtensionViewAction()
            })
        )
        guard case .button(let detail) = view.sections[0].items[0] else {
            Issue.record("Expected a detail button")
            return
        }
        _ = await model.perform(detail.action)
        #expect(model.page == "detail")
        #expect(ExtensionParts.of(model.view, liveModel: model.v14Runtime.model).count == 1)
        guard case .button(let show) = model.view.sections[0].items[0] else {
            Issue.record("Expected a visibility button")
            return
        }
        _ = await model.perform(show.action)
        #expect(ExtensionParts.of(model.view, liveModel: model.v14Runtime.model).count == 2)

        model.back()
        #expect(model.v14Runtime.model["show"] == nil)
        #expect(model.v14Runtime.model["rootOnly"] == .bool(true))
        _ = await model.perform(detail.action)
        #expect(ExtensionParts.of(model.view, liveModel: model.v14Runtime.model).count == 2)
    }

    @Test func questionEvidenceLosesActionsLinksAndModel() throws {
        let raw = Data(#"""
        {
          "fallback":"Compare two routes.",
          "model":{"selection":"north"},
          "pages":{"new":{"sections":[]}},
          "sections":[{
            "link":{"title":"Open","action":{"id":"section","push":"new"}},
            "items":[
              {"type":"button","title":"Send","action":{"id":"button","reply":"Yes"}},
              {"type":"link","title":"Leave","url":"https://example.com"},
              {"type":"html","html":"<p>Bridge</p>"},
              {"type":"row","title":"Route","action":{"id":"row","push":"new"}},
              {"type":"grid","tiles":[{"title":"North","action":{"id":"tile","set":{"selection":"north"}}}]},
              {"type":"graph","nodes":[{"id":"n","title":"North","action":{"id":"node","push":"new"},
                "links":[{"title":"External","url":"https://example.com"}]}]}
            ]
          }]
        }
        """#.utf8)
        let wire = try JSONDecoder().decode(ExtensionView.self, from: raw)
        let display = ExtensionEvidenceView.displayView(wire)
        #expect(display.model == nil)
        #expect(display.pages == nil)
        #expect(display.fallback == "Compare two routes.")
        let section = try #require(display.sections.first)
        #expect(section.link == nil)
        #expect(section.items.map(\.type) == ["row", "grid", "graph"])
        guard case .row(let row) = section.items[0],
              case .grid(let grid) = section.items[1],
              case .graph(let graph) = section.items[2] else {
            Issue.record("Expected the static evidence components")
            return
        }
        #expect(row.action == nil)
        #expect(grid.tiles.first?.action == nil)
        #expect(graph.nodes.first?.action == nil)
        #expect(graph.nodes.first?.links == nil)
    }
    @Test func malformedComponentsLeaveThePlainFallback() throws {
        let raw = Data(#"""
        {"fallback":"Compare the routes.","sections":[{"items":[
          {"type":"graph","nodes":false},{"type":"table","columns":false},{"type":"text","text":false}
        ]}]}
        """#.utf8)
        let context = try JSONDecoder().decode(InteractionContextView.self, from: raw)
        let display = try ExtensionEvidenceView.displayView(#require(context.view))
        #expect(display.sections.isEmpty)
        #expect(display.fallback == "Compare the routes.")
    }

}
