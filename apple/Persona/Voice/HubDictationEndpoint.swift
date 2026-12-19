import Foundation

/// Where dictation's socket goes: `GET /api/v1/assistant/dictation` upgraded to a WebSocket through the app's way to the
/// hub (`APIClient.url`, its tunnel when it uses one), with the device's token and the manager the client names, as
/// `VoiceEndpoint` opens the voice extension's socket. The hub takes it from a device that may do everything only.
nonisolated enum HubDictationEndpoint {
    static func url(_ api: APIClient) -> URL {
        let http = api.url(HubDictationWire.path)
        guard var comps = URLComponents(url: http, resolvingAgainstBaseURL: false) else { return http }
        comps.scheme = comps.scheme?.lowercased() == "https" ? "wss" : "ws"
        return comps.url ?? http
    }

    static func request(_ api: APIClient) -> URLRequest {
        var req = URLRequest(url: url(api), timeoutInterval: 10)
        api.authorize(&req)
        for (name, value) in api.routing(HubDictationWire.path, [:]) { req.setValue(value, forHTTPHeaderField: name) }
        return req
    }
}
