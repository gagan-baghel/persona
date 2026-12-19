import XCTest
@testable import PersonaMacKit

final class PairLinkTests: XCTestCase {
    let fp = "q83vEjRWeJq83vEjRWeJq83vEjRWeJq83vEjRWeJq80"

    func testParsesAFullLink() throws {
        let raw = "  persona://pair?url=http%3A%2F%2F192.0.2.10%3A18662&token=jp_abc&hub=h1&fp=\(fp)&tls=18663&alt=https%3A%2F%2Fhub.example.com&alt=http%3A%2F%2Fplain.example.com&via=https%3A%2F%2Frelay.example.com\n"
        let link = try PairLink.parse(raw).get()
        XCTAssertEqual(link.url.absoluteString, "http://192.0.2.10:18662")
        XCTAssertEqual(link.token, "jp_abc")
        XCTAssertEqual(link.hubID, "h1")
        XCTAssertEqual(link.pin?.base64URL, fp)
        XCTAssertEqual(link.tlsPort, 18663)
        XCTAssertEqual(link.alternatives.map(\.absoluteString), ["https://hub.example.com"], "plain-HTTP alternatives are dropped")
        XCTAssertEqual(link.via.count, 1)
    }

    func testPinnedCandidatesAreHTTPSOnly() throws {
        let link = try PairLink.parse("persona://pair?url=http%3A%2F%2F192.0.2.10%3A18662&token=jp_a&fp=\(fp)&tls=18663&alt=https%3A%2F%2Fhub.example.com").get()
        XCTAssertEqual(link.candidates.map(\.absoluteString), ["https://hub.example.com", "https://192.0.2.10:18663"])
        XCTAssertTrue(link.candidates.allSatisfy { $0.scheme == "https" })
    }

    func testUnpinnedLinkTriesOnlyItsURL() throws {
        let link = try PairLink.parse("persona://pair?url=http%3A%2F%2F192.0.2.10%3A18662&token=jp_a").get()
        XCTAssertEqual(link.candidates.map(\.absoluteString), ["http://192.0.2.10:18662"])
    }

    func testRejectsBrokenLinks() {
        XCTAssertEqual(failure("https://example.com/pair?token=x"), .notAPairLink)
        XCTAssertEqual(failure("persona://pair?token=jp_a"), .missingURL)
        XCTAssertEqual(failure("persona://pair?url=http%3A%2F%2Fh&"), .missingToken)
        XCTAssertEqual(failure("persona://pair?url=ftp%3A%2F%2Fh&token=jp_a"), .badURL)
        XCTAssertEqual(failure("persona://pair?url=http%3A%2F%2Fh&token=jp_a&fp=short"), .badPin)
        XCTAssertEqual(PairLink.Failure.badPin.code, "bad_pin")
    }

    private func failure(_ raw: String) -> PairLink.Failure? {
        if case let .failure(f) = PairLink.parse(raw) { return f }
        return nil
    }
}

final class HubPinTests: XCTestCase {
    func testP256PinIsTheSPKIDigest() throws {
        let point = Data([0x04] + [UInt8](repeating: 7, count: 64))
        let pin = try XCTUnwrap(HubPin.p256(rawPublicKey: point))
        XCTAssertEqual(pin.digest.count, 32)
        XCTAssertEqual(HubPin(base64URL: pin.base64URL), pin)
        XCTAssertNil(HubPin.p256(rawPublicKey: Data([0x04, 1, 2])))
        XCTAssertNil(HubPin(base64URL: "AAAA"))
    }
}
