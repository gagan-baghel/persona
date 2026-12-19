import Foundation
import PersonaWire
import Testing

@MainActor struct UIPlacementReaderTests {
    @Test func presentationRequiresBothFeatures() throws {
        let base = "ui_placements_v1"
        let view = "ui_placements_entry_presentation_v1"
        for features in [[], [base], [view], [view, base]] {
            let data = try JSON.encoder.encode(["features": features])
            let hello = try JSON.decoder.decode(UIPlacementHello.self, from: data)
            #expect(hello.publicView == (features.count == 2 ? view : nil))
        }
    }

    @Test func legacyHelloAndOfflineOwnerUseNativeFallbackWithoutFetching() async throws {
        let reader = makeReader()
        let legacy = try JSON.decoder.decode(UIPlacementHello.self, from: Data(#"{"type":"hello","features":[]}"#.utf8))
        let fixture = try wireFixture()
        var reads = 0
        let read: UIPlacementReader.Read = { reads += 1; return Data() }

        #expect(reader.hello(legacy, read: read) == nil)
        #expect(reader.hello(UIPlacementHello(features: [], owner: fixture.input.layout.owner), read: read) == nil)
        #expect(reads == 0)
        #expect(reader.projection == nil)

        // The fixed owner's first opted-in notification can arrive after its connection recovers.
        await reader.invalidate(fixture.expected.invalidation)?.value
        #expect(reads == 1)
        #expect(reader.projection == nil) // a malformed answer uses the native fallback

        let cold = makeReader()
        await cold.hello(try authenticatedHello(fixture.input.layout.owner)) { throw ReadError.status(503) }?.value
        #expect(cold.projection == nil)
    }

    @Test func rereadsOnlyThePublicOwnerAndKeepsItsLastGoodAnswerOnFailures() async throws {
        let reader = makeReader()
        let fixture = try wireFixture()
        let layout = fixture.input.layout
        let change = fixture.expected.invalidation
        let probe = ReadProbe(try answer(layout, fixture.input.recommendation))
        let read: UIPlacementReader.Read = { try probe.read() }
        let hello = try authenticatedHello(layout.owner)
        #expect(hello.canRead)
        let firstRead = reader.hello(hello, read: read)
        #expect(reader.projection == nil)
        await firstRead?.value
        let initial = try #require(reader.projection)

        var other = change
        other.owner.kind = .assistantPrivate
        #expect(reader.invalidate(other) == nil)
        other.owner = change.owner
        other.owner.managerId = UIPlacementManagerID("another-assistant")
        #expect(reader.invalidate(other) == nil)
        other.owner = change.owner
        other.owner.hubScope = "another-hub"
        #expect(reader.invalidate(other) == nil)
        #expect(probe.count == 1)

        probe.result = .success(try answer(fixture.expected.receipt.layout, fixture.input.recommendation))
        await reader.invalidate(change)?.value
        #expect(probe.count == 2)
        #expect(reader.projection != initial)
        #expect(reader.invalidate(change) == nil)
        let kept = reader.projection
        for failure in [ReadError.status(503), .unreachable] {
            probe.result = .failure(failure)
            await reader.hello(hello, read: read)?.value
            #expect(reader.projection == kept)
        }
        let offline = UIPlacementHello(features: [], owner: layout.owner)
        #expect(reader.hello(offline, read: read) == nil)
        #expect(reader.projection == kept)
        #expect(probe.count == 4)
    }

    @Test func delayedAndMismatchedResponsesCannotCrossHubOrOwner() async throws {
        let reader = makeReader()
        let fixture = try wireFixture()
        let old = fixture.input.layout
        let oldData = try answer(old, fixture.input.recommendation)
        let initial = UIPlacementHello(features: [UIPlacementHello.feature], owner: old.owner)
        let (starts, started) = AsyncStream.makeStream(of: Void.self)
        var continuation: CheckedContinuation<Data, Never>?
        let pending = reader.hello(initial) {
            await withCheckedContinuation {
                continuation = $0
                started.yield()
            }
        }
        var iterator = starts.makeAsyncIterator()
        await iterator.next()

        var new = old
        new.owner.hubScope = "another-hub"
        new.revision = UIPlacementRevision("another-revision")
        new.baseline = []
        let otherHub = UIPlacementHello(features: [UIPlacementHello.feature], owner: new.owner)
        let otherData = try answer(new, fixture.input.recommendation)
        await reader.hello(otherHub) { otherData }?.value
        let kept = try #require(reader.projection)
        continuation?.resume(returning: oldData)
        await pending?.value
        #expect(reader.projection == kept)

        // A different fixed carrier on the same Hub gets no cached answer from the preceding carrier.
        new.owner.managerId = UIPlacementManagerID("another-owner")
        let otherOwner = UIPlacementHello(features: [UIPlacementHello.feature], owner: new.owner)
        await reader.hello(otherOwner) { otherData }?.value
        #expect(reader.projection == nil)
        reader.reset()
        #expect(reader.invalidate(fixture.expected.invalidation) == nil)
    }

    private func makeReader() -> UIPlacementReader {
        UIPlacementReader(scope: .iPhone, region: UIPlacementRegion(
            id: UIPlacementRegionID("core/conversation.header"),
            entries: [UIPlacementID("core/conversation.tasks"), UIPlacementID("core/conversation.find")]
        ))
    }

    private func authenticatedHello(_ owner: UIPlacementOwnerRef) throws -> UIPlacementHello {
        try JSON.decoder.decode(UIPlacementHello.self, from: JSON.encoder.encode(HelloFields(owner: owner)))
    }

    private func answer(_ layout: UIPlacementLayout, _ recommendation: UIPlacementRecommendation) throws -> Data {
        try JSON.encoder.encode(Fixture.Input(layout: layout, recommendation: recommendation))
    }

    private func wireFixture() throws -> Fixture {
        try #require(placementFixtures("wire", as: Fixture.self).first)
    }

    private enum ReadError: Error { case status(Int), unreachable }

    @MainActor private final class ReadProbe {
        var count = 0
        var result: Result<Data, ReadError>

        init(_ data: Data) { result = .success(data) }

        func read() throws -> Data {
            count += 1
            return try result.get()
        }
    }

    private struct HelloFields: Encodable {
        let features = [UIPlacementHello.feature]
        let owner: UIPlacementOwnerRef
        enum CodingKeys: String, CodingKey { case features; case owner = "ui_placements_owner" }
    }

    private struct Fixture: Decodable {
        let input: Input
        let expected: Expected
        struct Input: Codable {
            let layout: UIPlacementLayout
            let recommendation: UIPlacementRecommendation
        }
        struct Expected: Decodable {
            let receipt: UIPlacementReceipt
            let invalidation: UIPlacementInvalidation
        }
    }
}
