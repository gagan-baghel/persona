import XCTest
@testable import PersonaMacKit

final class SessionWatchTests: XCTestCase {
    private func object(_ frame: String) -> NSDictionary? {
        try? JSONSerialization.jsonObject(with: Data(frame.utf8)) as? NSDictionary
    }

    func testFramesAreTheHubsSubscribeAndUnsubscribe() {
        let key = SessionWatch.Key(machineID: "laptop", sessionID: "s-1")
        XCTAssertEqual(SessionWatch.frame("subscribe", key),
                       #"{"fold_work":true,"lazy_images":true,"machine_id":"laptop","session_id":"s-1","type":"subscribe"}"#)
        XCTAssertEqual(SessionWatch.frame("unsubscribe", key), #"{"machine_id":"laptop","session_id":"s-1","type":"unsubscribe"}"#)
    }

    func testSwitchingUnsubscribesTheOldSessionFirstAndRepeatsNothing() {
        var watch = SessionWatch()
        let a = SessionWatch.Key(machineID: "laptop", sessionID: "s-1")
        let b = SessionWatch.Key(machineID: "hub", sessionID: "main-1")
        XCTAssertEqual(watch.watch(a).map { object($0)?["type"] as? String }, ["subscribe"])
        XCTAssertEqual(watch.watch(a), [])
        let frames = watch.watch(b)
        XCTAssertEqual(frames, [SessionWatch.frame("unsubscribe", a), SessionWatch.frame("subscribe", b)])
        XCTAssertEqual(watch.current, b)
        XCTAssertEqual(watch.watch(nil), [SessionWatch.frame("unsubscribe", b)])
        XCTAssertNil(watch.current)
        XCTAssertEqual(watch.watch(nil), [])
        XCTAssertEqual(watch.watch(SessionWatch.Key(machineID: "laptop", sessionID: "")), [], "an empty id watches nothing")
    }

    func testANewConnectionSubscribesTheWatchedSessionAgain() {
        var watch = SessionWatch()
        XCTAssertEqual(watch.reconnected(), [])
        let a = SessionWatch.Key(machineID: "laptop", sessionID: "s-1")
        _ = watch.watch(a)
        XCTAssertEqual(watch.reconnected(), [SessionWatch.frame("subscribe", a)])
        watch.reset()
        XCTAssertEqual(watch.reconnected(), [])
    }

    func testTheSocketSendsWhenOpenAndSubscribesAgainOnEveryNewConnection() {
        let client = HubClient(base: URL(string: "https://hub.example.com")!, token: "t", transport: MockTransport([]))
        let socket = HubSocket(client: client, pin: nil)
        var sent: [String] = []
        socket.sendFrame = { sent.append($0) }
        let a = SessionWatch.Key(machineID: "laptop", sessionID: "s-1")
        let b = SessionWatch.Key(machineID: "hub", sessionID: "main-1")

        socket.watch(machineID: "laptop", sessionID: "s-1")
        XCTAssertEqual(sent, [], "nothing is sent before the connection is admitted")
        socket.admitConnection()
        XCTAssertEqual(sent.count, 2, "sends client_hello first, then subscribes")
        XCTAssertEqual(object(sent[0])?["type"] as? String, "client_hello")
        XCTAssertEqual(sent[1], SessionWatch.frame("subscribe", a))
        socket.admitConnection()
        XCTAssertEqual(sent.count, 2, "one connection admits and subscribes once")

        socket.watch(machineID: "hub", sessionID: "main-1")
        XCTAssertEqual(Array(sent.dropFirst(2)), [SessionWatch.frame("unsubscribe", a), SessionWatch.frame("subscribe", b)])

        sent = []
        socket.connectionLost()
        socket.watch(machineID: "hub", sessionID: "main-1")
        XCTAssertEqual(sent, [])
        socket.admitConnection()
        XCTAssertEqual(sent.count, 2)
        XCTAssertEqual(object(sent[0])?["type"] as? String, "client_hello")
        XCTAssertEqual(sent[1], SessionWatch.frame("subscribe", b), "a reconnect sends client_hello and subscribes the watched session again")

        sent = []
        socket.unwatch()
        XCTAssertEqual(sent, [SessionWatch.frame("unsubscribe", b)])
        XCTAssertNil(socket.watched)

        socket.watch(machineID: "laptop", sessionID: "s-1")
        socket.stop()
        XCTAssertNil(socket.watched, "stopping forgets the watch")
    }
}
