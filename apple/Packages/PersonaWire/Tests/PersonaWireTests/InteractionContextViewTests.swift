import Foundation
import Testing
import PersonaWire

struct InteractionContextViewTests {
    @Test func readsEvidenceWithoutDecodingPageOrMutationState() throws {
        let payload = #"""
        {
          "title":"Rollout details",
          "fallback":"One region is ready.",
          "sections":[{"items":[{"type":"text","text":"At capacity"}]}],
          "pages":{"extra":{"sections":[{"items":[{"type":"text","text":"A separate page"}]}]}},
          "state":"active",
          "model":{"selected":1},
          "refresh_after":30
        }
        """#
        let evidence = try JSONDecoder().decode(InteractionContextView.self, from: Data(payload.utf8))
        #expect(evidence.fallback == "One region is ready.")
        #if os(watchOS)
        #expect(evidence.view == nil)
        #else
        let view = try #require(evidence.view)
        #expect(view.title == "Rollout details")
        #expect(view.sections.first?.items == [.text(.init(text: "At capacity"))])
        #expect(view.pages == nil)
        #expect(view.model == nil)
        #expect(view.state == nil)
        #expect(view.refreshAfter == nil)
        #endif
    }

    @Test(arguments: [#"{"fallback":"Read this.","sections":false}"#,
                      #"{"fallback":"Read this.","sections":[{"items":{}}]}"#,
                      #"{"fallback":"Read this."}"#])
    func malformedOrMissingLayoutKeepsTheFallback(_ payload: String) throws {
        let evidence = try JSONDecoder().decode(InteractionContextView.self, from: Data(payload.utf8))
        #expect(evidence.fallback == "Read this.")
        #expect(evidence.view == nil)
    }

    @Test(arguments: ["null", "[]", #"{"fallback":42}"#, #"{"fallback":" "}"#])
    func rejectsNonEvidencePayloads(_ payload: String) {
        #expect(throws: DecodingError.self) {
            try JSONDecoder().decode(InteractionContextView.self, from: Data(payload.utf8))
        }
    }
}
