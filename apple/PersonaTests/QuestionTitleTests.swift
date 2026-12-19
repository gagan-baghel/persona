import Foundation
import Testing
@testable import Persona

/// Who a question card says asks (#24745): an Agent's question names the Agent, Claude Code's own tool included; only
/// Persona's own questions (its `ask_user`, its manager's cards) say Persona.
@MainActor
struct QuestionTitleTests {
    private func question(tool: String?, agent: String? = nil) -> Interaction {
        Interaction(id: "ix-1", machineID: "mac-1", sessionID: "agent-1", kind: .question, toolName: tool, agent: agent)
    }

    @Test func claudeCodesQuestionNamesClaude() {
        #expect(question(tool: "AskUserQuestion").title == String(localized: "Claude Has a Question"))
        #expect(question(tool: "AskUserQuestion", agent: "claude").title == String(localized: "Claude Has a Question"))
        #expect(question(tool: nil, agent: "claude").title == String(localized: "Claude Has a Question"))
    }

    @Test func anotherAgentKeepsItsName() {
        #expect(question(tool: "AskUserQuestion", agent: "codex").title == String(localized: "\("Codex") Has a Question"))
    }

    @Test(arguments: ["ask_user", "persona_triage", "persona_tool_loop", nil])
    func personasOwnQuestionsSayPersona(_ tool: String?) {
        #expect(question(tool: tool).title == String(localized: "Persona Has a Question"))
    }
}
