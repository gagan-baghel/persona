import BeautifulUI
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// One toast (`AppModel.toast`): the style's icon and the words on a floating capsule; in the BeautifulUI style its
/// raised capsule. A toast tells the result of something just done (Copied, Archived, Send failed…) and goes by itself after
/// a moment; what lasts (the hub's link: Waiting for Network, Connecting…) floats in the shell's toast window too (docs/apple/shell.md「Connection status and toasts」).
struct ToastCapsule: View {
    let toast: Toast
    /// Closes the toast after its button (Undo) ran.
    var dismiss: () -> Void = {}
    /// Told where its buttons are, as one rectangle in global coordinates (the shell's toast window lets touches through
    /// but there).
    var onActionFrame: ((CGRect) -> Void)?
    /// Where VoiceOver is on the toast (`ToastOverlay` holds the toast while it is); nil: not followed.
    var focus: AccessibilityFocusState<ToastFocus?>.Binding?
    /// Where its buttons are, in global coordinates (each null while not drawn).
    @State private var frames = ButtonFrames()

    private struct ButtonFrames {
        var secondary = CGRect.null
        var action = CGRect.null
        var both: CGRect { secondary.union(action) }
    }

    var body: some View {
        let row = Group {
            if toast.secondary != nil, toast.action != nil {
                // Two buttons: beside the words while all of it fits on one line, else under them, so a long message
                // (what a closed task's Agent still runs, #25811) is read whole rather than cut short beside them.
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Theme.Space.m) {
                        mark
                        message().fixedSize()
                        buttons
                    }
                    VStack(alignment: .trailing, spacing: Theme.Space.flush) {
                        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.m) {
                            mark
                            message(lines: 5).frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .padding(.top, Theme.Space.s)
                        HStack(spacing: Theme.Space.m) { buttons }
                    }
                }
            } else {
                HStack(spacing: Theme.Space.m) {
                    mark
                    message()
                    buttons
                }
            }
        }
        .padding(.horizontal, Theme.Space.l)
        .padding(.vertical, toast.action == nil && toast.secondary == nil ? Theme.Space.m : Theme.Space.xs)
        if toast.secondary != nil, toast.action != nil {
            // A capsule while on one line (its height is the buttons' plus the padding), rounded as one when stacked.
            let shape = RoundedRectangle(cornerRadius: (Theme.Size.tapTarget + Theme.Space.xs * 2) / 2, style: .continuous)
            if AppStyle.current.usesBeautifulUI {
                row.buiSurface(shape, elevation: .button)
            } else {
                row.surface(in: shape)
            }
        } else if AppStyle.current.usesBeautifulUI {
            row.buiSurface(Capsule(), elevation: .button)
        } else {
            row.surface(in: .capsule)
        }
    }

    private var mark: some View {
        ThemedIcon(toast.style == .error ? Theme.Icon.errorFilled : toast.style == .success ? Theme.Icon.successFilled : Theme.Icon.infoFilled)
            .foregroundStyle(toast.style == .error ? Theme.danger : toast.style == .success ? Theme.positive : Theme.accent)
    }

    private func message(lines: Int = 3) -> some View {
        Text(toast.message)
            .font(Theme.Font.secondaryMedium)
            .lineLimit(lines)
            .toastAccessibilityAction(toast.action, dismiss: dismiss)
            .toastFocus(focus, .message)
    }

    /// Both buttons take a touch in the shell's toast window (`onActionFrame` gets the two as one rectangle): with only
    /// the action's, a tap on View beside Undo went through to the page under it (#25811).
    @ViewBuilder private var buttons: some View {
        if let second = toast.secondary {
            button(second, frame: onActionFrame.map { told in { frames.secondary = $0; told(frames.both) } })
                .accessibilityIdentifier("toast-secondary")
                .toastFocus(focus, .secondary)
                .onDisappear { frames.secondary = .null; onActionFrame?(frames.both) }
        }
        if let action = toast.action {
            button(action, frame: onActionFrame.map { told in { frames.action = $0; told(frames.both) } })
                .accessibilityIdentifier("toast-action")
                .toastFocus(focus, .action)
                .onDisappear { frames.action = .null; onActionFrame?(frames.both) }
        }
    }

    /// `frame`: told where the button takes a touch, in global coordinates.
    private func button(_ action: Toast.Action, frame: ((CGRect) -> Void)?) -> some View {
        Button {
            action.run()
            dismiss()
        } label: {
            // As large as the words beside it (the owner asked, #138: Undo was too small to read and hit).
            Text(action.title)
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(Theme.accent)
                .lineLimit(1)
                .fixedSize()
                // The label's whole frame takes a touch, including the space around the word (HIG-005).
                .frame(minWidth: Theme.Size.tapTarget, minHeight: Theme.Size.tapTarget)
                .contentShape(.rect)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frame?($0) }
        }
        .buttonStyle(.plain)
    }

    /// How long it stays: an error longer; one with a button (Undo) at least `Theme.Motion.undoToast`, long enough to
    /// read it and reach the button, or longer when its flow asks (`Toast.duration`).
    static func shown(_ toast: Toast) -> Duration {
        guard toast.action != nil || toast.secondary != nil else {
            return toast.duration ?? .seconds(toast.style == .error ? 4 : 2.5)
        }
        return max(toast.duration ?? Theme.Motion.undoToast, Theme.Motion.undoToast)
    }
}

/// The part of a toast VoiceOver is on (`ToastCapsule.focus`).
enum ToastFocus: Hashable {
    case message, secondary, action
}

