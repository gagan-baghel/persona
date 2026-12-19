#if DEBUG
import SwiftUI
import PersonaWire

extension EnvironmentValues {
    @Entry var streamScrollFixture: StreamScrollFixture.Model? = nil
}

/// An offline conversation driven through the production event handlers. Two explicit stages let tests move the real
/// scroll view while the reply is still live, then finish the same turn on demand.
struct StreamScrollFixture: View {
    enum Scenario: String {
        case assistant, agent, clearFirst, agentClearFirst, work

        var style: ChatStyle {
            switch self {
            case .agent, .agentClearFirst: .dev
            case .assistant, .clearFirst, .work: .assistant
            }
        }

        var clearBeforeItem: Bool { self == .clearFirst || self == .agentClearFirst }
    }

    enum Phase: String { case idle, preparing, streaming, finishing, finished }

    @Observable @MainActor
    final class Model {
        let scenario: Scenario
        let key = SessionKey(machineID: "fixture", sessionID: "stream-scroll")
        let replyID = "stream-reply"
        let workID = "w-stream-prompt"
        let handoff = ScrollTrace.Handoff()
        let appModel: AppModel
        private(set) var phase: Phase = .idle
        private let paragraphs: [String]
        private var session: Session
        private var seq = 0
        private let history = "stream-scroll-history"

        init(scenario: Scenario) {
            self.scenario = scenario
            appModel = AppModel(
                stateFolder: FileManager.default.temporaryDirectory.appending(path: "stream-scroll-\(UUID())"),
                readHubRegistry: { .registry(HubRegistry()) }
            )
            let rawSession = #"{"machine_id":"fixture","session_id":"stream-scroll","title":"Stream scroll fixture","cwd":"","status":"idle","state":"idle"}"#
            guard var row = try? JSON.decoder.decode(Session.self, from: Data(rawSession.utf8)) else {
                preconditionFailure("The stream scroll fixture must describe a valid conversation")
            }
            row.assistant = scenario.style == .assistant
            session = row
            let count = scenario.style == .dev ? 48 : 24
            paragraphs = (1...count).map { index in
                "Section \(index). The field guide follows a path through the forest, where each trail marker records its own distance and elevation. The next marker describes what changes beyond the bend."
            } + ["The last trail marker is in view"]

            publishStatus(.idle)
            store.stopCaching()
            let items = (1...24).flatMap { index in
                [item(id: "question-\(index)", role: "user", text: "Where is trail marker \(index)?"),
                 item(id: "answer-\(index)", text: "Trail marker \(index) stands beside the forest path, where the ridge comes into view.")]
            }
            deliver(items, backlog: true, from: nil)
        }

        var store: ChatStore { appModel.chat(key) }

        func start() async {
            guard phase == .idle else { return }
            phase = .preparing
            let from = seq
            var items = [item(id: "stream-prompt", role: "user", text: "Write a field guide for the trail.")]
            if scenario == .work {
                for index in 1...4 {
                    var call = item(id: "work-call-\(index)", kind: .toolUse)
                    call.toolUseID = call.id
                    call.toolName = "Read"
                    call.toolInput = .object(["file_path": .string("trail-\(index).txt")])
                    var result = item(id: "work-result-\(index)", role: "user", kind: .toolResult, text: "Trail notes loaded.")
                    result.toolUseID = call.id
                    items += [call, result]
                }
            }
            deliver(items, from: from)
            publishStatus(.working)
            for length in [paragraphs.count / 3, paragraphs.count * 2 / 3, paragraphs.count] {
                try? await Task.sleep(for: .milliseconds(250))
                guard !Task.isCancelled else { return }
                delta(paragraphs.prefix(length).joined(separator: "\n\n"))
            }
            try? await Task.sleep(for: .milliseconds(500))
            guard !Task.isCancelled else { return }
            phase = .streaming
        }

        func finish() async {
            guard phase == .streaming else { return }
            phase = .finishing
            let text = paragraphs.joined(separator: "\n\n") + "."
            delta(text)
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }

            if scenario.clearBeforeItem {
                delta("")
                try? await Task.sleep(for: .milliseconds(600))
                guard !Task.isCancelled else { return }
            }
            let from = seq
            var reply = item(id: replyID, text: text)
            deliver([reply], from: from)
            if !scenario.clearBeforeItem { delta("") }
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled else { return }

            publishStatus(.idle)
            reply.usage = [TokenUsage(input: 1_200, output: 900)]
            deliver([reply], from: from)
            phase = .finished
        }

        private func delta(_ text: String) {
            appModel.handle(.delta(key, text: text), group: key.group)
        }

        private func deliver(_ items: [Item], backlog: Bool = false, from: Int?) {
            let span = ItemSpan(history: history, from: from, to: seq)
            appModel.handle(.items(key, items, backlog: backlog, hasMore: false, span: span, moreAfter: false), group: key.group)
        }

        private func publishStatus(_ status: SessionStatus) {
            session.status = status
            session.state = status == .working ? .working : .idle
            appModel.applySessions([key.machineRef: [session]], complete: false)
        }

        private func item(id: String, role: String = "assistant", kind: ItemKind = .text, text: String? = nil) -> Item {
            seq += 1
            return Item(id: id, seq: seq, ts: .now, role: role, kind: kind, text: text)
        }
    }

    struct Launch: View {
        let scenario: Scenario
        @State private var fixture: Model?

        var body: some View {
            ZStack {
                Color.clear
                if let fixture { StreamScrollFixture(fixture) }
            }
            .task { if fixture == nil { fixture = Model(scenario: scenario) } }
        }
    }

    private let fixture: Model
    @State private var advance = 0

    init(_ fixture: Model) { self.fixture = fixture }

    var body: some View {
        NavigationStack {
            ChatView(key: fixture.key, style: fixture.scenario.style)
                .environment(fixture.appModel)
                .environment(\.streamScrollFixture, fixture)
        }
        .overlay(alignment: .top) {
            Button { advance += 1 } label: { Text(verbatim: "Advance fixture") }
                .buttonStyle(.bordered)
                .accessibilityIdentifier("stream-scroll.advance")
                .accessibilityValue(Text(verbatim: fixture.phase.rawValue))
                .disabled((fixture.phase == .idle && !fixture.store.backlogBuilt)
                          || fixture.phase == .preparing || fixture.phase == .finishing || fixture.phase == .finished)
        }
        .task(id: advance) {
            switch advance {
            case 1: await fixture.start()
            case 2: await fixture.finish()
            default: break
            }
        }
    }
}
#endif
