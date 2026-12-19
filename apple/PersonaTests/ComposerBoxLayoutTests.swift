#if os(iOS)
import BeautifulUI
import Foundation
import Observation
import os
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// Tests for `ComposerBoxLayout` geometry cache reuse, zero width/height oscillation across composer states,
/// `BoundedComposerContainer` unreserved-width parity, and slash/mention nonmodal menu hosting & Escape (#32104).
@MainActor @Suite(.serialized) struct ComposerBoxLayoutTests {
    private let standardTypography = BoundedComposerTypography(
        dynamicTypeSize: .large,
        legibilityWeight: nil,
        fontDesign: .default,
        displayScale: 3
    )

    // MARK: - ComposerBoxLayout Cache Contract

    @Test func cacheReusesOnlyEquivalentConstraintsAndRejectsMismatches() {
        let config = ComposerBoxLayout.Configuration(
            open: true, spacing: 4, rowGap: 16, rowLeading: 8, rowTrailing: 8, rowBottom: 8
        )
        let signature = ComposerBoxLayout.SubviewSignature(count: 3, priorities: [0, 0, 0])
        let size = CGSize(width: 340, height: 108)
        let frames = [
            CGRect(x: 0, y: 0, width: 340, height: 56),
            CGRect(x: 8, y: 56, width: 44, height: 44),
            CGRect(x: 248, y: 56, width: 84, height: 44),
        ]

        var cache = ComposerBoxLayout.Cache()
        cache.record(.init(
            configuration: config,
            subviews: signature,
            proposal: ProposedViewSize(width: 340, height: nil),
            size: size,
            frames: frames
        ))

        // Exact equivalent constraints hit cache.
        let hit = cache.reusable(
            for: config,
            subviews: signature,
            boundsSize: size,
            proposal: ProposedViewSize(width: 340, height: nil)
        )
        #expect(hit?.frames == frames)

        // Different bounds size misses cache.
        #expect(cache.reusable(
            for: config,
            subviews: signature,
            boundsSize: CGSize(width: 340, height: 90),
            proposal: ProposedViewSize(width: 340, height: nil)
        ) == nil)
        #expect(cache.reusable(
            for: config,
            subviews: signature,
            boundsSize: CGSize(width: 300, height: 108),
            proposal: ProposedViewSize(width: 300, height: nil)
        ) == nil)

        // Different layout mode (line vs card) or spacing misses cache.
        var closed = config
        closed.open = false
        #expect(cache.reusable(
            for: closed,
            subviews: signature,
            boundsSize: size,
            proposal: ProposedViewSize(width: 340, height: nil)
        ) == nil)

        // Different subview structure misses cache.
        let changedSignature = ComposerBoxLayout.SubviewSignature(count: 3, priorities: [1, 0, 0])
        #expect(cache.reusable(
            for: config,
            subviews: changedSignature,
            boundsSize: size,
            proposal: ProposedViewSize(width: 340, height: nil)
        ) == nil)

        // Tighter height probe is rejected when placed at a taller bounds height.
        var tightCache = ComposerBoxLayout.Cache()
        tightCache.record(.init(
            configuration: closed,
            subviews: signature,
            proposal: ProposedViewSize(width: 340, height: 10),
            size: CGSize(width: 340, height: 44),
            frames: frames
        ))
        #expect(tightCache.reusable(
            for: closed,
            subviews: signature,
            boundsSize: CGSize(width: 340, height: 44),
            proposal: ProposedViewSize(width: 340, height: nil)
        ) == nil)

        // Invalidation clears all entries.
        cache.invalidate()
        #expect(cache.entries.isEmpty)
        #expect(cache.reusable(
            for: config,
            subviews: signature,
            boundsSize: size,
            proposal: ProposedViewSize(width: 340, height: nil)
        ) == nil)
    }

    // MARK: - Hosted ComposerBoxLayout Reuse & Zero Oscillation

    @MainActor @Observable final class LayoutHostState {
        var open = false
        var fieldHeight: CGFloat = 44
        var showQuote = false
        var trailingWidth: CGFloat = 44
        var dynamicTypeSize: DynamicTypeSize = .large
        var containerWidth: CGFloat = 340
    }

    nonisolated final class FieldFitCounter: Sendable {
        private let state = OSAllocatedUnfairLock(initialState: (fits: 0, places: 0))

        func recordFit() { state.withLock { $0.fits += 1 } }
        func recordPlace() { state.withLock { $0.places += 1 } }
        var sizeThatFitsCount: Int { state.withLock(\.fits) }
        var placeCount: Int { state.withLock(\.places) }
    }

    private struct CountingLeaf: Layout {
        let height: CGFloat
        let counter: FieldFitCounter

        func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
            counter.recordFit()
            return CGSize(width: proposal.width ?? 200, height: height)
        }

        func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
            counter.recordPlace()
            for subview in subviews {
                subview.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
            }
        }
    }

    private struct HostedBox: View {
        @Bindable var state: LayoutHostState
        let counter: FieldFitCounter
        let onSize: (CGSize) -> Void

        var body: some View {
            ComposerBoxLayout(open: state.open, spacing: 4, rowGap: 16, rowLeading: 8, rowTrailing: 8, rowBottom: 8) {
                VStack(alignment: .leading, spacing: 0) {
                    if state.open, state.showQuote {
                        Color.clear.frame(height: 36)
                    }
                    CountingLeaf(height: state.fieldHeight, counter: counter) {
                        Color.clear
                    }
                }
                Color.clear.frame(width: 44, height: 44)
                Color.clear.frame(width: state.trailingWidth, height: 44)
            }
            .frame(width: state.containerWidth)
            .onGeometryChange(for: CGSize.self) { $0.size } action: { onSize($0) }
            .environment(\.dynamicTypeSize, state.dynamicTypeSize)
        }
    }

    @Test func hostedComposerBoxLayoutReusesGeometryAndSettlesWithoutOscillation() throws {
        let state = LayoutHostState()
        let counter = FieldFitCounter()
        var sizes: [CGSize] = []
        let host = UIHostingController(rootView: HostedBox(state: state, counter: counter) { sizes.append($0) })
        let window = try makeKeyWindow(host: host, width: 390, height: 600)
        defer { teardown(window) }

        try #require(settle(window) { sizes.last?.width == 340 && (sizes.last?.height ?? 0) >= 44 })
        let closedSize = try #require(sizes.last)
        #expect(closedSize.height == 44)

        // Open card with quote, attachments/send width change, field growth, and Dynamic Type change.
        state.open = true
        state.showQuote = true
        state.fieldHeight = 96
        state.trailingWidth = 110
        state.dynamicTypeSize = .xxxLarge
        try #require(settle(window) { sizes.last?.height == 36 + 96 + 44 + 8 })

        // Verify stability: letting additional layout cycles pass produces zero size oscillation.
        let countAfterSettle = sizes.count
        for _ in 0..<5 {
            window.0.layoutIfNeeded()
            RunLoop.main.run(mode: .default, before: Date.now.addingTimeInterval(0.02))
        }
        #expect(sizes.count == countAfterSettle, "expected zero oscillation, recorded sizes: \(sizes)")

        // Return to collapsed line (dictation / blur): settles cleanly back to exact 44 pt height.
        state.open = false
        state.showQuote = false
        state.fieldHeight = 44
        state.trailingWidth = 44
        state.dynamicTypeSize = .large
        try #require(settle(window) { sizes.last?.height == 44 })

        #expect(counter.placeCount > 0)
        #expect(counter.sizeThatFitsCount > 0)
        // Reusing cached sizing frames during placement avoids re-running `field.sizeThatFits` on placement.
        #expect(counter.sizeThatFitsCount <= counter.placeCount + 2,
                "expected placement reuse without double field fits (sizeThatFits=\(counter.sizeThatFitsCount), place=\(counter.placeCount))")
    }

    // MARK: - BoundedComposerContainer Unreserved-Width Parity

    @Test func shortDraftSkipsSecondUnreservedMeasurementAndBoundaryBlurNeverFlickers() async throws {
        let container = BoundedComposerContainer(typography: standardTypography)
        container.frame = CGRect(x: 0, y: 0, width: 260, height: 44)
        container.maximumLines = 6
        container.reservedTrailingWidth = 50
        container.isFocusedState = true

        // Short 1-line draft with reserved trailing width must run only one bounded pass (zero unreserved pass).
        container.currentText = "Short draft"
        container.draftRevision = 1
        container.layoutIfNeeded()
        #expect(container.measurer.measurementCount == 1)
        #expect(container.unreservedMeasurer.measurementCount == 0)

        // Construct a true boundary single-paragraph draft: reaches 6 lines at 260 pt (reserved) but stays below 6 lines at 310 pt (unreserved).
        let probe = BoundedComposerMeasurer()
        let font = standardTypography.resolveFont()
        let boundaryDraft = try #require((20...80).lazy.map { String(repeating: "word ", count: $0) }.first { candidate in
            let atReserved = probe.measure(text: candidate, width: 260, font: font, typography: standardTypography, maximumLines: 6)
            let atUnreserved = probe.measure(text: candidate, width: 310, font: font, typography: standardTypography, maximumLines: 6)
            return ComposerGrowth.offersExpansion(textHeight: atReserved.textHeight, lineHeight: atReserved.lineHeight, maximumLines: 6)
                && !ComposerGrowth.offersExpansion(textHeight: atUnreserved.textHeight, lineHeight: atUnreserved.lineHeight, maximumLines: 6)
        })
        var published: [BoundedComposerMetrics] = []
        container.onMetricsPublish = { published.append($0) }
        container.currentText = boundaryDraft
        container.draftRevision = 2
        container.reconcileMeasurementIfNeeded()
        for _ in 0..<20 where published.isEmpty {
            try await Task.sleep(for: .milliseconds(25))
        }

        #expect(container.measurer.measurementCount == 2)
        #expect(container.unreservedMeasurer.measurementCount == 1)
        let focusedMetrics = try #require(published.last)
        // While focused, the published `textHeight` already reflects the unreserved width so blur cannot flicker.
        let showsWhileFocused = ComposerGrowth.showsExpandButton(
            text: boundaryDraft, focused: true,
            textHeight: focusedMetrics.textHeight, lineHeight: focusedMetrics.lineHeight, maximumLines: 6
        )
        let showsImmediatelyOnBlur = ComposerGrowth.showsExpandButton(
            text: boundaryDraft, focused: false,
            textHeight: focusedMetrics.textHeight, lineHeight: focusedMetrics.lineHeight, maximumLines: 6
        )
        #expect(showsWhileFocused)
        #expect(!showsImmediatelyOnBlur, "unreserved-width height must already prevent expand button on blur")

        // Blurring and refocusing with unchanged draft/width performs zero extra TextKit layout.
        let visibleBeforeBlur = container.measurer.measurementCount
        let unreservedBeforeBlur = container.unreservedMeasurer.measurementCount
        container.isFocusedState = false
        container.reconcileMeasurementIfNeeded()
        container.isFocusedState = true
        container.reconcileMeasurementIfNeeded()
        #expect(container.measurer.measurementCount == visibleBeforeBlur)
        #expect(container.unreservedMeasurer.measurementCount == unreservedBeforeBlur)
    }

    // MARK: - Slash & Mention Menu Escape, Room Cap & Sibling Host

    @Test func composerListKeysHandlesSlashEscapeWithoutInterceptingTypingArrows() {
        var dismissed = 0
        let slashKeys = ComposerListKeys(dismissID: "slash") { dismissed += 1 }
        #expect(slashKeys == ComposerListKeys(dismissID: "slash") {})
        #expect(!slashKeys.press(.up))
        #expect(!slashKeys.press(.down))
        #expect(!slashKeys.press(.pick))
        #expect(dismissed == 0)

        #expect(slashKeys.handleEscape())
        #expect(dismissed == 1)
    }

    @Test func resignFirstResponderDoesNotBounceFocusBackDuringKeyboardDismissRedraw() throws {
        let state = BoundedComposerEditorTests.HostState()
        state.text = "/"
        let host = UIHostingController(rootView: FocusBounceHost(state: state))
        let window = try makeKeyWindow(host: host, width: 320, height: 480)
        defer { teardown(window) }

        try #require(settle(window) { self.findTextView(in: host.view) != nil })
        let textView = try #require(findTextView(in: host.view))
        defer { textView.resignFirstResponder() }

        state.focused = true
        try #require(settle(window) { textView.isFirstResponder && state.focused })

        // Simulate Keyboard.dismiss() + synchronous SwiftUI redraw (e.g. KeyboardState.isUp flip) before RunLoop drains.
        _ = textView.resignFirstResponder()
        state.canSend.toggle()
        window.0.layoutIfNeeded()

        #expect(settle(window) { !textView.isFirstResponder && !state.focused },
                "resignFirstResponder must settle focused=false without bouncing focus back")
    }

    private struct FocusBounceHost: View {
        @Bindable var state: BoundedComposerEditorTests.HostState

        var body: some View {
            BoundedComposerEditor(
                text: $state.text,
                selection: $state.selection,
                focused: $state.focused,
                placeholder: "Ask Persona",
                accessibilityIdentifier: "shell-composer-field",
                maximumLines: 6,
                reservedTrailingWidth: 0,
                isActive: true,
                canSend: state.canSend,
                gate: nil,
                returnSendsPaused: false,
                listKeys: state.listKeys,
                onReturnSend: {},
                onMetricsChange: { state.lastMetrics = $0 }
            )
            .frame(width: 300)
        }
    }

    private func findTextView(in view: UIView) -> ComposerTextView? {
        if let tv = view as? ComposerTextView { return tv }
        for subview in view.subviews {
            if let found = findTextView(in: subview) { return found }
        }
        return nil
    }

    @Test func slashAndMentionSiblingMenuStaysWithinCommonHostAndCapsOverflow() throws {
        let rows = SlashMenuRow.rows(model: true, permissions: true, loop: true, clear: true)
        #expect(rows.count >= 7)

        // Compact phone with keyboard up: MentionMenu.cap caps both MentionMenu and SlashMenu to <= 40% of page.
        let capped = MentionMenu.cap(row: 48, page: 380, reserved: 90, footer: 260, own: 160)
        #expect(capped <= 380 * MentionMenu.roomShare)
        #expect(capped >= 48)

        let room = PageMentionRoom()
        room.mentionPage = 380
        room.mentionReserved = 90
        room.mentionFooter = 240

        var pickedWord: String?
        var menuHeight: CGFloat = 0
        let content = VStack(spacing: Theme.Space.s) {
            SlashMenu(rows: rows, dismiss: {}) { pickedWord = $0.word }
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { menuHeight = $0 }
            Color.clear.frame(height: 56)
        }
        .padding(.horizontal, Theme.Space.m)
        .environment(\.mentionRoom, room)

        let host = UIHostingController(rootView: content)
        let window = try makeKeyWindow(host: host, width: 390, height: 380)
        defer { teardown(window) }

        try #require(settle(window) { menuHeight > 0 })
        #expect(menuHeight <= room.mentionPage * MentionMenu.roomShare + Theme.Space.xs * 2 + 2,
                "SlashMenu height \(menuHeight) exceeded room cap above keyboard")
        #expect(pickedWord == nil)
    }

    // MARK: - Helpers

    private func makeKeyWindow(host: UIViewController, width: CGFloat, height: CGFloat) throws -> (UIWindow, UIWindow?) {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let scene = try #require(scenes.first { $0.activationState == .foregroundActive } ?? scenes.first)
        let previousKey = scene.keyWindow
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: width, height: height)
        window.rootViewController = host
        window.makeKeyAndVisible()
        return (window, previousKey)
    }

    private func teardown(_ pair: (UIWindow, UIWindow?)) {
        let (window, previousKey) = pair
        let wasKey = window.isKeyWindow
        window.isHidden = true
        window.rootViewController = nil
        if wasKey { previousKey?.makeKey() }
    }

    private func settle(_ pair: (UIWindow, UIWindow?), until condition: () -> Bool) -> Bool {
        let window = pair.0
        let deadline = Date.now.addingTimeInterval(1)
        repeat {
            window.layoutIfNeeded()
            RunLoop.main.run(mode: .default, before: min(deadline, Date.now.addingTimeInterval(0.01)))
            if condition() { return true }
        } while Date.now < deadline
        return false
    }
}
#endif
