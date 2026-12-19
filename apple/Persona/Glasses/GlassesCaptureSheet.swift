#if os(iOS)
import SwiftUI

/// Glasses Photo (docs/apple/meta-glasses.md): connect the Meta glasses, preview what they see, take a photo and attach it.
/// Works in both builds: without the SDK, `MetaGlasses` only reports that the glasses are not built in.
struct GlassesCaptureSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var glasses = MetaGlasses.shared
    @State private var allowed = false
    @State private var photo: UIImage?
    @State private var busy = false
    var pick: (UIImage) -> Void

    var body: some View {
        NavigationStack {
            Group {
                if !glasses.registered {
                    connectView
                } else if !allowed {
                    permissionView
                } else {
                    captureView
                }
            }
            .navigationTitle("Glasses Photo")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose { dismiss() }
            }
            // Re-read after registration changes and after every Meta AI callback: coming back from Meta AI, the
            // callback (onOpenURL) can land after the scene is active again, so the `.active` read alone can be stale.
            .task(id: PermissionCheck(registered: glasses.registered, callbacks: glasses.callbacksHandled)) {
                guard glasses.registered else {
                    allowed = false
                    return
                }
                let granted = await glasses.cameraAllowed()
                // While a step runs (requestCamera waiting on Meta AI), only a grant is taken: a stale "not yet"
                // must not overwrite the step's own result.
                if granted || !busy { allowed = granted }
            }
            .onChange(of: scenePhase) { _, phase in
                if phase == .background {
                    glasses.stop()
                } else if phase == .active, glasses.registered {
                    // Coming back without a callback (the app switcher) still picks up a grant; while a step runs
                    // a "not yet" read here is ignored, as above.
                    Task {
                        let granted = await glasses.cameraAllowed()
                        if granted || !busy { allowed = granted }
                        if allowed, photo == nil {
                            try? await glasses.startPreview()
                        }
                    }
                }
            }
            .onDisappear { glasses.stop() }
        }
    }

    private var connectView: some View {
        VStack(spacing: Theme.Space.l) {
            Spacer(minLength: 0)
            Text("Connect your glasses in Meta AI first. The button below opens Meta AI; come back to Persona once they are connected.")
                .font(Theme.Font.body)
                .multilineTextAlignment(.center)
            Button { Task { await act { try await glasses.connect() } } } label: {
                Label("Connect Meta Glasses", systemImage: Theme.Icon.glasses).lineLimit(1)
            }
            .themedButton(prominent: true)
            .disabled(busy)
            errorText
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, Theme.Space.page)
        .themedPage()
    }

    private var permissionView: some View {
        VStack(spacing: Theme.Space.l) {
            Spacer(minLength: 0)
            Text("Allow Persona to use the glasses' camera in Meta AI. This opens Meta AI.")
                .font(Theme.Font.body)
                .multilineTextAlignment(.center)
            Button {
                Task {
                    await act {
                        // A grant read meanwhile (callback or return to the app) stands.
                        let granted = try await glasses.requestCamera()
                        allowed = granted || allowed
                    }
                }
            } label: {
                Label("Allow [Glasses Capture Sheet beea4f]", systemImage: Theme.Icon.glasses).lineLimit(1)
            }
            .themedButton(prominent: true)
            .disabled(busy)
            errorText
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, Theme.Space.page)
        .themedPage()
    }

    private var captureView: some View {
        VStack(spacing: Theme.Space.l) {
            ZStack {
                if let photo {
                    Image(uiImage: photo).resizable().scaledToFit()
                } else if let frame = glasses.preview {
                    Image(uiImage: frame).resizable().scaledToFit()
                } else if glasses.error == nil {
                    ProgressView(String(localized: "Connecting to the glasses")).font(Theme.Font.secondary)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .clipShape(RoundedRectangle(cornerRadius: Theme.Radius.card))
            statusText
            errorText
            if let photo {
                HStack(spacing: Theme.Space.m) {
                    Button {
                        self.photo = nil
                        Task { try? await glasses.startPreview() }
                    } label: {
                        Label("Retake", systemImage: Theme.Icon.retry).lineLimit(1)
                    }
                    .themedButton()
                    Button {
                        pick(photo)
                        dismiss()
                    } label: {
                        Label("Use This Photo", systemImage: Theme.Icon.done).lineLimit(1)
                    }
                    .themedButton(prominent: true)
                }
            } else if glasses.preview == nil, glasses.error != nil {
                Button { Task { await act { try await glasses.startPreview() } } } label: {
                    Label("Retry [Components b8784c]", systemImage: Theme.Icon.retry).lineLimit(1)
                }
                .themedButton(prominent: true)
                .disabled(busy)
            } else {
                Button { Task { await shoot() } } label: {
                    Label("Take Photo [Glasses Capture Sheet d0ccbf]", systemImage: Theme.Icon.camera).lineLimit(1)
                }
                .themedButton(prominent: true)
                .disabled(glasses.preview == nil || glasses.paused || busy)
            }
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.l)
        .themedPage()
        .task { try? await glasses.startPreview() }
    }

    /// One line about the glasses themselves while the preview runs: paused, warm or low on battery.
    @ViewBuilder private var statusText: some View {
        if photo == nil, let status = glassesStatus {
            Text(status).font(Theme.Font.secondary).foregroundStyle(Theme.cautionText)
                .multilineTextAlignment(.center)
        }
    }

    private var glassesStatus: String? {
        if glasses.paused { return String(localized: "Paused. Put the glasses on and unfold them to continue") }
        if glasses.warm { return String(localized: "The glasses are getting warm") }
        if glasses.lowBattery { return String(localized: "The glasses' battery is low") }
        return nil
    }

    @ViewBuilder private var errorText: some View {
        if let message = glasses.error {
            Text(message).font(Theme.Font.secondary).foregroundStyle(Theme.danger)
                .multilineTextAlignment(.center)
        }
    }

    /// Runs one step that may throw; the sheet shows `MetaGlasses.error`, so a failure needs no alert here.
    private func act(_ step: () async throws -> Void) async {
        busy = true
        defer { busy = false }
        try? await step()
    }

    private func shoot() async {
        busy = true
        defer { busy = false }
        if let image = try? await glasses.capture() {
            photo = image
            glasses.stop()
        }
    }
}

/// What the camera permission is re-read on: registration, and each Meta AI callback handled.
private nonisolated struct PermissionCheck: Equatable {
    let registered: Bool
    let callbacks: Int
}
#endif
