import Foundation
import Testing
@testable import PersonaWire

struct ExtensionV15Tests {
    @Test func decodesVisibilityAndUsesTheCurrentModel() throws {
        let raw = Data(#"""
        {
          "model": {"tab":"summary"},
          "sections":[
            {"visible":{"$expr":["eq",["get","tab"],"summary"]},"items":[{"type":"text","text":"Summary"}]},
            {"items":[{"type":"text","visible":false,"text":"Hidden"},
                      {"type":"text","visible":{"$expr":["eq",["get","tab"],"details"]},"text":"Details"}]}
          ]
        }
        """#.utf8)
        let view = try #require(ExtensionV14Bindings.decodeView(from: raw)?.view)
        let model = try #require(view.model?.additionalProperties)
        #expect(ExtensionV14Bindings.validate(view: view).isEmpty)
        #expect(ExtensionVisibility.shows(view.sections[0].visible, model: model))
        #expect(ExtensionVisibility.shows(view.sections[0].items[0].visibility, model: model))
        #expect(!ExtensionVisibility.shows(view.sections[1].items[0].visibility, model: model))
        #expect(!ExtensionVisibility.shows(view.sections[1].items[1].visibility, model: model))
        let details: [String: JSONValue] = ["tab": .string("details")]
        #expect(!ExtensionVisibility.shows(view.sections[0].visible, model: details))
        #expect(ExtensionVisibility.shows(view.sections[1].items[1].visibility, model: details))
    }

    @Test func streamsV15ComponentsWithoutLosingTheirFields() throws {
        let frames = [
            #"{"op":"surface_begin","protocol":2,"surface_id":"sample","seq":1,"ui_version":15,"fallback":"Route and time estimates.","model":{"show":false}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"sample","seq":2,"section_key":"route","item_key":"graph","item":{"type":"graph","visible":{"$expr":["get","show"]},"nodes":[{"id":"a","title":"Start"},{"id":"b","title":"Finish"}],"edges":[{"from":"a","to":"b","label":"Walk","tone":"positive"}],"steps":[{"title":"Walk to the finish","detail":"Stay on the path","nodes":["b"],"edges":[{"from":"a","to":"b"}]}]}}"#,
            #"{"op":"patch_item","protocol":2,"surface_id":"sample","seq":3,"section_key":"route","item_key":"table","item":{"type":"table","columns":[{"title":"Minutes"}],"rows":[["20"],["3"]],"sortable":true,"cell_styles":[{"row":0,"col":0,"tone":"caution","badge":{"text":"Longer"}}]}}"#,
            #"{"op":"patch_model","protocol":2,"surface_id":"sample","seq":4,"patch":{"show":true}}"#,
            #"{"op":"surface_commit","protocol":2,"surface_id":"sample","seq":5}"#,
        ]
        var reducer = ExtensionSurfaceStreamReducer()
        for frame in frames.prefix(3) { try reducer.applyJSON(Data(frame.utf8)) }
        let item = reducer.buildView().sections[0].items[0]
        #expect(!ExtensionVisibility.shows(item.visibility, model: reducer.model))
        for frame in frames.suffix(2) { try reducer.applyJSON(Data(frame.utf8)) }
        let view = try #require(reducer.committedView)
        guard case .graph(let graph) = view.sections[0].items[0],
              case .table(let table) = view.sections[0].items[1] else {
            Issue.record("Expected graph and table")
            return
        }
        #expect(ExtensionVisibility.shows(graph.visible, model: reducer.model))
        #expect(graph.edges?.first?.label == "Walk")
        #expect(graph.edges?.first?.tone == "positive")
        #expect(graph.steps?.first?.title == "Walk to the finish")
        #expect(graph.steps?.first?.edges?.first?.to == "b")
        #expect(table.sortable == true)
        #expect(table.columns.map(\.title) == ["Minutes"])
        #expect(table.cellStyles?.first?.row == 0)
        #expect(table.cellStyles?.first?.col == 0)
        #expect(table.cellStyles?.first?.badge?.text == "Longer")
        #expect(reducer.isReadOnly)
    }
}
