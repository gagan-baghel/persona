import PersonaWire
import SwiftUI

struct AgyProfilesSection: View {
    @Environment(AppModel.self) private var app
    @State private var profiles: AgyProfilesModel
    @State private var managing = false
    let launchers: [Launcher]
    let inSettings: Bool

    init(machine: MachineRef, launchers: [Launcher] = [], inSettings: Bool = false) {
        _profiles = State(initialValue: AgyProfilesModel(machine: machine))
        self.launchers = launchers
        self.inSettings = inSettings
    }

    var body: some View {
        Group {
            if inSettings {
                Section {
                    manage
                    NavigationLink {
                        MachineDetailView(ref: profiles.machine)
                    } label: {
                        Text(app.machine(profiles.machine)?.title ?? profiles.machine.id)
                    }
                    AgyProfilesStatus(profiles: profiles)
                }
                if profiles.list != nil { AgySchedulingSection(profiles: profiles) }
            } else {
                manage.card()
            }
        }
        .onChange(of: launchers, initial: true) { _, catalog in profiles.setLaunchers(catalog) }
        .task(id: profiles.online(app)) { await profiles.load(app) }
        .sheet(isPresented: $managing) {
            AgyProfilesSheet(profiles: profiles, showSettings: !inSettings)
        }
    }

    private var manage: some View {
        Button { managing = true } label: {
            HStack {
                Text("Manage Antigravity accounts").lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                ThemedIcon(Theme.Icon.disclosure).foregroundStyle(.secondary)
            }
            .contentShape(.rect)
            .tapTargetHeight()
        }
        .accessibilityIdentifier("agy.manage")
    }
}

struct AgyProfilesStatus: View {
    @Environment(AppModel.self) private var app
    let profiles: AgyProfilesModel

    var body: some View {
        if !profiles.online(app) {
            Text("This computer is offline. Accounts are read-only until it reconnects.")
                .foregroundStyle(.secondary)
        } else if profiles.loading || profiles.saving {
            ProgressView()
        } else if let failure = profiles.failure {
            Text(failure).foregroundStyle(Theme.cautionText)
            Button("Retry") { Task { await profiles.load(app) } }.lineLimit(1)
        }
    }
}

struct AgyProfilesSheet: View {
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    let profiles: AgyProfilesModel
    var showSettings = true
    @State private var removing: String?
    @State private var wizard = false
    @State private var loginID: String?

    var body: some View {
        let machine = profiles.machine
        NavigationStack {
            List {
                Section(app.machine(machine)?.title ?? machine.id) {
                    AgyProfilesStatus(profiles: profiles)
                    ForEach(profiles.accounts.rows) { account in
                        AgyAccountRow(account: account)
                        if let profile = account.profile, let id = profile.id, !id.isEmpty, account.id != "agy" {
                            controls(profile, id: id)
                        }
                    }
                    Button("Add independent account") {
                        loginID = nil
                        wizard = true
                    }
                    .lineLimit(1)
                    .disabled(!profiles.canWrite(app))
                }
                if profiles.list != nil { AgySchedulingSection(profiles: profiles) }
                if showSettings, AssistantSettingsRequestScope(app).machines(app).contains(where: { $0.ref == machine && $0.online }) {
                    NavigationLink {
                        ClaudeSettingsView(agent: .agy, initialMachine: machine)
                    } label: {
                        Text("Antigravity Settings")
                    }
                }
            }
            .themedPage()
            .navigationTitle("Antigravity")
            .toolbar { SheetClose(disabled: profiles.saving) { dismiss() } }
            .refreshable { await profiles.load(app) }
            .task(id: profiles.online(app)) { await profiles.load(app) }
            .sheet(isPresented: $wizard) {
                AgyProfileWizard(profiles: profiles, initialID: loginID)
            }
            .alert("Remove Antigravity account?", isPresented: Binding(
                get: { removing != nil }, set: { if !$0 { removing = nil } }
            ), presenting: removing) { id in
                Button("Cancel", role: .cancel) {}
                Button("Delete", role: .destructive) { Task { await profiles.remove(id, app: app) } }
                    .disabled(!profiles.canWrite(app))
            } message: { id in
                Text("Removing \(id) stops its sessions and deletes its sign-in and local conversation index. Shared settings and skills are kept.")
            }
        }
        .interactiveDismissDisabled(profiles.saving)
    }

    @ViewBuilder private func controls(_ profile: AgyProfileView, id: String) -> some View {
        Group {
            Toggle(isOn: Binding(
                get: { profile.enabled == true },
                set: { enabled in
                    Task { await profiles.patch(AgyProfilesPatchBody(id: id, enabled: enabled), app: app) }
                }
            )) {
                Text("Enable \(profile.title)")
            }
            if profile.signedIn != true {
                Button("Sign in on this computer") {
                    loginID = id
                    wizard = true
                }
                .lineLimit(1)
            }
            Button("Remove \(profile.title)", role: .destructive) { removing = id }
                .lineLimit(1)
        }
        .disabled(!profiles.canWrite(app))
    }
}
