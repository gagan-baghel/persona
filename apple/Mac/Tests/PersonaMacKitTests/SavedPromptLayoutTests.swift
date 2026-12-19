import Foundation
import PersonaWire
import XCTest
@testable import PersonaMacKit

final class SavedPromptLayoutTests: XCTestCase {
    @MainActor func testSwitchCancelsTheOldLibraryAndRejectsItsDraftChoices() async throws {
        let transport = PausedPromptLibrary()
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "test", transport: transport)
        let layout = SavedPromptLayout()
        let hello = UIPlacementHello(features: [UIPlacementHello.feature],
                                     owner: .init(kind: .hubPublic, hubScope: "example", managerId: .init("public-layout")))
        let (landed, didLand) = AsyncStream.makeStream(of: String.self)
        layout.onChange = { [weak layout] in
            if let text = layout?.prompts.first?.text { didLand.yield(text) }
        }

        layout.follow(.init("assistant-a"), hello: hello, client: client)
        var started = transport.started.makeAsyncIterator()
        await started.next()
        let oldGeneration = layout.generation

        layout.follow(.init("assistant-b"), hello: hello, client: client)
        XCTAssertTrue(layout.prompts.isEmpty)
        var answers = landed.makeAsyncIterator()
        let answer = await answers.next()
        XCTAssertEqual(answer, "Draft the outline.")
        XCTAssertNil(layout.draftText("shared", generation: oldGeneration, pinned: false))
        XCTAssertEqual(layout.draftText("shared", generation: layout.generation, pinned: false), "Draft the outline.")

        await transport.finishFirstRead()
        var cancellations = transport.cancellations.makeAsyncIterator()
        let cancelled = await cancellations.next()
        XCTAssertEqual(cancelled, true)
        XCTAssertEqual(layout.prompts.map(\.name), ["Outline"])
    }
}

private actor PausedPromptLibrary: HubTransporting {
    nonisolated let started: AsyncStream<Void>
    nonisolated let cancellations: AsyncStream<Bool>
    private let start: AsyncStream<Void>.Continuation
    private let cancelled: AsyncStream<Bool>.Continuation
    private var firstRead: CheckedContinuation<Void, Never>?

    init() {
        (started, start) = AsyncStream.makeStream(of: Void.self)
        (cancellations, cancelled) = AsyncStream.makeStream(of: Bool.self)
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = try XCTUnwrap(request.url)
        let status: Int
        let body: String
        if url.path == SavedPromptPlacement.libraryPath {
            status = 200
            if request.value(forHTTPHeaderField: "X-Persona-Manager") == "assistant-a" {
                await withCheckedContinuation {
                    firstRead = $0
                    start.yield()
                }
                cancelled.yield(Task.isCancelled)
                body = #"{"prompts":[{"id":"shared","name":"Plan","text":"Plan the route."}]}"#
            } else {
                body = #"{"prompts":[{"id":"shared","name":"Outline","text":"Draft the outline."}]}"#
            }
        } else {
            status = 503
            body = #"{"code":"assistant_offline"}"#
        }
        return (Data(body.utf8), try XCTUnwrap(HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)))
    }

    func finishFirstRead() {
        firstRead?.resume()
        firstRead = nil
    }
}
