import Foundation
import Testing
import PersonaNavigationSchedules

/// navigation's `tabs` (#24479): the pages pinned to a phone's tab bar, one list for every device.
private let inbox = NavigationPageID(rawValue: "inbox")
private let kb = NavigationPageID(rawValue: "kb")
private let routines = NavigationPageID(rawValue: "routines")
private let newer = NavigationPageID(rawValue: "p:future-extension/board")

private func ids(_ raw: String...) -> [NavigationPageID] { raw.map(NavigationPageID.init(rawValue:)) }

@Test func theListKeepsEachPageOnceAndNoMoreThanTheHubDoes() {
    #expect(NavigationTabs([inbox, kb, inbox]).pages == [inbox, kb], "the first time a page comes is where it stays")
    let nine = ids("a", "b", "c", "d", "e", "f", "g", "h", "i")
    #expect(NavigationTabs(nine).pages.count == NavigationTabs.most)
    #expect(NavigationTabs.most == 8)
}

/// A device shows the pages it has, from the front, up to its room, and skips the others without dropping them.
@Test func aDeviceShowsWhatItHasAndKeepsWhatItDoesNot() {
    let tabs = NavigationTabs([newer, inbox, routines, kb])
    let known: Set<NavigationPageID> = [inbox, routines, kb]
    #expect(tabs.shown(room: 2, where: known.contains) == [inbox, routines])
    #expect(tabs.pages == [newer, inbox, routines, kb], "showing changes nothing in the list")
    #expect(tabs.unpinning(inbox).pages == [newer, routines, kb], "a page this device cannot show stays where it was")
}

@Test func pinningAddsAtTheEndOnceAndRefusesWhenTheListIsFull() throws {
    #expect(try #require(NavigationTabs([inbox]).pinning(kb)).pages == [inbox, kb])
    #expect(try #require(NavigationTabs([inbox]).pinning(inbox)).pages == [inbox], "pinned already: the same list")
    let full = NavigationTabs(ids("a", "b", "c", "d", "e", "f", "g", "h"))
    #expect(full.pinning(kb) == nil, "an eighth page is the most: the caller asks which pin to replace")
}

@Test func replacingPutsTheNewPageInTheOldOnesPlaceAndLeavesTheRest() {
    let tabs = NavigationTabs([newer, inbox, routines])
    #expect(tabs.replacing(inbox, with: kb).pages == [newer, kb, routines])
    #expect(tabs.replacing(inbox, with: routines).pages == [newer, routines], "a page pinned already moves, never twice")
    #expect(tabs.replacing(inbox, with: inbox) == tabs)
}

@Test func theListGoesOverTheWireAsAnArrayOfKeys() throws {
    let data = try JSONEncoder().encode(NavigationTabs([inbox, newer]))
    #expect(String(decoding: data, as: UTF8.self) == #"["inbox","p:future-extension\/board"]"#)
    #expect(try JSONDecoder().decode(NavigationTabs.self, from: Data(#"["kb","kb","inbox"]"#.utf8)).pages == [kb, inbox])
}

// MARK: The client

private actor TabsHub {
    /// Each PUT body as the transport would send it.
    private(set) var puts: [Data] = []
    private let answer: String
    private let status: Int

    init(answer: String, status: Int = 200) {
        self.answer = answer
        self.status = status
    }

    func respond(to request: NavigationClient.Request) throws -> NavigationClient.Response {
        #expect(request.path == "/api/v1/navigation")
        #expect(request.body == nil, "a write of the pins never carries the pages")
        if request.method == .put {
            puts.append(try JSONEncoder().encode(#require(request.tabs)))
        }
        return .init(status: status, body: Data(answer.utf8))
    }
}

private func client(_ hub: TabsHub) -> NavigationClient {
    NavigationClient { try await hub.respond(to: $0) }
}

/// Nothing stored and every pin taken off are different answers: only the first lets a device put up its own pins.
@Test func aReadTellsNothingStoredFromNoPins() async throws {
    #expect(try await client(TabsHub(answer: #"{"start":"home"}"#)).readTabs() == .notStored)
    #expect(try await client(TabsHub(answer: #"{"tabs":[]}"#)).readTabs() == .stored(.none))
    #expect(try await client(TabsHub(answer: #"{"tabs":["inbox","future"]}"#)).readTabs()
            == .stored(NavigationTabs(ids("inbox", "future"))), "a page this app does not know is read and kept")
    #expect(try await client(TabsHub(answer: "", status: 404)).readTabs() == .unavailable)
}

@Test func aWriteCarriesOnlyThePinsAndAnswersWhatTheHubKeeps() async throws {
    let hub = TabsHub(answer: #"{"pages":{"order":["inbox"]},"tabs":["kb"]}"#)
    #expect(try await client(hub).writeTabs(NavigationTabs([kb])) == .stored(NavigationTabs([kb])))
    let body = try #require(await hub.puts.first)
    let put = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
    #expect(Set(put.keys) == ["tabs"], "the pages are never written with the pins")
    #expect(put["tabs"] as? [String] == ["kb"])
}

/// A manager from before `tabs` drops the field from what it answers: the pins stay on the device.
@Test func aWriteToAManagerThatDoesNotKeepPinsIsUnavailable() async throws {
    #expect(try await client(TabsHub(answer: #"{"start":"home"}"#)).writeTabs(NavigationTabs([kb])) == .unavailable)
    await #expect(throws: NavigationFailure.httpStatus(400)) {
        try await client(TabsHub(answer: #"{"error":"start, pages or overview is required"}"#, status: 400))
            .writeTabs(NavigationTabs([kb]))
    }
}

@Test func aLiveFrameWithPinsAsksForThemAgain() throws {
    let both = try JSONDecoder().decode(NavigationEvent.self, from: Data(#"{"type":"navigation","tabs":["kb"]}"#.utf8))
    #expect(both.invalidatesTabs && !both.invalidatesPages)
    let pages = try JSONDecoder().decode(NavigationEvent.self, from: Data(#"{"type":"navigation","pages":{}}"#.utf8))
    #expect(!pages.invalidatesTabs && pages.invalidatesPages)
}
