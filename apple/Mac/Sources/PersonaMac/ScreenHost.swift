import AppKit
import LoomCore
import LoomUI
import PersonaMacLoom

/// One compiled screen in a LoomView, with the host libraries installed and the system appearance followed.
/// The `HostedScreen` keeps the libraries' owner alive as long as the view.
@MainActor
final class HostedScreen {
    let name: String
    let view: LoomView
    private let libraries: HostLibraries

    private init(name: String, view: LoomView, libraries: HostLibraries) {
        self.name = name
        self.view = view
        self.libraries = libraries
    }

    static func theme() -> LoomTheme {
        NSApp.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? .dark : .light
    }

    static func make(_ name: String, controller: AppController, state: [String: Value] = [:]) -> HostedScreen? {
        let libraries = HostLibraries(controller: controller)
        let libs = libraries.make()
        do {
            let document = try controller.profile.compile(name, libraries: libs)
            let view = LoomView(document: document, theme: theme(), environment: DefaultEnvironment(strings: controller.strings),
                                initialState: state, trust: .app)
            view.install(libraries: libs)
            return HostedScreen(name: name, view: view, libraries: libraries)
        } catch {
            NSLog("Persona: screen %@ failed to compile: %@", name, String(describing: error))
            return nil
        }
    }

    static func params(_ dict: [String: String]) -> Value {
        .record(dict.mapValues { Value.string($0) })
    }

    func appear() { _ = view.handle("appear") }

    func uses(_ libraries: HostLibraries) -> Bool { self.libraries === libraries }

    func deliver(type: String, event: Value) { _ = view.handle("hubEvent", [.string(type), event]) }

    func set(_ name: String, _ value: Value) {
        view.runtime.set(name, value)
        view.updateNow()
    }

    func followAppearance() { view.replaceTheme(Self.theme()) }
}
