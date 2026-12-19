import PersonaWire
import SwiftUI

/// The review meeting under the pages (docs/assistant/weekly-review.md "Meeting", #19126): the times the hub offers as
/// buttons, Just the Document and Skip This Week; once booked, the time, Call Me Now (#19127: Persona calls at once)
/// and Change, and what came of the booked time's call. A pick is one tap: the hub books (or moves) the meeting's
/// to-do, or rings, and answers the review, which replaces the one shown.
struct WeeklyReviewMeetingBar: View {
    let review: WeeklyReview
    let picking: String?
    let failed: String?
    let pick: (WeeklyReviewMeetingPick, String) -> Void
    @State private var changing = false

    var body: some View {
        if let meeting = review.meeting, let state = Self.known(meeting.state) {
            let slots = meeting.slots ?? []
            let choosing = state != .booked || changing
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                Text(changing ? Self.offer : Self.lead(state, meeting, slots: slots))
                    .font(Theme.Font.secondary).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if choosing, !slots.isEmpty {
                    // In a row when they fit; else one under another, each the full width, as a list of options.
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: Theme.Space.s) { slotButtons(slots, full: false) }
                        VStack(spacing: Theme.Space.s) { slotButtons(slots, full: true) }
                    }
                }
                HStack(spacing: Theme.Space.l) {
                    if state == .booked, !changing, !Self.onCall(meeting.call) {
                        Button {
                            send(.init(choice: .call), key: "call")
                        } label: {
                            if picking == "call" { ProgressView() } else { Text("Call Me Now").lineLimit(1) }
                        }
                        .accessibilityIdentifier("weekly-review-call-now")
                    }
                    if state == .booked, !changing, !slots.isEmpty {
                        Button(String(localized: "Change Time")) { changing = true }
                    }
                    if choosing, state == .offered || state == .booked {
                        Button(String(localized: "Just the Document")) { send(.init(choice: .document), key: "document") }
                        Button(String(localized: "Skip This Week")) { send(.init(choice: .skip), key: "skip") }
                    }
                    if changing {
                        Button(String(localized: "Keep the Time")) { changing = false }
                    }
                }
                .buttonStyle(.borderless)
                .font(Theme.Font.secondary)
                .disabled(picking != nil)
                if let failed {
                    Text(failed).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                }
            }
            .padding(Theme.Space.l)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .padding(.horizontal, Theme.Space.xl)
            .accessibilityIdentifier("weekly-review-meeting")
            .onChange(of: meeting) { changing = false }
        }
    }

    private func slotButtons(_ slots: [String], full: Bool) -> some View {
        ForEach(slots, id: \.self) { at in
            Button {
                send(.init(choice: .slot, at: at), key: at)
            } label: {
                Group {
                    if picking == at { ProgressView() } else { Text(WeeklyReviewText.meetingTime(at)).monospacedDigit() }
                }
                .frame(maxWidth: full ? .infinity : nil)
            }
            .buttonStyle(.bordered)
            .buttonBorderShape(.capsule)
            .disabled(picking != nil)
        }
    }

    private func send(_ p: WeeklyReviewMeetingPick, key: String) { pick(p, key) }

    /// The states this app knows; a newer one shows nothing.
    private static func known(_ s: WeeklyReviewMeetingState) -> WeeklyReviewMeetingState? {
        if case .unknown = s { return nil }
        return s
    }

    private static var offer: String { String(localized: "Go through it with Persona? Pick a time:") }

    /// Persona is ringing, or the owner is on the call: no second call.
    private static func onCall(_ call: WeeklyReviewMeetingCall?) -> Bool { call == .ringing || call == .answered }

    private static func lead(_ state: WeeklyReviewMeetingState, _ m: WeeklyReviewMeeting, slots: [String]) -> String {
        switch state {
        case .booked:
            guard let at = m.at else { return offer }
            let time = WeeklyReviewText.meetingTime(at)
            switch m.call {
            case .ringing: return String(localized: "Persona is calling you now.")
            case .answered: return String(localized: "You're on the call with Persona.")
            case .missed: return String(localized: "You missed Persona's call at \(time). Have Persona call now, or pick another time.",
                                        comment: "Weekly review: the booked meeting's time, whose call went unanswered")
            case .ended: return String(localized: "Meeting held \(time).", comment: "Weekly review: the booked meeting's time, its call over")
            default: break
            }
            return String(localized: "Meeting \(time), on your to-do calendar.",
                          comment: "Weekly review: the booked meeting's time")
        case .document: return String(localized: "Just the document this week. Changed your mind? Pick a time:")
        case .skipped: return String(localized: "No meeting this week. Changed your mind? Pick a time:")
        default: return slots.isEmpty ? String(localized: "No free time in the next few days.") : offer
        }
    }
}
