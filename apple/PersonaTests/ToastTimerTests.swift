import Foundation
import Testing
@testable import Persona

/// A toast with a button (Undo) stays long enough to reach it, and its time stops while VoiceOver is on it (HIG-005,
/// #18014): `ToastCapsule.shown` and `ToastTimer`.
@MainActor @Suite struct ToastTimerTests {
    private let undo = Toast.Action(title: "Undo") {}

    @Test func aToastWithAButtonStaysAtLeastTheUndoWindow() {
        #expect(Theme.Motion.undoToast >= .seconds(8))
        #expect(ToastCapsule.shown(Toast("Archived", action: undo)) == Theme.Motion.undoToast)
        // A shorter window asked for is raised to it; a longer one (VoiceOver's to-do window) is kept.
        #expect(ToastCapsule.shown(Toast("Archived", action: undo, duration: .seconds(3))) == Theme.Motion.undoToast)
        #expect(ToastCapsule.shown(Toast("Done", action: undo, duration: Theme.Motion.todoUndoAssistive)) == Theme.Motion.todoUndoAssistive)
        // Without a button nothing changes.
        #expect(ToastCapsule.shown(Toast("Copied")) == .seconds(2.5))
        #expect(ToastCapsule.shown(Toast("Send failed", style: .error)) == .seconds(4))
    }

    @Test func theUndoWindowsOfToDosAndDraftsAreTheSharedOne() {
        #expect(Theme.Motion.todoUndo == Theme.Motion.undoToast)
        #expect(Theme.Motion.draftUndo == Theme.Motion.undoToast)
        #expect(Theme.Motion.todoUndoAssistive > Theme.Motion.undoToast)
    }

    @Test func itRunsDownWhileNobodyHoldsIt() {
        let t0 = ContinuousClock.now
        let t = ToastTimer(id: UUID(), total: .seconds(8), at: t0)
        #expect(!t.isHeld)
        #expect(t.left(at: t0) == .seconds(8))
        #expect(t.left(at: t0.advanced(by: .seconds(3))) == .seconds(5))
        #expect(t.left(at: t0.advanced(by: .seconds(30))) == .zero)
    }

    @Test func voiceOverOnItStopsTheTimeAndLeavingRunsItOnFromThere() {
        let t0 = ContinuousClock.now
        var t = ToastTimer(id: UUID(), total: .seconds(8), at: t0)
        t.hold(at: t0.advanced(by: .seconds(2)))
        #expect(t.isHeld)
        // However long VoiceOver stays on it, the time left stays.
        #expect(t.left(at: t0.advanced(by: .seconds(60))) == .seconds(6))
        t.resume(at: t0.advanced(by: .seconds(60)))
        #expect(!t.isHeld)
        #expect(t.left(at: t0.advanced(by: .seconds(61))) == .seconds(5))
    }

    @Test func holdingAndResumingTwiceCountsOnce() {
        let t0 = ContinuousClock.now
        var t = ToastTimer(id: UUID(), total: .seconds(8), at: t0)
        t.resume(at: t0.advanced(by: .seconds(1))) // already running: still from t0
        #expect(t.left(at: t0.advanced(by: .seconds(2))) == .seconds(6))
        t.hold(at: t0.advanced(by: .seconds(2)))
        t.hold(at: t0.advanced(by: .seconds(5))) // already held: nothing more taken
        #expect(t.remaining == .seconds(6))
    }

    @Test func aToastsTimerStartsWithItsWholeTime() {
        let toast = Toast("Moved to Done", style: .success, action: undo)
        let t = ToastTimer(toast, at: ContinuousClock.now)
        #expect(t.id == toast.id)
        #expect(t.remaining == ToastCapsule.shown(toast))
    }

    @Test func undoExpiresAfterItsFullWindowAcrossVoiceOverFocusChanges() {
        let toast = Toast("Archived", action: undo, duration: .seconds(1))
        let start = ContinuousClock.now
        var timer = ToastTimer(toast, at: start)
        timer.hold(at: start.advanced(by: .seconds(2)))
        timer.resume(at: start.advanced(by: .seconds(12)))
        timer.hold(at: start.advanced(by: .seconds(15)))
        timer.resume(at: start.advanced(by: .seconds(25)))
        #expect(timer.left(at: start.advanced(by: .seconds(27))) == .seconds(1))
        #expect(timer.left(at: start.advanced(by: .seconds(28))) == .zero)
    }
}
