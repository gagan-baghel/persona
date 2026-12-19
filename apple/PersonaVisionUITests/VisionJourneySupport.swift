import Foundation
import XCTest

struct VisionMockHub {
    let base: URL
    let code: String

    init() throws {
        let env = ProcessInfo.processInfo.environment
        let address = try XCTUnwrap(env["PERSONA_MOCK_HUB"], "Missing PERSONA_MOCK_HUB")
        let parts = try XCTUnwrap(URLComponents(string: address))
        XCTAssertEqual(parts.scheme, "http")
        XCTAssertTrue(["127.0.0.1", "localhost", "[::1]"].contains(parts.host ?? ""), "Expected a loopback mock")
        base = try XCTUnwrap(parts.url)
        code = try XCTUnwrap(env["PERSONA_PAIR_CODE"])
        XCTAssertTrue(code.hasPrefix("jp_"), "Expected a synthetic one-time pairing code")
    }

    func pairingLink() throws -> String {
        var link = URLComponents()
        link.scheme = "persona"
        link.host = "pair"
        link.queryItems = [URLQueryItem(name: "url", value: base.absoluteString), URLQueryItem(name: "token", value: code)]
        return try XCTUnwrap(link.url).absoluteString
    }

    /// Pair the cold-launched app with the same loopback Hub used by the test runner.
    @MainActor func launch(appearance: String, arguments: [String] = []) throws -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", try pairingLink(), "-ui.scheme", appearance] + arguments
        app.launch()
        return app
    }
}

extension XCTestCase {
    @MainActor func capture(_ phase: String, _ appearance: String) async throws {
        let port = try XCTUnwrap(ProcessInfo.processInfo.environment["PERSONA_CAPTURE_PORT"].flatMap(Int.init))
        let url = try XCTUnwrap(URL(string: "http://127.0.0.1:\(port)/\(phase)"))
        var request = URLRequest(url: url, timeoutInterval: 130)
        request.httpMethod = "POST"
        let (png, response) = try await URLSession.shared.data(for: request)
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
        XCTAssertTrue(png.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]))
        let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
        attachment.name = "\(appearance)-\(phase)"
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