private extension View {
    /// Follows VoiceOver on this part of the toast, when the toast is followed.
    @ViewBuilder func toastFocus(_ focus: AccessibilityFocusState<ToastFocus?>.Binding?, _ part: ToastFocus) -> some View {
        if let focus { accessibilityFocused(focus, equals: part) } else { self }
    }

    @ViewBuilder func toastAccessibilityAction(_ action: Toast.Action?, dismiss: @escaping () -> Void) -> some View {
        if let action {
            accessibilityAction(named: Text(action.title)) {
                action.run()
                dismiss()
            }
        } else {
            self
        }
    }
}

/// A toast's time on screen (`ToastCapsule.shown`), held while VoiceOver is on it (HIG-005): the time left stops while
/// held and runs on from there once VoiceOver leaves. Pure, so the rule is tested without a view (`ToastTimerTests`).
struct ToastTimer: Equatable {
    let id: UUID
    /// What was left when it last stopped (all of it at first).
    private(set) var remaining: Duration
    /// Since when it runs; nil while held.
    private(set) var runningSince: ContinuousClock.Instant?

    init(id: UUID, total: Duration, at now: ContinuousClock.Instant) {
        self.id = id
        remaining = total
        runningSince = now
    }

    init(_ toast: Toast, at now: ContinuousClock.Instant) {
        self.init(id: toast.id, total: ToastCapsule.shown(toast), at: now)
    }

    /// VoiceOver came to the toast: the time left stops.
    mutating func hold(at now: ContinuousClock.Instant) {
        guard let since = runningSince else { return }
        remaining = max(.zero, remaining - since.duration(to: now))
        runningSince = nil
    }

    /// VoiceOver left the toast: the time left runs again.
    mutating func resume(at now: ContinuousClock.Instant) {
        if runningSince == nil { runningSince = now }
    }

    var isHeld: Bool { runningSince == nil }

    /// How long it still stays, held time not counted.
    func left(at now: ContinuousClock.Instant) -> Duration {
        guard let since = runningSince else { return remaining }
        return max(.zero, remaining - since.duration(to: now))
    }
}

/// The app's toast at the top of what it covers (at its bottom where a page asks, `ToastDock`), over the content (it
/// moves nothing), gone after `ToastCapsule.shown`, not counting the time VoiceOver is on it (`ToastTimer`).
/// `tapToDismiss`: a tap on it closes it (the Mac, the welcome page); on the iPhone and iPad it is shown in a window of
/// its own that takes no touches but on its button (`ToastWindow`), so nothing under it ever misses a tap.
struct ToastOverlay: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var tapToDismiss = true
    /// The edge it sits by and enters from.
    var edge: VerticalEdge = .top
    /// Where the toast's button is (`ToastCapsule.onActionFrame`).
    var onActionFrame: ((CGRect) -> Void)?
    @AccessibilityFocusState private var focus: ToastFocus?
    @State private var timer: ToastTimer?

    /// What restarts the toast's clock: another toast, or VoiceOver coming to it or leaving it.
    private struct Hold: Equatable {
        let id: UUID
        let held: Bool
    }

    var body: some View {
        ZStack {
            if let toast = model.toast {
                ToastCapsule(toast: toast, dismiss: { dismiss(toast) },
                             onActionFrame: onActionFrame, focus: $focus)
                    .padding(.horizontal, Theme.Space.xl)
                    .transition(transition)
                    .onTapGesture { if tapToDismiss { dismiss(toast) } }
                    .accessibilityElement(children: toast.action == nil ? .combine : .contain)
                    .accessibilityIdentifier("toast")
                    .task(id: toast.id) {
                        #if os(iOS) || os(visionOS)
                        if UIAccessibility.isVoiceOverRunning, toast.action != nil {
                            // The shell uses a non-key window. Request focus on the notice, which also exposes Undo
                            // as a VoiceOver action. Moving away restarts the countdown.
                            focus = .message
                        } else if !tapToDismiss {
                            AccessibilityNotification.Announcement(toast.message).post()
                        }
                        #endif
                    }
                    .task(id: Hold(id: toast.id, held: focus != nil)) {
                        // Cancelled (this overlay went away: the engine step giving way to the shell's toast window), the
                        // toast stays for the overlay that shows next, which starts its own timer (#4273). Cancelled by
                        // VoiceOver coming or going, the next run takes the time left from `timer`.
                        let now = ContinuousClock.now
                        var t = timer.flatMap { $0.id == toast.id ? $0 : nil } ?? ToastTimer(toast, at: now)
                        if focus != nil { t.hold(at: now) } else { t.resume(at: now) }
                        timer = t
                        guard !t.isHeld else { return }
                        do { try await Task.sleep(for: t.left(at: now)) } catch { return }
                        dismiss(toast)
                    }
            }
        }
        .animation(motion, value: model.toast)
    }

    private var transition: AnyTransition {
        let slide = AnyTransition.offset(y: edge == .top ? -Theme.Space.s : Theme.Space.s)
        return .asymmetric(insertion: reduceMotion ? .identity : slide.combined(with: .opacity), removal: .opacity)
    }

    private var motion: Animation? {
        if model.toast == nil { return Theme.Motion.conceal }
        return reduceMotion ? nil : Theme.Motion.state
    }

    private func dismiss(_ toast: Toast) {
        guard model.toast?.id == toast.id else { return }
        model.toast = nil
    }
}
