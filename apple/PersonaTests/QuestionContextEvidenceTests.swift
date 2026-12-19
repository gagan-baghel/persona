import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct QuestionContextEvidenceTests {
    private static let evidence = #"""
    {"title":"Rollout details","fallback":"**One region** is ready.",
     "sections":[{"items":[{"type":"text","text":"At capacity"}]}]}
    """#

    private func question(context: String? = nil, kind: String = "question") throws -> Interaction {
        let field = context.map { ",\"context_view\":\($0)" } ?? ""
        let json = """
        {"id":"question","machine_id":"hub","session_id":"chat","kind":"\(kind)",
         "tool_name":"ask_user","questions":[{"question":"Roll out now?","multi_select":false,
         "options":[{"label":"Wait"},{"label":"Continue"}]}]\(field)}
        """
        return try JSON.decoder.decode(Interaction.self, from: Data(json.utf8))
    }

    @Test(arguments: [nil, "null", "false", #"{"fallback":9}"#] as [String?])
    func legacyAndMalformedEvidenceKeepAnAnswerableQuestion(_ context: String?) throws {
        let question = try question(context: context)
        #expect(question.contextView == nil)
        #expect(question.questions?.first?.options.map(\.label) == ["Wait", "Continue"])
    }

    @Test func evidenceIsOnlyAttachedToQuestions() throws {
        let permission = try question(context: Self.evidence, kind: "permission")
        #expect(permission.contextView == nil)
    }

    @Test func eachDensityUsesTheExpectedPresentation() throws {
        let context = try #require(question(context: Self.evidence).contextView)
        let view = try #require(context.view)
        #expect(QuestionEvidencePresentation(context, density: .auto) == .inline(view))
        #expect(QuestionEvidencePresentation(context, density: .compact) == .compact(view, summary: "**One region** is ready."))
        #expect(QuestionEvidencePresentation(context, density: .textOnly) == .plainText("**One region** is ready."))
    }

    @Test(arguments: VisualAnswersDensity.allCases)
    func missingLayoutUsesOnlyPlainText(_ density: VisualAnswersDensity) throws {
        let context = try #require(question(context: #"{"fallback":"Read this.","sections":false}"#).contextView)
        #expect(QuestionEvidencePresentation(context, density: density) == .plainText("Read this."))
    }

    @Test func watchSummaryTransportKeepsOnlyFallbackAndOrdinaryOptions() throws {
        let question = try question(context: Self.evidence)
        let summary = WatchSummary(sessions: [], interactions: [question], machines: [])
        let bytes = try JSONEncoder().encode(summary)
        let watch = try JSONDecoder().decode(WatchSummary.self, from: bytes)
        let watchQuestion = try #require(watch.interactions.first)
        #expect(watchQuestion.contextView?.fallback == "**One region** is ready.")
        #expect(watchQuestion.contextView?.view == nil)
        #expect(watchQuestion.questions?.first?.options.map(\.label) == ["Wait", "Continue"])
        #expect(question.contextView?.view != nil)
        #expect(!String(decoding: bytes, as: UTF8.self).contains("At capacity"))
    }
}
