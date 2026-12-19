import PersonaWire
import SwiftUI

extension AgyPoolMode {
    nonisolated var schedulingLabel: String {
        switch self {
        case .explicit: String(localized: "Explicit isolation")
        case .autoFallback: String(localized: "Automatic account fallback")
        case .pooled: String(localized: "Account pooling")
        case .unknown: String(localized: "Unknown scheduling mode")
        }
    }
}

struct AgySchedulingSection: View {
    @Environment(AppModel.self) private var app
    let profiles: AgyProfilesModel
    @State private var confirmation: AgyPoolMode?
    @State private var expanded = false

    private var mode: AgyPoolMode? { profiles.list?.poolMode }

    var body: some View {
        Section("Antigravity scheduling mode") {
            option(.explicit)
            Text("Explicit isolation keeps other accounts out of automatic scheduling by default. Usage-limit fallbacks you configured manually still apply. Signing in twice with the same account does not add quota.")
                .font(Theme.Font.label).foregroundStyle(.secondary)
            DisclosureSection(isExpanded: $expanded) {
                Text(Self.risk).font(Theme.Font.label).foregroundStyle(.secondary)
                option(.autoFallback)
                option(.pooled)
            } label: {
                Text("Non-isolated · Cross-account scheduling risk")
                    .font(Theme.Font.secondaryStrong).foregroundStyle(Theme.cautionText)
            }
        }
        .onChange(of: mode, initial: true) { _, next in
            expanded = next?.crossAccount == true
        }
        .alert("Enable cross-account scheduling?", isPresented: Binding(
            get: { confirmation != nil },
            set: { if !$0 { confirmation = nil } }
        ), presenting: confirmation) { next in
            Button("Cancel", role: .cancel) { confirmation = nil }
            Button("Enable cross-account scheduling") { save(next, confirmed: true) }
                .disabled(!profiles.canWrite(app))
        } message: { next in
            Text(verbatim: "\(next.schedulingLabel)\n\n\(Self.risk)")
        }
    }

    private static var risk: String {
        String(localized: "Automatic fallback can switch accounts after a limit, and pooling can distribute concurrent starts on this computer. Use paid subscriptions or enterprise seats. Rotating free or personal accounts to bypass individual quotas may trigger upstream terms-of-service and abuse controls.")
    }

    private func option(_ next: AgyPoolMode) -> some View {
        Button {
            if next.crossAccount { confirmation = next } else { save(next, confirmed: false) }
        } label: {
            HStack {
                Text(next.schedulingLabel).lineLimit(1)
                Spacer()
                if mode == next { ThemedIcon(Theme.Icon.done).foregroundStyle(Theme.accent) }
            }
            .contentShape(.rect)
        }
        .disabled(!profiles.canWrite(app) || mode == next)
        .accessibilityAddTraits(mode == next ? .isSelected : [])
    }

    private func save(_ next: AgyPoolMode, confirmed: Bool) {
        let change = AgyProfilesPatchBody(poolMode: next, confirmNonIsolated: confirmed ? true : nil)
        Task { await profiles.patch(change, app: app) }
    }
}
