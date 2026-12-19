import Foundation
import Observation
import PersonaWire

@MainActor @Observable
final class AgyProfilesModel {
    let machine: MachineRef
    private(set) var list: AgyProfilesList? {
        didSet { updateAccounts() }
    }
    private(set) var accounts = AgyAccounts(launchers: [], profiles: [])
    private var launchers: [Launcher] = []
    private(set) var saving = false
    private(set) var loading = false
    private(set) var failure: String?
    private var generation = 0

    init(machine: MachineRef) {
        self.machine = machine
    }

    var hasLaunchers: Bool { !launchers.isEmpty }

    var availableCount: Int? {
        guard list != nil, !loading, !saving, failure == nil else { return nil }
        return accounts.availableCount
    }

    func setLaunchers(_ catalog: [Launcher]) {
        launchers = catalog.filter { AgyAccountChoice.matches($0.name) }
        updateAccounts()
    }

    private func updateAccounts() {
        accounts = AgyAccounts(launchers: launchers, profiles: list?.profiles ?? [])
    }

    func online(_ app: AppModel) -> Bool {
        guard let computer = app.machine(machine) else { return false }
        return computer.online && !computer.isPending && app.api(machine.group) != nil
    }

    func canWrite(_ app: AppModel) -> Bool {
        online(app) && !saving && !loading && list != nil
    }

    func load(_ app: AppModel) async {
        guard !saving else { return }
        generation += 1
        let request = generation
        loading = false
        guard online(app), let api = app.api(machine.group) else { return }
        loading = true
        defer { if generation == request { loading = false } }
        do {
            let result = try await api.agyProfiles(machine: machine.id)
            guard generation == request, !Task.isCancelled else { return }
            list = result
            failure = nil
        } catch {
            guard generation == request, !error.isCancellation else { return }
            failure = error.shown ?? String(localized: "Couldn't load Antigravity accounts.")
        }
    }

    func add(_ input: AgyProfileAddBody, app: AppModel) async -> Bool {
        guard await save(app, change: { api in
            try await api.addAgyProfile(machine: self.machine.id, body: input)
        }) else { return false }
        guard list?.profiles.contains(where: { $0.id == input.id }) == true else {
            failure = String(localized: "The new account wasn't returned. Refresh the account list.")
            return false
        }
        return true
    }

    func patch(_ input: AgyProfilesPatchBody, app: AppModel) async {
        guard !input.needsConfirmation() || input.confirmNonIsolated == true else { return }
        _ = await save(app) { api in
            try await api.patchAgyProfiles(machine: self.machine.id, body: input)
        }
    }

    func remove(_ id: String, app: AppModel) async {
        guard !id.isEmpty else { return }
        let removed = await save(app) { api in
            try await api.deleteAgyProfile(machine: self.machine.id, id: id)
        }
        if removed { setLaunchers(launchers.filter { $0.name != "agy@\(id)" }) }
    }

    private func save(_ app: AppModel, change: (APIClient) async throws -> AgyProfilesList) async -> Bool {
        guard canWrite(app), let api = app.api(machine.group) else { return false }
        saving = true
        failure = nil
        defer { saving = false }
        do {
            list = try await change(api)
            app.launchersChanged()
            return true
        } catch {
            failure = error.shown
            return false
        }
    }
}
