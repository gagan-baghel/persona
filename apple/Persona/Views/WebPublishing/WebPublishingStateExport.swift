import Foundation

/// A page's data exported to a file the share sheet can save or send (#26631): the hub's export
/// (`persona.artifact.state.v1`: the page's title, version and values by scope, never a link, cookie or token).
nonisolated enum WebPublishingStateExport {
    /// Downloads the page's data and writes it to a fresh temporary file named for the page.
    static func file(api: APIClient, artifactID: WebPublishing.ArtifactID,
                     scope: WebPublishing.StateScopes = .all) async throws -> URL {
        let data = try await api.exportArtifactState(artifactID, scope: scope)
        return try await write(data, artifactID: artifactID)
    }

    @concurrent static func write(_ data: Data, artifactID: WebPublishing.ArtifactID) async throws -> URL {
        let folder = FileManager.default.temporaryDirectory
            .appending(path: "page-data-export", directoryHint: .isDirectory)
            .appending(path: UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let safeID = artifactID.rawValue.filter { $0.isLetter || $0.isNumber || $0 == "_" || $0 == "-" }
        let file = folder.appending(path: "page-data-\(safeID.isEmpty ? "page" : safeID).json")
        try data.write(to: file, options: .atomic)
        return file
    }
}
