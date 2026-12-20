#if os(iOS)
import Foundation
import Observation
import os
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// Regression tests for #32101: continuous Chinese 9-key/26-key typing redraw isolation,
/// O(1) draft mark updates with background flush safety, and keyboard height-switch footer geometry stability.
@MainActor @Suite(.serialized) struct ComposerTypingAndKeyboardTests {
    private let chatKey = SessionKey(group: "g", machineID: "m", sessionID: "main")

    // MARK: - ComposerDraftState Boundary Isolation

    @Test func composerDraftStateBoundaryFlagsDoNotInvalidateAcrossContinuousTyping() {
        let state = ComposerDraftState()
        let boundaryInvalidations = OSAllocatedUnfairLock(initialState: 0)

        func armBoundaryObserver() {
            withObservationTracking {
                _ = state.isEmpty
                _ = state.hasText
                _ = state.hasSlashPrefix
                _ = state.hasMentionTrigger
                _ = state.isLoopDraft
                _ = state.isMainClearDraft
            } onChange: {
                boundaryInvalidations.withLock { $0 += 1 }
            }
        }

        // First character transitions empty -> non-empty once.
        armBoundaryObserver()
        state.sync("z")
        #expect(boundaryInvalidations.withLock { $0 } == 1)
        #expect(!state.isEmpty && state.hasText)
        #expect(!state.hasSlashPrefix && !state.hasMentionTrigger && !state.isLoopDraft && !state.isMainClearDraft)

        // Subsequent continuous IME + Latin typing must not invalidate any outer Composer boundary flag.
        boundaryInvalidations.withLock { $0 = 0 }
        armBoundaryObserver()
        let sequence = [
            "zh", "zhi", "支持", "支持x", "支持下", "支持下c", "支持下co",
            "支持下cod", "支持下code", "支持下codex", "支持下codex和",
            "支持下codex和a", "支持下codex和ag", "支持下codex和agy",
        ]
        for step in sequence {
            state.sync(step)
        }
        #expect(boundaryInvalidations.withLock { $0 } == 0, "continuous typing must not invalidate outer Composer boundary flags")
        #expect(state.text == "支持下codex和agy")

        // Trigger boundaries still fire immediately when entered.
        state.sync("@")
        #expect(boundaryInvalidations.withLock { $0 } == 1)
        #expect(state.hasMentionTrigger)

        boundaryInvalidations.withLock { $0 = 0 }
        armBoundaryObserver()
        state.sync("/")
        #expect(boundaryInvalidations.withLock { $0 } == 1)
        #expect(state.hasSlashPrefix && !state.hasMentionTrigger)

        boundaryInvalidations.withLock { $0 = 0 }
        armBoundaryObserver()
        state.sync("/clear")
        #expect(boundaryInvalidations.withLock { $0 } == 1)
        #expect(state.isMainClearDraft)

        boundaryInvalidations.withLock { $0 = 0 }
        armBoundaryObserver()
        state.sync("/loop 10m check")
        #expect(boundaryInvalidations.withLock { $0 } == 1)
        #expect(state.isLoopDraft && !state.isMainClearDraft)
    }

    // MARK: - AppModel O(1) Draft Updates & Background Flush

    @Test func setDraftUpdatesDraftMarksInO1WithoutFullScansAndFlushesImmediately() async throws {
        let folder = FileManager.default.temporaryDirectory
            .appending(path: "persona-draft-test-\(UUID().uuidString)", directoryHint: .isDirectory)
        defer { try? FileManager.default.removeItem(at: folder) }

        let model = AppModel(stateFolder: folder)
        // Seed 20 unrelated drafts so full scans would traverse many entries.
        var initial: [SessionKey: String] = [:]
        for i in 0..<20 {
            initial[SessionKey(group: "g", machineID: "m", sessionID: "other-\(i)")] = "draft \(i)"
        }
        model.drafts = initial
        #if DEBUG
        model.fullDraftMarkScans = 0
        #endif

        // Continuous typing via `setDraft` must never trigger full-dictionary `markDrafts()`.
        let steps = ["支", "支持", "支持下", "支持下codex", "支持下codex和agy"]
        for step in steps {
            model.setDraft(step, for: chatKey)
        }
        #if DEBUG
        #expect(model.fullDraftMarkScans == 0, "hot-path setDraft must update draftMarks in O(1) without full scans")
        #endif
        #expect(model.draftMarks.contains(chatKey))
        #expect(model.drafts[chatKey] == "支持下codex和agy")

        // Immediate flush (simulating backgrounding/termination before the 1s debounce expires) must persist the draft.
        model.flushDraftCaches()
        await CacheWrites.drain()
        let restored = AppModel.savedDrafts(in: folder)
        #expect(restored[chatKey] == "支持下codex和agy")

        // Clearing the draft removes the mark in O(1) and flushes cleanly.
        model.setDraft("", for: chatKey)
        #if DEBUG
        #expect(model.fullDraftMarkScans == 0)
        #endif
        #expect(!model.draftMarks.contains(chatKey))
        #expect(model.drafts[chatKey] == nil)
        model.flushDraftCaches()
        await CacheWrites.drain()
        #expect(AppModel.savedDrafts(in: folder)[chatKey] == nil)
    }

