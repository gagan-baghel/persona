import AppIntents
import Foundation

/// Dynamic configuration choices carry the hub group in their identity, not just the extension's local id.
nonisolated struct ExtensionWidgetEntity: AppEntity, Hashable, Sendable {
    static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Extension Widget")
    static let defaultQuery = ExtensionWidgetQuery()
    var id: String
    var title: String
    var source: String
    var displayRepresentation: DisplayRepresentation { DisplayRepresentation(title: "\(title)", subtitle: "\(source)") }
}

nonisolated struct ExtensionWidgetQuery: EntityStringQuery {
    func entities(for identifiers: [String]) async throws -> [ExtensionWidgetEntity] {
        // Resolve saved IDs against the full catalog, even after a device or family change.
        await ExtensionSurfaceDirectory.widgets(restoring: identifiers)
    }
    func suggestedEntities() async throws -> [ExtensionWidgetEntity] { await ExtensionSurfaceDirectory.widgets() }
    func entities(matching string: String) async throws -> [ExtensionWidgetEntity] {
        await ExtensionSurfaceDirectory.widgets().filter { $0.title.localizedCaseInsensitiveContains(string) || $0.source.localizedCaseInsensitiveContains(string) }
    }
}

nonisolated enum ExtensionSurfaceDirectory {
    static func refresh(store: ExtensionSurfaceStore = .shared) async {
        await withTaskGroup(of: Void.self) { tasks in
            for (group, state) in store.read().groups {
                tasks.addTask {
                    _ = try? await ExtensionSurfaceClient(credential: state.credential).refreshCatalog(group: group, expected: state, store: store)
                }
            }
        }
    }
    static func widgets(restoring identifiers: [String]? = nil) async -> [ExtensionWidgetEntity] {
        await refresh()
        return widgetChoices(in: ExtensionSurfaceStore.shared.read(), restoring: identifiers)
    }

    /// The gallery and Edit Widget must offer the same choices. Keep the full catalog for other
    /// devices and for watch pages that can open a larger projection than the complication itself.
    static func widgetChoices(in snapshot: ExtensionSurfaceSnapshot,
                              supported: Set<String> = ExtensionSystemWidget.supportedFamilies,
                              restoring identifiers: [String]? = nil) -> [ExtensionWidgetEntity] {
        snapshot.groups.sorted { $0.key < $1.key }.flatMap { group, state in
            state.widgets.compactMap { place -> ExtensionWidgetEntity? in
                let id = ExtensionSurfaceKey(group: group, owner: place.extension, contribution: place.id).id
                guard identifiers?.contains(id) ?? !supported.isDisjoint(with: place.families) else { return nil }
                return ExtensionWidgetEntity(id: id, title: place.title,
                                             source: state.credential.name + " · " + (place.extensionName ?? place.extension))
            }
        }
    }
}
