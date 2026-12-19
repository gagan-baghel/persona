import PersonaWire
import SwiftUI

struct AgyProfileWizard: View {
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let profiles: AgyProfilesModel
    let initialID: String?
    @State private var createdID: String?
    @State private var identifier = ""
    @State private var displayName = ""
    @State private var headless = false

    private var target: String? { createdID ?? initialID }
    private var profile: AgyProfileView? {
        guard let target else { return nil }
        return profiles.list?.profiles.first { $0.id == target }
    }
    private var machineName: String { app.machine(profiles.machine)?.title ?? profiles.machine.id }
    private var name: String { displayName.trimmingCharacters(in: .whitespacesAndNewlines) }

    nonisolated static func valid(id: String, name: String) -> Bool {
        guard id != "native", id != "default", (1...32).contains(id.utf8.count),
              name.utf8.count <= 128, name.rangeOfCharacter(from: CharacterSet(charactersIn: "@\r\n\t\0")) == nil
        else { return false }
        let letters = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyz0123456789")
        guard let first = id.unicodeScalars.first, letters.contains(first) else { return false }
        return id.unicodeScalars.allSatisfy { letters.contains($0) || $0 == "_" || $0 == "-" }
    }

    var body: some View {
        NavigationStack {
            Form {
                if target == nil {
                    identify
                } else if let profile {
                    if profile.signedIn == true {
                        Text("Signed in to \(profile.title)")
                        Button("Done") { dismiss() }.lineLimit(1)
                    } else {
                        signIn(profile)
                    }
                } else {
                    Text("The new account wasn't returned. Refresh the account list.")
                }
                if !profiles.online(app) || profiles.failure != nil {
                    AgyProfilesStatus(profiles: profiles)
                }
            }
            .themedPage()
            .navigationTitle("Antigravity")
            .toolbar { SheetClose(disabled: profiles.saving) { dismiss() } }
        }
        .interactiveDismissDisabled(profiles.saving)
        .task(id: pendingID) {
            guard let id = pendingID else { return }
            while !Task.isCancelled, pendingID == id {
                do { try await Task.sleep(for: .seconds(3)) } catch { return }
                guard pendingID == id else { return }
                await profiles.load(app)
                if profile?.signedIn == true { app.launchersChanged() }
            }
        }
    }

    private var pendingID: String? {
        guard phase == .active, profiles.online(app), let profile, profile.signedIn != true else { return nil }
        return profile.id
    }

    private var identify: some View {
        Section {
            Text("Add an independent Antigravity account on \(machineName)")
                .font(Theme.Font.heading)
            TextField("Account ID", text: $identifier)
                .textInputAutocapitalization(.never).autocorrectionDisabled()
            TextField("Display name (optional)", text: $displayName)
            Button {
                let input = AgyProfileAddBody(id: identifier, displayName: name.isEmpty ? nil : name)
                Task {
                    if await profiles.add(input, app: app) { createdID = input.id }
                }
            } label: {
                HStack {
                    Text("Continue").lineLimit(1)
                    if profiles.saving { ProgressView() }
                }
            }
            .disabled(!profiles.canWrite(app) || !Self.valid(id: identifier, name: name))
        } footer: {
            Text("Use 1–32 lowercase letters, digits, hyphens or underscores. Start with a letter or digit. The IDs default and native are reserved. Names must fit in 128 bytes and cannot contain @.")
        }
        .disabled(profiles.saving)
    }

    private func signIn(_ profile: AgyProfileView) -> some View {
        Section {
            Text("Run this command in Terminal on \(machineName) to sign in to \(profile.title).")
            if profile.headlessLoginCommand != nil, profile.loginCommand != nil {
                Toggle("No browser on this computer", isOn: $headless)
            }
            if let command = headless ? profile.headlessLoginCommand : (profile.loginCommand ?? profile.headlessLoginCommand) {
                Text(verbatim: command).font(Theme.Font.code).textSelection(.enabled)
                Button("Copy command") {
                    CodeCopy.copy(command, said: String(localized: "Command copied"))
                }
                .lineLimit(1)
            }
            if profiles.online(app) {
                ProgressView("Waiting for sign-in…")
            }
        }
    }
}
