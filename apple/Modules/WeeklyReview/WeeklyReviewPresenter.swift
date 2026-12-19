import PersonaWire
import SwiftUI

/// A weekly review full screen, a page at a time ("Presenting a weekly review" in docs/design/DESIGN_SYSTEM.md): swiped
/// or turned with the arrows, with its title, week and place in the header. While the hub prepares it the page says so
/// and reads it again by itself; a failed one says why. Every number and word on a page is the hub's.
struct WeeklyReviewPresenter: View {
    let id: WeeklyReviewID
    let close: () -> Void
    @State private var viewer = WeeklyReviewViewer()

    var body: some View {
        let active = WeeklyReviewModule.isActive
        NavigationStack {
            Group {
                if let review = viewer.review, review.state == .ready {
                    WeeklyReviewPager(review: review, viewer: viewer, canMeet: active)
                } else {
                    WeeklyReviewWaiting(review: viewer.review, error: viewer.error, active: active)
                }
            }
            .toolbar { SheetClose(id: "weekly-review-close", action: close) }
        }
        .task(id: active) { await viewer.follow(id, pollPreparing: active) }
    }
}

/// The pages, swiped; the header names the review and the page, the footer turns them.
private struct WeeklyReviewPager: View {
    let review: WeeklyReview
    let viewer: WeeklyReviewViewer
    let canMeet: Bool
    @State private var index = WeeklyReviewSample.startPage

    private var pages: [WeeklyReviewPage] { review.pages ?? [] }

    var body: some View {
        VStack(spacing: 0) {
            TabView(selection: $index) {
                ForEach(Array(pages.enumerated()), id: \.offset) { i, page in
                    WeeklyReviewSlideFrame(page: page).tag(i)
                }
            }
            .tabViewStyle(.page(indexDisplayMode: .never))
            if canMeet {
                WeeklyReviewMeetingBar(review: review, picking: viewer.picking, failed: viewer.pickError) { pick, key in
                    Task { await viewer.pick(pick, key: key) }
                }
                .frame(maxWidth: Theme.Size.presentationRoomy)
            }
            if pages.count > 1 {
                WeeklyReviewPageBar(index: $index, count: pages.count)
            }
        }
        .navigationTitle(review.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 0) {
                    Text(review.title).font(Theme.Font.bodyStrong).lineLimit(1)
                    Text(pages.isEmpty ? WeeklyReviewText.window(from: review.from, to: review.to)
                         : String(localized: "\(WeeklyReviewText.window(from: review.from, to: review.to)) · \(index + 1) / \(pages.count)",
                                  comment: "Weekly review: the window's dates, then the page shown of all pages"))
                        .font(Theme.Font.caption).monospacedDigit().foregroundStyle(.secondary).lineLimit(1)
                        .accessibilityIdentifier("weekly-review-page-of")
                }
            }
        }
    }
}

/// One page as a slide: centred in the height there is (a page taller than that scrolls), and on a wide screen drawn
/// larger. The presenter's pages and the meeting call's.
struct WeeklyReviewSlideFrame: View {
    let page: WeeklyReviewPage
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        GeometryReader { proxy in
            ScrollView {
                WeeklyReviewSlide(page: page)
                    .frame(maxWidth: WeeklyReviewScale.width(proxy.size.width))
                    .dynamicTypeSize(WeeklyReviewScale.typeSize(proxy.size.width, owner: typeSize))
                    .padding(.horizontal, Theme.Space.xl)
                    .padding(.vertical, Theme.Space.l)
                    .frame(maxWidth: .infinity, minHeight: proxy.size.height)
            }
        }
    }
}

/// Previous, the page dots, next.
struct WeeklyReviewPageBar: View {
    @Binding var index: Int
    let count: Int

    var body: some View {
        HStack(spacing: Theme.Space.l) {
            Button(String(localized: "Previous Page"), systemImage: Theme.Icon.back) { withAnimation { index = max(index - 1, 0) } }
                .labelStyle(.iconOnly)
                .disabled(index == 0)
            HStack(spacing: Theme.Space.xs) {
                ForEach(0..<count, id: \.self) { i in
                    Capsule()
                        .fill(i == index ? Theme.accent : Color.secondary.opacity(0.35))
                        .frame(width: i == index ? Theme.Space.l : Theme.Space.xs, height: Theme.Space.xs)
                }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(String(localized: "\(index + 1) / \(count)", comment: "Weekly review: the page shown of all pages"))
            Button(String(localized: "Next Page"), systemImage: Theme.Icon.forward) { withAnimation { index = min(index + 1, count - 1) } }
                .labelStyle(.iconOnly)
                .disabled(index == count - 1)
        }
        .padding(.vertical, Theme.Space.s)
        .frame(maxWidth: .infinity)
    }
}

/// Not ready yet: Preparing (read again by itself), why it failed, or why it could not be read.
private struct WeeklyReviewWaiting: View {
    let review: WeeklyReview?
    let error: String?
    let active: Bool

    var body: some View {
        VStack(spacing: Theme.Space.m) {
            if let error {
                Text(error).foregroundStyle(.secondary).multilineTextAlignment(.center)
            } else if let review, review.state == .failed {
                Text(review.problem ?? String(localized: "This review couldn’t be prepared."))
                    .foregroundStyle(.secondary).multilineTextAlignment(.center)
            } else if active {
                ProgressView()
                Text("Preparing your review…").font(Theme.Font.bodyStrong)
                Text("Persona is looking back over your last seven days. This page updates by itself.")
                    .font(Theme.Font.secondary).foregroundStyle(.secondary).multilineTextAlignment(.center)
            } else if review == nil {
                ProgressView()
            }
        }
        .padding(Theme.Space.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .navigationTitle(review?.title ?? String(localized: "Weekly Review"))
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// How large a page is drawn for the width it has: the owner's own size on a phone; on a wider screen accessibility size
/// 1, then 2, never below the owner's own, over a share of the width (DESIGN_SYSTEM.md "Presenting a weekly review").
enum WeeklyReviewScale {
    static func typeSize(_ width: CGFloat, owner: DynamicTypeSize) -> DynamicTypeSize {
        let slide: DynamicTypeSize = width >= Theme.Size.presentationWide ? .accessibility2
            : width >= Theme.Size.presentationRoomy ? .accessibility1 : owner
        return max(owner, slide)
    }

    static func width(_ width: CGFloat) -> CGFloat {
        width >= Theme.Size.presentationRoomy ? width * Theme.Size.presentationShare : .infinity
    }
}