    // MARK: - Hosted Composer Zero Outer Redraws During Continuous Typing

    @Test func hostedComposerAvoidsOuterBodyRedrawsDuringContinuousTyping() throws {
        let folder = FileManager.default.temporaryDirectory
            .appending(path: "persona-composer-body-\(UUID().uuidString)", directoryHint: .isDirectory)
        defer { try? FileManager.default.removeItem(at: folder) }

        let model = AppModel(stateFolder: folder)
        model.drafts = [:]

        let previousEnabled = PerfCount.enabled
        PerfCount.enabled = true
        defer { PerfCount.enabled = previousEnabled }

        let view = Composer(key: chatKey, status: .idle, placeholder: "Ask Persona", assistantChrome: true)
            .environment(model)
            .environment(\.shellChat, true)
            .frame(width: 366)

        let host = UIHostingController(rootView: view)
        let window = try makeKeyWindow(host: host, width: 390, height: 600)
        defer { teardown(window) }

        try #require(settle(window) { self.findComposerTextView(in: host.view) != nil })
        let textView = try #require(findComposerTextView(in: host.view))
        defer { textView.resignFirstResponder() }
        _ = textView.becomeFirstResponder()
        _ = settle(window) { textView.isFirstResponder }

        // First character transitions empty -> non-empty (updates Send button).
        model.setDraft("z", for: chatKey)
        try #require(settle(window) { textView.text == "z" })

        let composerBodiesAfterFirstChar = PerfCount.bodies["Composer"] ?? 0

        // Continuous subsequent typing must produce ZERO outer `Composer.body` re-evaluations.
        let typingSteps = [
            "zh", "zhi", "支持", "支持x", "支持下", "支持下c", "支持下co",
            "支持下cod", "支持下code", "支持下codex", "支持下codex和", "支持下codex和agy",
        ]
        for step in typingSteps {
            model.setDraft(step, for: chatKey)
            window.0.layoutIfNeeded()
            RunLoop.main.run(mode: .default, before: Date.now.addingTimeInterval(0.01))
        }
        try #require(settle(window) { textView.text == "支持下codex和agy" })

        let composerBodiesAfterTyping = PerfCount.bodies["Composer"] ?? 0
        #expect(composerBodiesAfterTyping == composerBodiesAfterFirstChar,
                "expected 0 outer Composer.body redraws during continuous typing, observed \(composerBodiesAfterTyping - composerBodiesAfterFirstChar)")
    }

    // MARK: - Keyboard Height Switch Stability (9-Key <-> 26-Key)

    @Test func phoneKeyboardHeightSwitchKeepsDockedStateAcrossTransientFrames() {
        let phoneScreen = CGRect(x: 0, y: 0, width: 393, height: 852)
        let nineKey = CGRect(x: 0, y: 516, width: 393, height: 336)
        let twentySixKey = CGRect(x: 0, y: 556, width: 393, height: 296)
        // Transient frame whose height shrank before origin.y updated (maxY < screen.maxY - 1).
        let transient = CGRect(x: 0, y: 516, width: 393, height: 296)

        var state = KeyboardState.after(.show, frame: nineKey, screen: phoneScreen, up: false, undocked: false, allowsUndocked: false)
        #expect(state.up && !state.undocked)

        for frame in [transient, twentySixKey, transient, nineKey, twentySixKey] {
            state = KeyboardState.after(.change, frame: frame, screen: phoneScreen, up: state.up, undocked: state.undocked, allowsUndocked: false)
            #expect(state.up, "phone 9-key <-> 26-key switch must keep keyboard state docked and up")
            #expect(!state.undocked, "phone keyboard must never enter undocked mode during height switch")
        }
    }

    @MainActor @Observable final class KeyboardSwitchHarnessState {
        var keyboardHeight: CGFloat = 336
        var text = "支持下codex和agy"
        var selection: TextSelection?
        var focused = true
    }

    private struct EmptyModes: View, Equatable {
        var body: some View { EmptyView() }
    }

    private struct KeyboardSwitchFooterHarness: View {
        @Bindable var state: KeyboardSwitchHarnessState
        let onFooterFrame: (CGRect) -> Void
        let onComposerFrame: (CGRect) -> Void

        var body: some View {
            VStack(spacing: 0) {
                Color.clear
                    .frame(minHeight: 0, maxHeight: .infinity)
                VStack(alignment: .leading, spacing: 0) {
                    VStack(alignment: .leading, spacing: Theme.Space.m) {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: Theme.Space.s) {
                                ForEach(["Needs You", "In Progress", "To Verify", "Summary"], id: \.self) { title in
                                    Text(title)
                                        .font(Theme.Font.captionStrong)
                                        .padding(.horizontal, Theme.Space.m)
                                        .padding(.vertical, Theme.Space.xs)
                                        .background(Theme.Fill.well, in: .capsule)
                                        .fixedSize()
                                }
                            }
                            .padding(.horizontal, Theme.Space.xs)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)

                        ShellComposerBar(
                            placeholder: "Ask Persona",
                            text: $state.text,
                            selection: $state.selection,
                            focused: $state.focused,
                            canSend: true,
                            send: {},
                            attach: { EmptyView() },
                            modes: { EmptyModes() }
                        )
                        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named("harness")) } action: { onComposerFrame($0) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.bottom, Theme.Space.s)
                }
                .frame(minWidth: .zero, maxWidth: .infinity, alignment: .leading)
                .layoutPriority(1)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .named("harness")) } action: { onFooterFrame($0) }
            }
            .frame(width: 393, height: 852 - state.keyboardHeight)
            .coordinateSpace(.named("harness"))
        }
    }

    @Test func footerAndComposerMaintainExactHorizontalAlignmentAcrossNineKeyAndQwertySwitches() throws {
        let state = KeyboardSwitchHarnessState()
        var footerFrames: [CGRect] = []
        var composerFrames: [CGRect] = []

        let host = UIHostingController(rootView: KeyboardSwitchFooterHarness(
            state: state,
            onFooterFrame: { footerFrames.append($0) },
            onComposerFrame: { composerFrames.append($0) }
        ))
        let window = try makeKeyWindow(host: host, width: 393, height: 852)
        defer { teardown(window) }

        let expectedComposerX = Theme.Space.m
        let expectedComposerWidth = 393 - Theme.Space.m * 2

        try #require(settle(window) {
            guard let f = footerFrames.last, let c = composerFrames.last else { return false }
            return abs(f.width - 393) <= 0.5 && abs(c.width - expectedComposerWidth) <= 0.5
        })

        // Simulate three 9-key (336 pt) <-> 26-key (296 pt) switches matching the 40 pt delta.
        let heights: [CGFloat] = [296, 336, 296, 336, 296]
        for h in heights {
            footerFrames.removeAll()
            composerFrames.removeAll()
            let expectedBottom = 852 - h
            state.keyboardHeight = h
            try #require(settle(window) {
                guard let f = footerFrames.last else { return false }
                return abs(f.maxY - expectedBottom) <= 0.5
            })

            for frame in footerFrames {
                #expect(abs(frame.minX) <= 0.5, "footer shifted horizontally to x=\(frame.minX)")
                #expect(abs(frame.width - 393) <= 0.5, "footer width drifted to \(frame.width)")
            }
            for frame in composerFrames {
                #expect(abs(frame.minX - expectedComposerX) <= 0.5, "composer shifted horizontally to x=\(frame.minX)")
                #expect(abs(frame.width - expectedComposerWidth) <= 0.5, "composer width drifted to \(frame.width)")
                #expect(frame.maxX <= 393 - Theme.Space.m + 0.5, "composer trailing edge clipped at maxX=\(frame.maxX)")
            }
            if let lastFooter = footerFrames.last {
                #expect(abs(lastFooter.maxY - expectedBottom) <= 0.5, "footer floated above keyboard (maxY=\(lastFooter.maxY), expected=\(expectedBottom))")
            }
        }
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

    private func findComposerTextView(in view: UIView) -> ComposerTextView? {
        if let tv = view as? ComposerTextView { return tv }
        for subview in view.subviews {
            if let found = findComposerTextView(in: subview) { return found }
        }
        return nil
    }

    private func settle(_ pair: (UIWindow, UIWindow?), until condition: () -> Bool) -> Bool {
        let window = pair.0
        let deadline = Date.now.addingTimeInterval(1.5)
        repeat {
            window.layoutIfNeeded()
            RunLoop.main.run(mode: .default, before: min(deadline, Date.now.addingTimeInterval(0.01)))
            if condition() { return true }
        } while Date.now < deadline
        return false
    }
}
#endif
