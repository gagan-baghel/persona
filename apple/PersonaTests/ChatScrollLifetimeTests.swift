import SwiftUI
import Testing
import UIKit
@testable import Persona

@MainActor @Suite(.serialized) struct ChatScrollLifetimeTests {
    @Test func olderFinderCannotDetachTheCurrentList() {
        let pin = ChatPin()
        let old = UIView(), new = UIView(), list = UIScrollView()
        pin.attach(list, owner: ObjectIdentifier(old))
        pin.attach(list, owner: ObjectIdentifier(new))
        pin.detach(owner: ObjectIdentifier(old))
        #expect(pin.list === list)
        pin.detach(owner: ObjectIdentifier(new))
        #expect(pin.list == nil)
    }

    @Test func onlyTheLastJumpCanWriteOnArrival() async throws {
        let run = ChatJumpRun(), list = UIScrollView(frame: CGRect(x: 0, y: 0, width: 320, height: 600))
        list.contentSize = CGSize(width: 320, height: 3200)
        list.contentOffset.y = 1200
        var obsoleteWrites = 0, arrivals = 0
        run.start(list) {
            obsoleteWrites += 1
            list.contentOffset.y = 0
        }
        try #require(run.running)
        let first = run.generation
        run.start(list, to: .offset(350)) { arrivals += 1 }
        #expect(run.generation != first)
        try await Task.sleep(for: .seconds(1))
        #expect(obsoleteWrites == 0)
        #expect(arrivals == 1)
        #expect(list.contentOffset.y == 350)

        run.start(list) {
            obsoleteWrites += 1
            list.contentOffset.y = 0
        }
        run.cancel()
        list.contentOffset.y = 420 // The reader's new position.
        try await Task.sleep(for: .milliseconds(400))
        #expect(obsoleteWrites == 0)
        #expect(list.contentOffset.y == 420)
    }

    #if DEBUG
    private final class WeakPin {
        weak var value: ChatPin?
        init(_ pin: ChatPin) { value = pin }
    }

    @MainActor private final class Conversation {
        let window: UIWindow
        let host = UIHostingController(rootView: AnyView(EmptyView()))
        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: UUID().uuidString))
        let key = SessionKey(machineID: "box", sessionID: "scroll-lifetime")
        init() throws {
            let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
            window = UIWindow(windowScene: scene)
            window.rootViewController = host
            window.makeKeyAndVisible()
        }

        func present(active: Bool = true) {
            host.rootView = AnyView(NavigationStack { ChatView(key: key) }
                .environment(model).environment(\.tabIsActive, active).environment(\.scenePhase, .active))
            window.layoutIfNeeded()
        }

        func pin() throws -> ChatPin {
            func probe(in view: UIView) -> ChatPin.Finder.Probe? {
                if let probe = view as? ChatPin.Finder.Probe { return probe }
                for child in view.subviews {
                    if let found = probe(in: child) { return found }
                }
                return nil
            }
            return try #require(probe(in: window)?.pin)
        }

        func openAndClose() async throws -> WeakPin {
            present()
            try await Task.sleep(for: .milliseconds(150))
            let pin = try pin()
            let id = ObjectIdentifier(pin)
            try #require(PagePerf.touchers[id] != nil)
            host.rootView = AnyView(EmptyView())
            window.layoutIfNeeded()
            try await Task.sleep(for: .milliseconds(150))
            #expect(PagePerf.touchers[id] == nil)
            #expect(pin.landed == nil && pin.toggled == nil && pin.letGo == nil && pin.onRising == nil)
            return WeakPin(pin)
        }
    }

    @Test func completedDragAndRetainedTabRejectEarlierLandings() async throws {
        let conversation = try Conversation()
        defer { conversation.window.isHidden = true }
        conversation.present()
        try await Task.sleep(for: .milliseconds(200))
        let pin = try conversation.pin()
        let id = ObjectIdentifier(pin)
        let list = try #require(pin.list)
        let touch = try #require(PagePerf.touchers[id])
        var writes: [String] = []
        pin.jumps.land {
            writes.append("first landing")
            try await Task.sleep(for: .milliseconds(300))
            writes.append("obsolete retry")
        }
        try await Task.sleep(for: .milliseconds(50))
        touch(list, true)
        touch(list, false)
        try await Task.sleep(for: .milliseconds(320))
        #expect(writes == ["first landing"])

        pin.jumps.land {
            try await Task.sleep(for: .milliseconds(300))
            writes.append("previous visit")
        }
        conversation.present(active: false)
        try await Task.sleep(for: .milliseconds(50))
        #expect(PagePerf.touchers[id] == nil)
        conversation.present()
        try await Task.sleep(for: .milliseconds(350))
        #expect(try conversation.pin() === pin)
        #expect(PagePerf.touchers[id] != nil)
        #expect(writes == ["first landing"])
        pin.jumps.land { writes.append("current visit") }
        try await Task.sleep(for: .milliseconds(50))
        #expect(writes.last == "current visit")
    }

    private func footprint() throws -> Int64 {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout.size(ofValue: info) / MemoryLayout<integer_t>.stride)
        let result = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
            }
        }
        try #require(result == KERN_SUCCESS && info.phys_footprint > 0)
        return Int64(info.phys_footprint)
    }

    @Test func tenConversationVisitsReleaseEveryPinWithinTheMemoryBudget() async throws {
        let conversation = try Conversation()
        defer { conversation.window.isHidden = true }
        // Warm the same view and its SwiftUI metadata before measuring the ten visits.
        let warmup = try await conversation.openAndClose()
        try await Task.sleep(for: .seconds(1))
        #expect(warmup.value == nil)
        let before = try footprint()
        var pins: [WeakPin] = []
        for _ in 0..<10 { pins.append(try await conversation.openAndClose()) }
        try await Task.sleep(for: .seconds(1))
        let after = try footprint(), retained = pins.filter { $0.value != nil }.count
        print("ChatPin visits=10 retained=\(retained) footprintBefore=\(before) footprintAfter=\(after) deltaBytes=\(after - before)")
        #expect(retained == 0)
        #expect(abs(after - before) <= 5_000_000)
    }
    #endif
}
