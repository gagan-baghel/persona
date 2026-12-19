import SwiftUI

/// Pinned transcript load-error banner shown above the chat scroller whenever `GET /items` fails or times out while
/// the chat is empty or not yet anchored to an authoritative tail page (#22336). Mirrors `ItemsLoadErrorNotice.tsx`.
struct ItemsLoadErrorBanner: View {
    var kind: ItemsLoadErrorKind
    var detail: String?
    var retrying: Bool
    var autoRetryPending: Bool
    var onRetry: () -> Void

    private var icon: String {
        switch kind {
        case .timeout: Theme.Icon.time
        case .failed: Theme.Icon.offline
        case .unavailable: Theme.Icon.error
        }
    }

    private var tint: Color {
        kind == .timeout ? Theme.caution : Theme.danger
    }

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.s) {
            ThemedIcon(icon)
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(tint)
                .padding(.top, Theme.Space.xxs)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(ItemsLoadErrorClassifier.headline(for: kind))
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
                if let detail = detail?.trimmingCharacters(in: .whitespacesAndNewlines), !detail.isEmpty {
                    Text(detail)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if autoRetryPending && !retrying {
                    Text("Retrying automatically…")
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: Theme.Space.xs)
            Button(action: onRetry) {
                HStack(spacing: Theme.Space.xs) {
                    if retrying { ProgressView().controlSize(.mini) }
                    Text(retrying ? String(localized: "Retrying…") : String(localized: "Retry"))
                        .lineLimit(1)
                }
            }
            .themedButton()
            .controlSize(.small)
            .disabled(retrying)
            .accessibilityIdentifier("chat.items-load-error.retry")
        }
        .padding(.horizontal, Theme.Space.l)
        .padding(.vertical, Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(tint.opacity(0.1))
        .overlay(alignment: .bottom) { Divider() }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("chat.items-load-error")
    }
}
