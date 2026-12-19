import Foundation
import PersonaWire

/// Binds the prompt library and its private layout to one active assistant on the paired Hub.
@MainActor
public final class SavedPromptLayout {
    public let placements = UIPlacementReader(scope: .mac, region: SavedPromptPlacement.region)
    public private(set) var manager: UIPlacementManagerID?
    public private(set) var prompts: [SavedPrompt] = []
    public private(set) var generation = 0
    public var onChange: (() -> Void)?
    private var libraryRead: Task<Void, Never>?
    private var client: HubClient?
    private var hubScope: String?

    public init() {
        placements.onProjectionChanged = { [weak self] in self?.onChange?() }
        placements.onEditorChanged = { [weak self] in self?.onChange?() }
    }

    public func follow(_ manager: UIPlacementManagerID?, hello: UIPlacementHello, client: HubClient, reconnect: Bool = false) {
        let scope = hello.owner?.hubScope
        let changed = self.manager != manager || self.client !== client || hubScope != scope
        guard changed || reconnect else { return }
        if changed { reset() }
        self.manager = manager
        self.client = client
        hubScope = scope
        guard let manager else {
            if scope == nil { placements.hello(hello) { throw CancellationError() } }
            return
        }
        placements.hello(hello, privateManager: manager, write: { try await client.placements($0, privateManager: manager) }) {
            try await client.placements(privateManager: manager)
        }
        readLibrary()
    }

    public func reset() {
        libraryRead?.cancel()
        libraryRead = nil
        generation += 1
        manager = nil
        client = nil
        hubScope = nil
        prompts = []
        placements.reset()
        onChange?()
    }

    public func libraryChanged(manager source: String?) {
        guard let manager, manager.rawValue == (source ?? "assistant") else { return }
        placements.recommendationChanged()
        readLibrary()
    }

    public func retry() {
        placements.retry()
        readLibrary()
    }

    private func readLibrary() {
        guard let client, let manager else { return }
        libraryRead?.cancel()
        let generation = self.generation
        libraryRead = Task { [weak self] in
            guard let library = try? await client.savedPrompts(for: manager), !Task.isCancelled,
                  let self, self.generation == generation, self.manager == manager else { return }
            self.prompts = library
            self.onChange?()
        }
    }

    public func draftText(_ id: String, generation: Int, pinned: Bool) -> String? {
        guard generation == self.generation else { return nil }
        let visibility = SavedPromptPlacement.visibility(id, in: placements.projection)
        guard pinned ? visibility == .pinned : visibility != .hidden else { return nil }
        return prompts.first { $0.id == id }?.text
    }

    public func edit(_ id: String, choice: String, generation: Int) async {
        guard generation == self.generation, prompts.contains(where: { $0.id == id }) else { return }
        let entry = SavedPromptPlacement.entry(id)
        if choice == "restore" {
            await placements.edit(.restoreDefault, entry: entry)
        } else {
            await placements.edit(.setVisibility(UIPlacementVisibility(rawValue: choice)), entry: entry)
        }
    }
}
