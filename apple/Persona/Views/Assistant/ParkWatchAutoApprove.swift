import SwiftUI

/// The command-watch switch's own write path, separate from AgentFollowUpModel.Change so this approval setting does
/// not share a merge surface with unrelated follow-up controls.
@Observable @MainActor final class ParkWatchAutoApproveModel {
    var value: Bool
    private(set) var saving = false

    @ObservationIgnored private let deps: AgentFollowUpModel.Deps
    @ObservationIgnored private var client: APIClient?

    init(on: Bool, deps: AgentFollowUpModel.Deps = .live) {
        value = on
        self.deps = deps
    }

    private var api: APIClient? {
        if client == nil { client = deps.api()?.currentAssistantSettings() }
        return client
    }

    func toggle(to on: Bool, state: APIClient.AssistantState) async {
        guard !saving, let api, value != on else { return }
        let before = value
        value = on
        saving = true
        defer { saving = false }
        do {
            var body = APIClient.AssistantConfigBody()
            body.parkWatchAutoApprove = on
            let answer = try await api.manager(state.manager).setAssistant(body)
            let ownerMatches = (state.manager ?? "").isEmpty || answer.manager == state.manager
            guard ownerMatches, answer.parkWatchAutoApprove == on else {
                throw APIError(status: 0, message: String(localized: "The hub did not confirm the command-watch approval setting. Reload before trying again.", table: "ParkWatchAutoApprove"))
            }
            value = on
            deps.saved(answer)
        } catch {
            value = before
            let text = error.shown ?? String(localized: "Can't reach the hub")
            deps.toast(Toast(String(localized: "Couldn't save: \(text) [Agent Follow-Up]"), style: .error))
        }
    }
}

struct ParkWatchAutoApproveSection: View {
    let state: APIClient.AssistantState
    @State private var model: ParkWatchAutoApproveModel

    init(state: APIClient.AssistantState) {
        self.state = state
        _model = State(initialValue: ParkWatchAutoApproveModel(on: state.parkWatchAutoApprove ?? false))
    }

    var body: some View {
        if let on = state.parkWatchAutoApprove {
            Section {
                SettingsSwitchRow(title: String(localized: "Approve Command Watches Without Asking", table: "ParkWatchAutoApprove"),
                                  symbol: Theme.Icon.supervised, titleLines: 2,
                                  accessibilityID: "assistant-park-watch-auto-approve",
                                  isOn: Binding(get: { model.value }, set: { value in
                    Task { await model.toggle(to: value, state: state) }
                }))
                .disabled(model.saving)
            } header: {
                Text(String(localized: "Command watches [Agent Follow-Up]", table: "ParkWatchAutoApprove"))
            } footer: {
                Text(String(localized: "Off by default. When on, permitted watch commands run without review or approval cards. Forbidden credential reads, destructive or privileged operations, redirection and shell pipelines stay refused. Applies to new and restored watches.", table: "ParkWatchAutoApprove"))
            }
            .onChange(of: on) { _, newValue in
                if !model.saving { model.value = newValue }
            }
        }
    }
}
