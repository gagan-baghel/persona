import Foundation

nonisolated enum HubPath {
    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    static func segment(_ id: String) -> String {
        // Go's mux cleans literal dot segments before matching the route.
        if id == "." { return "%2E" }
        if id == ".." { return "%2E%2E" }
        return id.addingPercentEncoding(withAllowedCharacters: unreserved)!
    }
}
