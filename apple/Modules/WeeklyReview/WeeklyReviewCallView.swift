#if os(iOS)
import PersonaWire
import SwiftUI

/// A weekly review meeting's call page (#19127, docs/assistant/weekly-review.md "The call"), over the app while the call
/// walks its review: who is calling and for how long, the page Persona is on (it turns as Persona does; a swipe or the
/// arrows turn it too, and Persona goes there), what is being said, and the call's controls. Every word on a page is
/// the hub's, as in the presenter.
struct WeeklyReviewCallView: View {
    let call: UrgentCallSession
    let walk: WeeklyReviewCallWalk

    private var page: Binding<Int> {
        Binding(get: { walk.index }, set: { walk.turn(to: $0, on: call) })
    }

    var body: some View {
        let pages = walk.pages
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                UrgentCallHeader(session: call)
                if let review = walk.review {
                    Text(pages.isEmpty ? review.title
                         : String(localized: "\(review.title) · \(walk.index + 1) / \(pages.count)",
                                  comment: "Weekly review meeting call: the review's title, then the page Persona is on of all pages"))
                        .font(Theme.Font.caption).monospacedDigit().foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("weekly-review-call-page-of")
                }
            }
            .padding(.horizontal, Theme.Space.page)
            .padding(.top, Theme.Space.page)
            TabView(selection: page) {
                ForEach(Array(pages.enumerated()), id: \.offset) { i, p in
                    WeeklyReviewSlideFrame(page: p).tag(i)
                }
            }
            .tabViewStyle(.page(indexDisplayMode: .never))
            .animation(Theme.Motion.layout, value: walk.index)
            // Under the slide, as wide as the presenter's meeting bar.
            WeeklyReviewCallCaption(call: call)
                .padding(.horizontal, Theme.Space.xl)
                .frame(maxWidth: Theme.Size.presentationRoomy)
            if pages.count > 1 {
                WeeklyReviewPageBar(index: page, count: pages.count)
            }
            UrgentCallFooter(session: call)
                .padding(.horizontal, Theme.Space.page)
                .padding(.bottom, Theme.Space.page)
        }
        .themedPage()
        .accessibilityAction(.escape) { UrgentCallCenter.shared.hangUp() }
        .accessibilityIdentifier("weekly-review-call")
    }
}

/// What was said last on the call: Persona's line on the page, or the owner's words, three lines at most (the whole
/// call is in the meeting's conversation).
private struct WeeklyReviewCallCaption: View {
    let call: UrgentCallSession

    var body: some View {
        if let line = call.lines.last {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(line.who == .persona ? "Persona" : String(localized: "You")).font(Theme.Font.label).foregroundStyle(.secondary)
                Text(line.text).font(Theme.Font.secondary).lineLimit(3)
            }
            .padding(Theme.Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("weekly-review-call-caption")
        }
    }
}
#endif
