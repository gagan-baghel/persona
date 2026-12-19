import Darwin
import Foundation
import os
import SwiftUI
import Testing
import WidgetKit
@testable import Persona

/// Stack-address probe (not inlined), matching `HubRedirectsObserverTests` (#12624).
@inline(never) private func lockStackAddress() -> UInt {
    var mark = 0
    return withUnsafeMutablePointer(to: &mark) { UInt(bitPattern: $0) }
}

private func watchIntakeLockIsFree(_ root: URL) -> Bool {
    let descriptor = Darwin.open(root.appendingPathComponent("store.lock").path, O_RDWR)
    guard descriptor >= 0 else { return errno == ENOENT }
    defer { close(descriptor) }
    guard flock(descriptor, LOCK_EX | LOCK_NB) == 0 else { return false }
    flock(descriptor, LOCK_UN)
    return true
}

@MainActor
struct ExtensionSurfaceLockTests {
    @Test func readingExtensionSurfaceLockLeaseProviderDoesNotGrowStack() throws {
        let previous = ExtensionSurfaceLockLease.provider
        defer { ExtensionSurfaceLockLease.provider = previous }

        let used = OSAllocatedUnfairLock<UInt?>(initialState: nil)
        let top = lockStackAddress()
        ExtensionSurfaceLockLease.provider = {
            let here = lockStackAddress()
            used.withLock { $0 = top > here ? top - here : 0 }
            return nil
        }

        _ = ExtensionSurfaceLockLease.provider?()
        let baseline = try #require(used.withLock { $0 })
        used.withLock { $0 = nil }

        for _ in 0..<2000 { _ = ExtensionSurfaceLockLease.provider }

        _ = ExtensionSurfaceLockLease.provider?()
        let after = try #require(used.withLock { $0 })
        let growth = after > baseline ? after - baseline : 0
        #expect(growth < 1024, "ExtensionSurfaceLockLease.provider grew call stack by \(growth) bytes after 2000 reads")
    }

    @Test func vncPiPRestoreFinishAndPendingDoNotGrowStack() throws {
        let restore = VNCPiPRestore()
        let used = OSAllocatedUnfairLock<UInt?>(initialState: nil)
        let top = lockStackAddress()

        restore.arm(after: .seconds(60)) { @Sendable _ in
            let here = lockStackAddress()
            used.withLock { $0 = top > here ? top - here : 0 }
        }
        restore.finish()
        let baseline = try #require(used.withLock { $0 })
        used.withLock { $0 = nil }

        for _ in 0..<2000 { _ = restore.pending }

        restore.arm(after: .seconds(60)) { @Sendable _ in
            let here = lockStackAddress()
            used.withLock { $0 = top > here ? top - here : 0 }
        }
        restore.finish()
        let after = try #require(used.withLock { $0 })
        let growth = after > baseline ? after - baseline : 0
        #expect(growth < 1024, "VNCPiPRestore grew call stack by \(growth) bytes after 2000 pending reads")
    }

    @Test func watchIntakeStoreHoldsLockOnlyInsideLeaseAndRefusesWhenDenied() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }

        let events = OSAllocatedUnfairLock<[String]>(initialState: [])
        let store = WatchIntakeStore(root: root, lease: {
            events.withLock { $0.append(watchIntakeLockIsFree(root) ? "begin,unlocked" : "begin,LOCKED") }
            return { events.withLock { $0.append(watchIntakeLockIsFree(root) ? "end,unlocked" : "end,LOCKED") } }
        })

        try store.withIntakeFile { _ in
            events.withLock { $0.append(watchIntakeLockIsFree(root) ? "tx,UNLOCKED" : "tx,locked") }
        }
        #expect(events.withLock { $0 } == ["begin,unlocked", "tx,locked", "end,unlocked"])

        let snapshotURL = root.appendingPathComponent("snapshot.json")
        let before = try Data(contentsOf: snapshotURL)
        let denied = WatchIntakeStore(root: root, lease: { nil })
        #expect(throws: CancellationError.self) {
            try denied.withIntakeFile { values in
                values["unexpected"] = WatchIntakeRecord(generation: UUID(), requestedAt: .now)
            }
        }
        #expect(try Data(contentsOf: snapshotURL) == before)
        #expect(watchIntakeLockIsFree(root))
    }

    @Test func homeDayTimelineRendersInvertedEventTimesWithoutTrapping() throws {
        let now = Date(timeIntervalSince1970: 1_767_348_000) // 2026-01-02 10:00 UTC
        let inverted = HomeSnapshot.Event(
            title: "Inverted Event",
            start: now.addingTimeInterval(7200).timeIntervalSince1970,
            end: now.addingTimeInterval(600).timeIntervalSince1970,
            allDay: false
        )
        let normal = HomeSnapshot.Event(
            title: "Normal Event",
            start: now.addingTimeInterval(3600).timeIntervalSince1970,
            end: now.addingTimeInterval(9000).timeIntervalSince1970,
            allDay: false
        )
        var snapshot = HomeSnapshot(paired: true)
        snapshot.today = HomeSnapshot.Today(events: [inverted, normal], source: .calendar)

        let view = HomeWidgetView(
            kind: .today,
            entry: HomeEntry(date: now, snapshot: snapshot),
            size: .systemLarge
        )
        .frame(width: 340, height: 340)

        let renderer = ImageRenderer(content: view)
        renderer.scale = 1
        let image = try #require(renderer.uiImage)
        #expect(image.size.width > 0)
        #expect(image.size.height > 0)
    }
}
