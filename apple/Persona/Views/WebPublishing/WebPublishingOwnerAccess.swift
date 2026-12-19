import Foundation

/// Opening a live page as its owner (#26631, docs/server/web-publishing.md "Owner sign-in"): the app asks the hub for a
/// one-time claim link and opens that, so the page recognizes the owner; sharing and copying keep using the public link.
@MainActor
enum WebPublishingOwnerAccess {
    enum Failure: Error, Equatable {
        /// Not connected, or web publishing is off.
        case unavailable
        /// The hub answered links that are not on its publishing origin.
        case unsafeOrigin
        case message(String)
    }

    /// A fresh owner session for the page: by its ID, or for the path its own sign-in asked to come back to
    /// (`/s/<token>/…`), both links checked against the publishing origin.
    static func launch(api: APIClient?, config: WebPublishing.Config?, appURL: URL?, artifactID: WebPublishing.ArtifactID,
                       returnTo: String? = nil) async -> Result<WebPublishing.OwnerLaunch, Failure> {
        guard let api, let config, config.enabled, let appURL else { return .failure(.unavailable) }
        do {
            let session: WebPublishing.OwnerSession
            if let returnTo {
                session = try await api.mintOwnerSession(returnTo: returnTo)
            } else {
                session = try await api.mintOwnerSession(artifactID)
            }
            guard let launch = session.validatedLaunch(config: config, appURL: appURL) else {
                return .failure(.unsafeOrigin)
            }
            return .success(launch)
        } catch let error as APIError where error.status == 404 && returnTo != nil {
            // The path named another page or one that went offline: sign in to this page's home instead.
            return await launch(api: api, config: config, appURL: appURL, artifactID: artifactID)
        } catch {
            return .failure(.message(error.localizedDescription))
        }
    }

    /// The sign-in a live page view uses for itself and for Safari.
    static func signIn(api: @escaping @MainActor () -> APIClient?, config: @escaping @MainActor () -> WebPublishing.Config?,
                       appURL: @escaping @MainActor () -> URL?, artifactID: WebPublishing.ArtifactID) -> WebPublishingOwnerSignIn {
        { returnTo in
            try? await launch(api: api(), config: config(), appURL: appURL(), artifactID: artifactID, returnTo: returnTo).get()
        }
    }
}
