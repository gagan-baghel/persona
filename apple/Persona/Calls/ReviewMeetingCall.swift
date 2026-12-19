#if os(iOS)
import SwiftUI

/// A weekly review meeting's call (#19127, docs/assistant/weekly-review.md "The call") as the weekly-review module runs
/// it, through the registry (`ModuleSlot.capabilities`): once answered, Persona walks the review a page at a time with
/// the call's voice (`UrgentCallSession`), and the call's page shows the page it is on. Nil when that module is not
/// active: the call then talks as an urgent one (what it is about, then the owner's words to its conversation) on the
/// urgent call page.
@MainActor protocol ReviewMeetingCall: AnyObject {
    /// Walks review `review` (`2026-W49`) on answered call `call` until the owner stops it, the pages end or the call
    /// does. False when the review could not be read: the call then talks as an urgent one.
    func walk(_ review: String, on call: UrgentCallSession) async -> Bool
    /// The page of `call` while it walks a review, in the urgent call page's place; nil while it has no review to show.
    func page(_ call: UrgentCallSession) -> AnyView?
}

extension AppModel {
    /// The review meeting's call when the weekly-review module is active.
    var reviewMeetingCall: (any ReviewMeetingCall)? { Modules.registry.capability((any ReviewMeetingCall).self) }
}
#endif
