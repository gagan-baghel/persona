import Foundation
import Observation
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// When the expired prompt cache line over an Agent's composer (#18249, `PromptCacheNote`) shows, hosted in a real
/// window: never before the cache's expiry, by itself at the expiry while the chat stays open, and hidden again at once
/// when a newer reply moves the expiry later. `PromptCacheTests` covers `PromptCacheText.expired`; this covers the view,
/// which once showed the line right after a reply: a `TimelineView(.explicit([expiry]))` hands its content the
/// expiry itself as the first date, so a comparison against the timeline's date was already true.
@MainActor struct PromptCacheNoteTests {
    @MainActor @Observable final class Probe {
        var cache: PromptCache
        /// The note's laid-out height; nil until it has been laid out once.
        var height: CGFloat?
        init(_ cache: PromptCache) { self.cache = cache }
        var shown: Bool { (height ?? 0) > 1 }
    }

    private struct Host: View {
        let probe: Probe
        let key: SessionKey
        var body: some View {
            VStack(spacing: 0) {
                PromptCacheNote(key: key, cache: probe.cache, modelID: nil, compact: nil, opened: { _ in },
                                catalog: { _ in [:] })
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { probe.height = $0 }
                Spacer(minLength: 0)
            }
        }
    }

    private static let iso = Date.ISO8601FormatStyle(includingFractionalSeconds: true)

    private static func cache(expiring at: Date) -> PromptCache {
        PromptCache(expiresAt: at.formatted(iso), ttl: .oneHour, rewriteTokens: 320_000)
    }

    /// Hosts the note for `probe` in a window and runs `body` while it is on screen.
    private func hosting(_ probe: Probe, _ body: () async throws -> Void) async throws {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 300)
        // A key no other test uses, so no dismissal remembered on this simulator hides the note.
        let key = SessionKey(machineID: "macbook", sessionID: "prompt-cache-\(UUID().uuidString)")
        window.rootViewController = UIHostingController(rootView: Host(probe: probe, key: key).environment(AppModel()))
        window.isHidden = false
        window.layoutIfNeeded()
        try await body()
    }

    /// Polls every 50 ms until `condition` holds or `limit` passes; the time it first held, or nil.
    private func firstTime(within limit: Duration, _ condition: () -> Bool) async -> Date? {
        let clock = ContinuousClock()
        let end = clock.now + limit
        while clock.now < end {
            if condition() { return .now }
            try? await Task.sleep(for: .milliseconds(50))
        }
        return condition() ? .now : nil
    }

    @Test func anExpiredCacheShowsTheNote() async throws {
        let probe = Probe(Self.cache(expiring: .now.addingTimeInterval(-60)))
        try await hosting(probe) {
            let shown = await firstTime(within: .seconds(5)) { probe.shown }
            #expect(shown != nil, "never shown, height \(String(describing: probe.height))")
        }
    }

    @Test func nothingShowsBeforeTheExpiry() async throws {
        let probe = Probe(Self.cache(expiring: .now.addingTimeInterval(3600)))
        try await hosting(probe) {
            let laidOut = await firstTime(within: .seconds(5)) { probe.height != nil }
            #expect(laidOut != nil, "the note was never laid out")
            // Long enough for the price to be settled and the first frames drawn.
            let early = await firstTime(within: .seconds(2)) { probe.shown }
            #expect(early == nil, "shown an hour before its expiry, height \(String(describing: probe.height))")
        }
    }

    @Test func itShowsByItselfAtTheExpiry() async throws {
        let at = Date.now.addingTimeInterval(3)
        let probe = Probe(Self.cache(expiring: at))
        try await hosting(probe) {
            let shown = await firstTime(within: .seconds(10)) { probe.shown }
            let when = try #require(shown, "never shown, though the chat stayed open past the expiry")
            #expect(when >= at.addingTimeInterval(-0.1), "shown \(at.timeIntervalSince(when)) s before the expiry")
        }
    }

    @Test func aNewerReplyHidesItUntilTheNewExpiry() async throws {
        let probe = Probe(Self.cache(expiring: .now.addingTimeInterval(-60)))
        try await hosting(probe) {
            let first = await firstTime(within: .seconds(5)) { probe.shown }
            #expect(first != nil, "the expired note never showed")
            let at = Date.now.addingTimeInterval(3)
            probe.cache = Self.cache(expiring: at)
            let hidden = await firstTime(within: .seconds(1)) { !probe.shown }
            #expect(hidden != nil, "still shown after a reply moved the expiry later")
            let shown = await firstTime(within: .seconds(10)) { probe.shown }
            let when = try #require(shown, "never shown again past the new expiry")
            #expect(when >= at.addingTimeInterval(-0.1), "shown again \(at.timeIntervalSince(when)) s before the new expiry")
        }
    }
}
